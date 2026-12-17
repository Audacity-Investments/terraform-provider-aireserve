package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestNativeOrganizationExample(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	id := "engineering-idp-group"
	t.Setenv("TF_VAR_engineering_group_id", id)
	t.Setenv("TF_VAR_upstream_key", "test-ephemeral-0000")
	t.Setenv("TF_VAR_collector_endpoint", "https://collector.example.com")
	body, err := os.ReadFile("../../examples/native-organization/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	config := h.config(string(body) + `
data "aireserve_api_keys" "production" {
  workspace_id = aireserve_credential_workspace.production.id
  depends_on   = [aireserve_api_key.ci]
}
data "aireserve_api_keys" "default" {
  depends_on = [aireserve_api_key.ci]
}`)
	renamed := strings.Replace(config, `"Production"`, `"Production v2"`, 1)
	const workspace = "aireserve_credential_workspace.production"
	const key = "aireserve_api_key.ci"
	const upstream = "aireserve_provider_key.upstream"
	const dest = "aireserve_trace_export_destination.ci"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config, PlanOnly: true, ExpectError: regexpMust("Sync exactly one active Engineering group")},
			{Config: config, PreConfig: func() { h.fake.pushScimGroup("Engineering", &id, 2) }, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_api_keys.default", tfjsonpath.New("total_count"), knownvalue.Int64Exact(0)),
				statecheck.ExpectKnownValue("data.aireserve_api_keys.production", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("byok_mode"), knownvalue.StringExact("required")),
				statecheck.ExpectKnownValue(upstream, tfjsonpath.New("key_wo"), knownvalue.Null()),
				statecheck.ExpectKnownValue(upstream, tfjsonpath.New("allowed_api_key_ids"), knownvalue.SetSizeExact(1)),
				statecheck.ExpectKnownValue(upstream, tfjsonpath.New("allowed_team_ids"), knownvalue.SetSizeExact(1)),
				statecheck.CompareValuePairs(key, tfjsonpath.New("team_id"), upstream, tfjsonpath.New("allowed_team_ids").AtSliceIndex(0), compare.ValuesSame()),
				statecheck.ExpectKnownValue(dest, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
				statecheck.ExpectKnownValue(dest, tfjsonpath.New("sampling_rate"), knownvalue.Float64Exact(0.25)),
				statecheck.ExpectKnownValue(dest, tfjsonpath.New("allowed_workspace_ids"), knownvalue.SetSizeExact(1)),
				statecheck.CompareValuePairs(upstream, tfjsonpath.New("allowed_team_ids"), dest, tfjsonpath.New("allowed_team_ids"), compare.ValuesSame()),
			}},
			{Config: config, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			}},
			{Config: renamed, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(workspace, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(key, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(upstream, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(dest, plancheck.ResourceActionNoop),
			}}},
			// Retain the workspace for historical attribution after revoking the key.
			{Config: h.config(`
removed {
  from = aireserve_credential_workspace.production
  lifecycle { destroy = false }
}`)},
		},
	})
	for _, op := range []string{"create_credential_workspace", "rename_credential_workspace", "set_provider_key", "set_scim_group_mapping", "create_team_api_key", "add_trace_export_destination", "revoke_client_api_key"} {
		if n := h.fake.callCount(op); n != 1 {
			t.Errorf("%s called %d times, want exactly one write", op, n)
		}
	}
	if h.fake.callCount("set_credential_workspace_grant") != 2 || h.fake.callCount("delete_credential_workspace") != 0 {
		t.Error("expected only grant and revoke, keeping the workspace for history")
	}
}
