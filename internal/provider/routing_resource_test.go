package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fw "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestRoutingLifecycle(t *testing.T) {
	h := newHarness(t)
	full := h.config(`
resource "aireserve_routing" "org" {
  default_model_id = "auto"
  provider_preference = {
    preset             = "cheapest"
    excluded_providers = ["deepinfra"]
  }
  tier_switching = {
    enabled            = true
    efficient_model_id = "deepseek-v4-flash"
    sensitivity        = "balanced"
  }
  router = {
    enrolled_catalog_ids = ["openai/gpt-5", "anthropic/claude-opus-4"]
    tuning               = { smarter = 50, cheaper = 30, faster = 20 }
    instructions         = "Prefer Anthropic for code."
  }
  byo_endpoint = {
    endpoint_url = "https://router.example.com/route"
    method       = "POST"
  }
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: full,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("id"), knownvalue.StringExact("organization")),
					// Undeclared nested weights are not read back; the preset's own apply on the server.
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("provider_preference").AtMapKey("weights"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("provider_preference").AtMapKey("pinned_provider"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("tier_switching").AtMapKey("reasoning_effort"), knownvalue.StringExact("none")),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("router").AtMapKey("blocked_catalog_ids"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("byo_endpoint").AtMapKey("tune_with"), knownvalue.StringExact("native")),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("byo_endpoint").AtMapKey("validated_at"), knownvalue.NotNull()),
				},
			},
			// Only the router's instructions change: one update_router_tuning, nothing else.
			{
				Config: h.config(`
resource "aireserve_routing" "org" {
  default_model_id = "auto"
  provider_preference = {
    preset             = "cheapest"
    excluded_providers = ["deepinfra"]
  }
  tier_switching = {
    enabled            = true
    efficient_model_id = "deepseek-v4-flash"
    sensitivity        = "balanced"
  }
  router = {
    enrolled_catalog_ids = ["openai/gpt-5", "anthropic/claude-opus-4"]
    tuning               = { smarter = 50, cheaper = 30, faster = 20 }
    instructions         = "Prefer Anthropic for code and tests."
  }
  byo_endpoint = {
    endpoint_url = "https://router.example.com/route"
    method       = "POST"
  }
}`),
			},
			// Remove the endpoint block and the default model: clear_router_endpoint and set_org_default_model null.
			{
				Config: h.config(`
resource "aireserve_routing" "org" {
  provider_preference = {
    preset             = "cheapest"
    excluded_providers = ["deepinfra"]
  }
  tier_switching = {
    enabled            = true
    efficient_model_id = "deepseek-v4-flash"
    sensitivity        = "balanced"
  }
  router = {
    enrolled_catalog_ids = ["openai/gpt-5", "anthropic/claude-opus-4"]
    tuning               = { smarter = 50, cheaper = 30, faster = 20 }
    instructions         = "Prefer Anthropic for code and tests."
  }
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("default_model_id"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("byo_endpoint"), knownvalue.Null()),
				},
			},
			// An import reads everything, the configuration above left the preset's weights undeclared.
			{
				ResourceName: "aireserve_routing.org", ImportState: true, ImportStateId: "organization", ImportStateVerify: true,
				// An import takes over no exclusion: they may be another resource's.
				ImportStateVerifyIgnore: []string{"provider_preference.weights", "provider_preference.excluded_providers"},
			},
			// Drift: the preference changed by hand is planned back.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.preference["preset"] = "balanced"
					h.fake.mu.Unlock()
				},
				Config: h.config(`
resource "aireserve_routing" "org" {
  provider_preference = {
    preset             = "cheapest"
    excluded_providers = ["deepinfra"]
  }
  tier_switching = {
    enabled            = true
    efficient_model_id = "deepseek-v4-flash"
    sensitivity        = "balanced"
  }
  router = {
    enrolled_catalog_ids = ["openai/gpt-5", "anthropic/claude-opus-4"]
    tuning               = { smarter = 50, cheaper = 30, faster = 20 }
    instructions         = "Prefer Anthropic for code and tests."
  }
}`),
			},
		},
	})
	counts := map[string]int{
		"set_org_default_model":      2, // create, cleared
		"update_provider_preference": 2, // create, drift
		"update_tier_routing":        1,
		"update_router_selections":   1,
		"update_router_tuning":       2, // create, instructions change
		"set_router_endpoint":        1,
		"clear_router_endpoint":      1,
	}
	for op, want := range counts {
		if n := h.fake.callCount(op); n != want {
			t.Errorf("%s called %d times, want %d", op, n, want)
		}
	}
}

func TestRoutingUnmanagedBlocksAreNotTouched(t *testing.T) {
	h := newHarness(t)
	h.fake.org.defaultModel = func() *string { s := "gpt-5"; return &s }()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_routing" "org" {
  tier_switching = {
    enabled            = false
    efficient_model_id = "deepseek-v4-flash"
  }
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("provider_preference"), knownvalue.Null()),
					// Not declared, so not managed and not read back: the server's own default stays.
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("default_model_id"), knownvalue.Null()),
				},
			},
			// An import shows the default the server holds.
			{
				ResourceName: "aireserve_routing.org", ImportState: true, ImportStateId: "organization",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if got := states[0].Attributes["default_model_id"]; got != "gpt-5" {
						return fmt.Errorf("imported default_model_id = %q, want gpt-5", got)
					}
					return nil
				},
			},
		},
	})
	for _, op := range []string{"set_org_default_model", "update_provider_preference", "update_router_selections", "update_router_tuning", "set_router_endpoint", "clear_router_endpoint"} {
		if n := h.fake.callCount(op); n != 0 {
			t.Errorf("%s called %d times, want 0 (block not declared)", op, n)
		}
	}
}

func TestRoutingSplitPreference(t *testing.T) {
	h := newHarness(t)
	const shares = `provider_shares = { deepinfra = 60, baseten = 40 }`
	const pin = `pinned_provider = "deepinfra"`
	cfg := func(model, preset, fields string) string {
		return h.config(`resource "aireserve_routing" "org" {
  default_model_id = ` + model + `
  provider_preference = {
    preset = ` + preset + `
    ` + fields + `
  }
}`)
	}
	conflict := regexpMust("Split routing cannot pin a provider")
	preference := tfjsonpath.New("provider_preference")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(`"auto"`, `"split"`, shares+"\n"+pin), PlanOnly: true, ExpectError: conflict},
			{Config: cfg(`"auto"`, `"split"`, ""), PlanOnly: true, ExpectError: regexpMust("Split routing requires provider_shares")},
			{Config: cfg(`"auto"`, `"balanced"`, shares), PlanOnly: true, ExpectError: regexpMust("provider_shares requires split routing")},
			// The pin on create and the preset on update are known only at apply.
			{Config: cfg(`"auto"`, `"split"`, shares+`
    pinned_provider = terraform_data.pin.output`) + `
resource "terraform_data" "pin" { input = "deepinfra" }`, ExpectError: conflict},
			{Config: cfg("null", `"balanced"`, pin)},
			{Config: cfg(`"auto"`, "terraform_data.preset.output", shares+"\n"+pin) + `
resource "terraform_data" "preset" { input = "split" }`, ExpectError: conflict},
			{Config: cfg("null", `"split"`, shares), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_routing.org", preference.AtMapKey("pinned_provider"), knownvalue.Null()),
				statecheck.ExpectKnownValue("aireserve_routing.org", preference.AtMapKey("provider_shares").AtMapKey("deepinfra"), knownvalue.Int64Exact(60)),
			}},
		},
	})
	if h.fake.callCount("set_org_default_model") != 0 || h.fake.callCount("confirm:update_provider_preference") != 2 {
		t.Fatal("only the valid pin and subsequent split should reach the server")
	}
}

func TestRoutingClearsOmittedListsWhenManagingRouter(t *testing.T) {
	h := newHarness(t)
	h.fake.org.routerModels = []string{"openai/gpt-5"}
	h.fake.org.routerBlocked = []string{"anthropic/claude-opus-4"}
	h.fake.org.tuning = map[string]any{"smarter": 50, "cheaper": 30, "faster": 20}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_routing" "org" {}`)},
			{
				PreConfig: func() {
					if h.fake.callCount("update_router_selections") != 0 {
						t.Fatal("omitting the entire router must preserve existing lists")
					}
				},
				Config: h.config(`resource "aireserve_routing" "org" {
  router = { instructions = "Prefer low latency" }
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("router").AtMapKey("enrolled_catalog_ids"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("router").AtMapKey("blocked_catalog_ids"), knownvalue.Null()),
				},
			},
		},
	})
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	if len(h.fake.org.routerModels) != 0 || len(h.fake.org.routerBlocked) != 0 || h.fake.org.tuning["smarter"] != 50 {
		t.Fatal("declaring only instructions should clear both lists and leave tuning alone")
	}
}

func TestRoutingClearsInstructionsWhenManagingRouter(t *testing.T) {
	for _, tc := range []struct {
		name, instructions string
		want               knownvalue.Check
	}{
		{"omitted", "", knownvalue.Null()},
		{"empty", `instructions = ""`, knownvalue.StringExact("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			existing := "Previously set in the portal"
			h.fake.org.instructions = &existing
			sent := recordInputs(h, "update_router_tuning")
			router := func(instructions string) string {
				return h.config(`resource "aireserve_routing" "org" {
  router = {
    enrolled_catalog_ids = ["openai/gpt-5"]
    ` + instructions + `
  }
}`)
			}
			cleared := resource.TestStep{
				Config: router(tc.instructions),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("router").AtMapKey("instructions"), tc.want),
				},
			}
			readd := cleared
			readd.PreConfig = func() {
				if len(sent()) != 2 || h.fake.callCount("update_router_selections") != 1 {
					t.Fatal("removing the router must not write instructions or selections")
				}
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					cleared,
					{Config: router(`instructions = "Prefer low latency"`)},
					{Config: h.config(`resource "aireserve_routing" "org" {}`), ConfigStateChecks: []statecheck.StateCheck{
						statecheck.ExpectKnownValue("aireserve_routing.org", tfjsonpath.New("router"), knownvalue.Null()),
					}},
					readd,
				},
			})
			inputs := sent()
			if len(inputs) != 3 || inputs[0]["instructions"] != "" || inputs[1]["instructions"] != "Prefer low latency" || inputs[2]["instructions"] != "" {
				t.Errorf("expected clears on create and re-add only, got %v", inputs)
			}
		})
	}
}

func TestRoutingEndpointTestFailureIsTheApplyError(t *testing.T) {
	h := newHarness(t)
	defaults := recordInputs(h, "set_org_default_model")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		Steps: []resource.TestStep{
			{Config: h.config(`
resource "aireserve_routing" "org" {
  default_model_id = "auto"
  byo_endpoint = {
    endpoint_url = "https://dead.example/route"
    method       = "POST"
  }
}`), ExpectError: regexpMust(`set_router_endpoint failed[\s\S]*did not answer`)},
			// Terraform taints a partially created resource. Keep the successful
			// default through replacement, then remove it to clear the setting.
			{Config: h.config(`resource "aireserve_routing" "org" { default_model_id = "auto" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_routing.org", plancheck.ResourceActionReplace),
				}}},
			{Config: h.config(`resource "aireserve_routing" "org" {}`)},
		},
	})
	if got := defaults(); len(got) != 3 || got[2]["modelId"] != nil || h.fake.callCount("clear_router_endpoint") != 0 {
		t.Fatal("recovery should only clear the acknowledged default")
	}
}

// Fail a single operation without touching the fake's stored settings.
// routingFailure fails one call of op once armed: the first, or the one
// after `skip` calls that are let through.
func routingFailure(t *testing.T, h *harness, op string, skip ...int) (string, func()) {
	t.Helper()
	var remaining atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/admin/"+op && remaining.Load() > 0 && remaining.Add(-1) == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		h.fake.handle(w, req)
	}))
	t.Cleanup(server.Close)
	calls := int64(1)
	if len(skip) > 0 {
		calls += int64(skip[0])
	}
	return server.URL, func() { remaining.Store(calls) }
}

func TestRoutingCreateFailureState(t *testing.T) {
	for _, op := range []string{"set_org_default_model", "update_router_selections", "update_router_tuning", "set_router_endpoint", "get_routing_overview"} {
		t.Run(op, func(t *testing.T) {
			ctx := t.Context()
			url, fail := routingFailure(t, newHarness(t), op)
			r := &routingResource{client: admin.New(url, testToken)}
			var schema fw.SchemaResponse
			r.Schema(ctx, fw.SchemaRequest{}, &schema)
			var d diag.Diagnostics
			router := routerModel{
				EnrolledCatalogIDs: stringList([]string{"openai/gpt-5"}), BlockedCatalogIDs: stringList([]string{"anthropic/claude-opus-4"}),
				Tuning: types.ObjectNull(tuningTypes), Instructions: types.StringValue("Prefer low latency"),
			}
			endpoint := byoEndpointModel{
				EndpointURL: types.StringValue("https://router.example.com"), Method: types.StringValue("POST"),
				TuneWith: types.StringValue("native"), ValidatedAt: types.StringUnknown(),
			}
			model := routingModel{
				ID: types.StringUnknown(), DefaultModelID: types.StringValue("auto"),
				ProviderPreference: types.ObjectNull(providerPreferenceTypes), TierSwitching: types.ObjectNull(tierSwitchingTypes),
				Router: objectOf(ctx, routerTypes, router, &d), ByoEndpoint: objectOf(ctx, byoEndpointTypes, endpoint, &d),
			}
			req := fw.CreateRequest{Plan: tfsdk.Plan{Schema: schema.Schema}}
			d.Append(req.Plan.Set(ctx, model)...)
			if d.HasError() {
				t.Fatal(d)
			}
			resp := fw.CreateResponse{State: tfsdk.State{Schema: schema.Schema}}
			fail()
			r.Create(ctx, req, &resp)
			if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != "AI Reserve "+op+" failed" {
				t.Fatalf("expected %s failure, got %v", op, resp.Diagnostics)
			}
			if op == "set_org_default_model" {
				if !resp.State.Raw.IsNull() {
					t.Fatal("no write succeeded; the resource must not be in state")
				}
				return
			}
			model.ID = types.StringValue(organizationID)
			switch op {
			case "update_router_selections":
				model.Router = types.ObjectNull(routerTypes)
			case "update_router_tuning":
				router.Instructions = types.StringNull()
				model.Router = objectOf(ctx, routerTypes, router, &d)
			}
			model.ByoEndpoint = types.ObjectNull(byoEndpointTypes)
			if op == "get_routing_overview" {
				endpoint.ValidatedAt = types.StringNull()
				model.ByoEndpoint = objectOf(ctx, byoEndpointTypes, endpoint, &d)
			}
			want := tfsdk.State{Schema: schema.Schema}
			d.Append(want.Set(ctx, model)...)
			if d.HasError() || !resp.State.Raw.IsFullyKnown() || !resp.State.Raw.Equal(want.Raw) {
				t.Fatalf("expected only acknowledged settings: %s; got %s (%v)", want.Raw, resp.State.Raw, d)
			}
		})
	}
}

func TestRoutingUndoPartialUpdateWithoutRefresh(t *testing.T) {
	const initial = `resource "aireserve_routing" "org" {
  provider_preference = { preset = "balanced" }
  tier_switching = { enabled = false, efficient_model_id = "deepseek-v4-flash" }
  router = {
    enrolled_catalog_ids = ["openai/gpt-5"]
    tuning               = { smarter = 50, cheaper = 30, faster = 20 }
    instructions         = "Original"
  }
}`
	const changed = `resource "aireserve_routing" "org" {
  default_model_id = "auto"
  provider_preference = { preset = "cheapest" }
  tier_switching = { enabled = true, efficient_model_id = "deepseek-v4-flash" }
  router = {
    blocked_catalog_ids = ["openai/gpt-5"]
    tuning              = { smarter = 25, cheaper = 50, faster = 25 }
    instructions        = "Changed"
  }
  byo_endpoint = { endpoint_url = "https://router.example.com", method = "POST" }
}`
	for _, tc := range []struct {
		name, op                                string
		skip                                    int
		reverse                                 bool
		modelWrites, tuningWrites, sets, clears int
	}{
		{"selections only", "update_router_tuning", 0, false, 2, 1, 0, 0},
		{"both router writes", "set_router_endpoint", 0, false, 2, 3, 0, 0},
		// The provider preference write reads the overview once for the
		// exclusions it must keep; the read that fails is the final one.
		{"endpoint saved", "get_routing_overview", 1, false, 2, 3, 1, 1},
		{"endpoint cleared", "get_routing_overview", 1, true, 3, 3, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			url, fail := routingFailure(t, h, tc.op, tc.skip)
			t.Setenv(admin.BaseURLEnv, url)
			before, after := h.config(initial), h.config(changed)
			if tc.reverse {
				before, after = after, before
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
				Steps: []resource.TestStep{
					{Config: before},
					{Config: after, PreConfig: fail, ExpectError: regexpMust(tc.op + " failed")},
					// Undo from the failed apply's state alone, without touching unapplied fields.
					{Config: before, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("aireserve_routing.org", plancheck.ResourceActionUpdate),
					}}},
				},
			})
			for op, want := range map[string]int{
				"set_org_default_model": tc.modelWrites, "update_provider_preference": 3, "update_tier_routing": 3,
				"update_router_selections": 3, "update_router_tuning": tc.tuningWrites,
				"set_router_endpoint": tc.sets, "clear_router_endpoint": tc.clears,
			} {
				if got := h.fake.callCount(op); got != want {
					t.Errorf("%s called %d times, want %d", op, got, want)
				}
			}
		})
	}
}
