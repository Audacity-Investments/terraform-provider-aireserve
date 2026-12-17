package provider

import (
	"context"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	acc "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// The 0.1.0 state shape, upgraded in process: `secret_version` lands in
// `secret_wo_version`, the write-only secret stays null, everything else is
// carried over unchanged.
func TestTraceExportDestinationUpgradesV0State(t *testing.T) {
	ctx := context.Background()
	r := &destinationResource{}
	upgraders := r.UpgradeState(ctx)
	upgrader, ok := upgraders[0]
	if !ok || upgrader.PriorSchema == nil {
		t.Fatal("no prior-schema upgrader registered for version 0")
	}
	if got := destinationSchema("secret_wo", "secret_wo_version", destinationSchemaVersion).Version; got != 1 {
		t.Fatalf("current schema version = %d, want 1", got)
	}

	prior := tfsdk.State{
		Schema: *upgrader.PriorSchema,
		Raw:    tftypes.NewValue(upgrader.PriorSchema.Type().TerraformType(ctx), nil),
	}
	tags, _ := types.ListValue(types.StringType, []attr.Value{types.StringValue("env:prod")})
	if diags := prior.Set(ctx, destinationModelV0{
		ID:            types.StringValue("dest_1"),
		Kind:          types.StringValue("datadog"),
		Name:          types.StringValue("Datadog"),
		Endpoint:      types.StringNull(),
		AuthHeader:    types.StringNull(),
		URL:           types.StringNull(),
		Site:          types.StringValue("datadoghq.com"),
		Service:       types.StringValue("ai-gateway"),
		Tags:          tags,
		Secret:        types.StringNull(),
		SecretVersion: types.StringValue("2026-12"),
		Enabled:       types.BoolValue(false),
		HasSecret:     types.BoolValue(true),
		SecretSuffix:  types.StringValue("1234"),
		CreatedAt:     types.StringValue("2026-12-11T19:00:00.000Z"),
		UpdatedAt:     types.StringValue("2026-12-11T19:05:00.000Z"),
	}); diags.HasError() {
		t.Fatalf("writing the prior state: %v", diags)
	}

	current := destinationSchema("secret_wo", "secret_wo_version", destinationSchemaVersion)
	resp := resource.UpgradeStateResponse{State: tfsdk.State{
		Schema: current,
		Raw:    tftypes.NewValue(current.Type().TerraformType(ctx), nil),
	}}
	upgrader.StateUpgrader(ctx, resource.UpgradeStateRequest{State: &prior}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("upgrade: %v", resp.Diagnostics)
	}

	var got destinationModel
	if diags := resp.State.Get(ctx, &got); diags.HasError() {
		t.Fatalf("reading the upgraded state: %v", diags)
	}
	if got.SecretVersion.ValueString() != "2026-12" {
		t.Errorf("secret_wo_version = %q, want the prior secret_version", got.SecretVersion.ValueString())
	}
	if !got.Secret.IsNull() {
		t.Errorf("secret_wo = %v, want null (write-only values are never in state)", got.Secret)
	}
	if got.SamplingRate.ValueFloat64() != 1 || !got.AllowedTeamIDs.IsNull() || !got.AllowedAPIKeyIDs.IsNull() || !got.AllowedModels.IsNull() {
		t.Error("a pre-selection destination should sample every matching event and have no filters until refreshed")
	}
	if got.ID.ValueString() != "dest_1" || got.Kind.ValueString() != "datadog" || got.Site.ValueString() != "datadoghq.com" ||
		got.Enabled.ValueBool() || !got.HasSecret.ValueBool() || got.SecretSuffix.ValueString() != "1234" {
		t.Errorf("fields were not carried over: %+v", got)
	}
	var gotTags []string
	got.Tags.ElementsAs(ctx, &gotTags, false)
	if len(gotTags) != 1 || gotTags[0] != "env:prod" {
		t.Errorf("tags = %v, want [env:prod]", gotTags)
	}
}

// Selection is additive to schema v1. A v1 state without these attributes
// must decode and refresh the remote restrictions, not reset them to defaults.
func TestTraceExportDestinationPreSelectionV1(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.fake.destinations["old"] = &fakeDestination{
		ID: "old", Kind: "otlp", Name: "Legacy", Enabled: true, Secret: "existing-1234",
		Config:    map[string]any{"endpoint": "https://collector.example.com"},
		Selection: map[string]any{"samplingRate": 0.125, "allowedModels": []string{"gpt-5.4"}},
	}
	server, err := h.factories["aireserve"]()
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := server.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{
		TypeName: "aireserve_trace_export_destination",
		Version:  1,
		RawState: &tfprotov6.RawState{JSON: []byte(`{
			"id":"old", "kind":"otlp", "name":"Legacy", "enabled":true,
			"endpoint":"https://collector.example.com", "secret_wo":null, "secret_wo_version":"v1"
		}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(upgraded.Diagnostics) > 0 || upgraded.UpgradedState == nil {
		t.Fatalf("upgrading pre-selection state: %v", upgraded.Diagnostics)
	}
	schema := destinationSchema("secret_wo", "secret_wo_version", destinationSchemaVersion)
	raw, err := upgraded.UpgradedState.Unmarshal(schema.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	state := tfsdk.State{Schema: schema, Raw: raw}
	resp := resource.ReadResponse{State: state}
	r := &destinationResource{client: admin.New(h.fake.server.URL, testToken)}
	r.Read(ctx, resource.ReadRequest{State: state}, &resp)
	var got destinationModel
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if got.SamplingRate.ValueFloat64() != 0.125 || len(got.AllowedModels.Elements()) != 1 ||
		got.SecretVersion.ValueString() != "v1" || !got.Secret.IsNull() {
		t.Error("refresh did not preserve the selection and write-only version")
	}
}

// The real path: a destination created by the published 0.1.0 provider,
// whose state names the pair `secret` / `secret_version`, is read by this
// build with the renamed configuration and plans no change. Set
// TF_ACC_OFFLINE=1 to skip the registry download.
func TestTraceExportDestinationUpgradeFromRelease010(t *testing.T) {
	if os.Getenv("TF_ACC_OFFLINE") != "" {
		t.Skip("TF_ACC_OFFLINE set: the 0.1.0 provider is downloaded from the Terraform Registry")
	}
	// Reattach the local provider at the same normalized address that the
	// published version recorded in state, independent of the caller's env.
	t.Setenv(acc.EnvTfAccProviderNamespace, "audacity-investments")
	h := newHarness(t)
	acc.Test(t, acc.TestCase{
		Steps: []acc.TestStep{
			{
				ExternalProviders: map[string]acc.ExternalProvider{
					"aireserve": {Source: "Audacity-Investments/aireserve", VersionConstraint: "0.1.0"},
				},
				Config: `
resource "aireserve_trace_export_destination" "hc" {
  kind           = "otlp"
  name           = "Honeycomb"
  endpoint       = "https://api.honeycomb.io"
  auth_header    = "x-honeycomb-team"
  secret         = "hc-token-aaaa"
  secret_version = "1"
}`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("aaaa")),
				},
			},
			{
				ProtoV6ProviderFactories: h.factories,
				Config: h.config(`
resource "aireserve_trace_export_destination" "hc" {
  kind              = "otlp"
  name              = "Honeycomb"
  endpoint          = "https://api.honeycomb.io"
  auth_header       = "x-honeycomb-team"
  secret_wo         = "hc-token-aaaa"
  secret_wo_version = "1"
}`),
				ConfigPlanChecks: acc.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("secret_wo_version"), knownvalue.StringExact("1")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("secret_wo"), knownvalue.Null()),
				},
			},
		},
	})
	if n := h.fake.callCount("update_trace_export_destination"); n != 0 {
		t.Errorf("the upgrade sent %d updates, want none", n)
	}
}
