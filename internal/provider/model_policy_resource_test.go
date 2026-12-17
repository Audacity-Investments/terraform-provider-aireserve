package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fw "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestTeamModelPolicyLifecycle(t *testing.T) {
	h := newHarness(t)
	policy := func(lists string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_model_policy" "p" {
  team_id = aireserve_team.t.id` + lists + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: policy("\n  allowed_models = [\"gpt-5\", \"claude-opus-4\"]\n  blocked_providers = [\"deepinfra\"]"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("inherits"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("allowed_models"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.StringExact("gpt-5"), knownvalue.StringExact("claude-opus-4"),
					})),
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("blocked_models"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("allowed_makers"), knownvalue.Null()),
				},
			},
			// Makers appear only when the policy has a maker rule.
			{
				Config: policy("\n  blocked_makers = [\"deepseek\"]"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("allowed_models"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("blocked_makers"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("deepseek")})),
				},
			},
			{ResourceName: "aireserve_team_model_policy.p", ImportState: true, ImportStateVerify: true},
			// Drift: a policy cleared by hand is re-applied, not recreated (no not_found on the get).
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for k := range h.fake.org.policies {
						delete(h.fake.org.policies, k)
					}
					h.fake.mu.Unlock()
				},
				Config: policy("\n  blocked_makers = [\"deepseek\"]"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_model_policy.p", tfjsonpath.New("inherits"), knownvalue.Bool(false)),
				},
			},
			// If the entire team vanished, recreate both the team and its policy.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					clear(h.fake.teams)
					h.fake.mu.Unlock()
				},
				Config: policy("\n  blocked_makers = [\"deepseek\"]"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_team_model_policy.p", plancheck.ResourceActionCreate),
				}},
			},
		},
	})
	// Create, update, re-apply, recreate, and the destroy (set with no lists).
	if n := h.fake.callCount("set_team_model_policy"); n != 5 {
		t.Errorf("set_team_model_policy called %d times, want 5", n)
	}
}

func TestUserAndAPIKeyModelPolicies(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_api_key" "ci" { name = "CI" }
resource "aireserve_user_model_policy" "ana" {
  user_id        = "` + userID + `"
  allowed_makers = ["Anthropic"]
}
resource "aireserve_api_key_model_policy" "ci" {
  api_key_id     = aireserve_api_key.ci.id
  blocked_models = ["gpt-5"]
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_user_model_policy.ana", tfjsonpath.New("allowed_makers"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("Anthropic")})),
					statecheck.ExpectKnownValue("aireserve_user_model_policy.ana", tfjsonpath.New("blocked_makers"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key_model_policy.ci", tfjsonpath.New("blocked_models"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("gpt-5")})),
				},
			},
			{ResourceName: "aireserve_user_model_policy.ana", ImportState: true, ImportStateVerify: true},
			{ResourceName: "aireserve_api_key_model_policy.ci", ImportState: true, ImportStateVerify: true},
		},
	})
	if n := h.fake.callCount("set_user_model_policy"); n != 2 {
		t.Errorf("set_user_model_policy called %d times, want 2 (create, destroy)", n)
	}
}

func TestCustomerModelPolicyOverList(t *testing.T) {
	h := newHarness(t)
	config := h.config(`
resource "aireserve_customer_model_policy" "acme" {
  end_customer_id   = "acme-corp"
  allowed_providers = ["baseten"]
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_customer_model_policy.acme", tfjsonpath.New("id"), knownvalue.StringExact("acme-corp")),
					statecheck.ExpectKnownValue("aireserve_customer_model_policy.acme", tfjsonpath.New("inherits"), knownvalue.Bool(false)),
				},
			},
			{ResourceName: "aireserve_customer_model_policy.acme", ImportState: true, ImportStateVerify: true},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					delete(h.fake.org.policies, "customer:acme-corp")
					h.fake.mu.Unlock()
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_customer_model_policy.acme", plancheck.ResourceActionUpdate),
				}},
			},
		},
	})
	if n := h.fake.callCount("get_customer_model_policy"); n < 2 {
		t.Errorf("get_customer_model_policy called %d times, want the typed read on every refresh", n)
	}
	if n := h.fake.callCount("set_customer_model_policy"); n != 3 {
		t.Errorf("set_customer_model_policy called %d times, want 3 (create, re-apply, destroy)", n)
	}
}

// The policy operations don't distinguish missing parents from other
// failures. Exercise refresh and a saved destroy (no intervening refresh).
func TestModelPolicyRequiresConfirmedMissingParent(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	scopes := map[string]policyScope{}
	for _, scope := range policyScopes {
		scopes[scope.idParam] = scope
	}
	team := refused(400, "invalid_input", "That team is not visible to you.")
	user := refused(400, "invalid_input", "That user is not visible to you.")
	key := failed("Key not found or already revoked")
	gone := notFound("No such parent")
	for _, tc := range []struct {
		name, param, lookup string
		policy, parent      reply
		missing             bool
	}{
		{"missing team", "teamId", "get_team", team, gone, true},
		{"lost after resolution", "teamId", "get_team", failed("Team not found"), gone, true},
		{"missing member", "userId", "get_org_user", user, gone, true},
		{"missing key", "keyId", "get_client_api_key", key, gone, true},
		{"deleted member", "userId", "get_org_user", user, executed("member", map[string]any{"id": id, "deleted": true}), true},
		{"revoked key", "keyId", "get_client_api_key", key, executed("key", map[string]any{"keyId": id, "active": false}), true},
		{"live team", "teamId", "get_team", team, executed("team", map[string]any{"teamId": id}), false},
		{"policy not parent", "teamId", "get_team", notFound("No such policy"), executed("team", map[string]any{"teamId": id}), false},
		{"inactive member", "userId", "get_org_user", user, executed("member", map[string]any{"id": id, "isActive": false, "deleted": false}), false},
		{"paused key", "keyId", "get_client_api_key", failed("Policy read failed"), executed("key", map[string]any{"keyId": id, "active": true, "paused": true}), false},
		{"incomplete key", "keyId", "get_client_api_key", key, executed("key", map[string]any{"keyId": id}), false},
		{"different key", "keyId", "get_client_api_key", key, executed("key", map[string]any{"keyId": "another", "active": false}), false},
		{"lookup refused", "teamId", "get_team", team, refused(404, "unknown_op", "Unknown operation"), false},
		{"lookup failed", "keyId", "get_client_api_key", key, failed("Try later"), false},
		{"policy forbidden", "teamId", "get_team", refused(403, "not_allowed", "Not allowed"), gone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := scopes[tc.param]
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input map[string]any
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil || str(input, tc.param) != id {
					t.Errorf("wrong target: %v (%v)", input, err)
				}
				var result reply
				switch op := strings.TrimPrefix(r.URL.Path, "/v1/admin/"); op {
				case scope.getOp, scope.setOp:
					result = tc.policy
				case tc.lookup:
					result = tc.parent
				default:
					t.Errorf("unexpected operation %s", op)
					w.WriteHeader(500)
					return
				}
				w.WriteHeader(result.status)
				_ = json.NewEncoder(w).Encode(result.body)
			}))
			defer server.Close()

			ctx := t.Context()
			r := &modelPolicyResource{scope: scope, client: admin.New(server.URL, testToken)}
			var schema fw.SchemaResponse
			r.Schema(ctx, fw.SchemaRequest{}, &schema)
			state := tfsdk.State{Schema: schema.Schema}
			var model modelPolicyModel
			model.set(id, false, &policyRead{BlockedModels: []string{"gpt-5"}})
			var d diag.Diagnostics
			scopedSet(ctx, &state, schemaAttrTypes(ctx, state.Schema), scope.idAttr, id, &model, &d)
			if d.HasError() {
				t.Fatal(d)
			}
			read := fw.ReadResponse{State: state}
			r.Read(ctx, fw.ReadRequest{State: state}, &read)
			if read.State.Raw.IsNull() != tc.missing {
				t.Errorf("refresh removed state = %t, want %t", read.State.Raw.IsNull(), tc.missing)
			}
			var del fw.DeleteResponse
			r.Delete(ctx, fw.DeleteRequest{State: state}, &del)
			reason := str(tc.policy.body, "message") + str(tc.policy.body, "error")
			for op, diags := range map[string]diag.Diagnostics{scope.getOp: read.Diagnostics, scope.setOp: del.Diagnostics} {
				if tc.missing {
					if diags.HasError() {
						t.Errorf("%s: %v", op, diags)
					}
				} else if !diags.HasError() || diags[0].Summary() != "AI Reserve "+op+" failed" || !strings.Contains(diags[0].Detail(), reason) {
					t.Errorf("expected original %s failure, got %v", op, diags)
				}
			}
		})
	}
}

func TestModelPolicyUnknownTeamIsTheServersRefusal(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team_model_policy" "p" {
  team_id        = "00000000-0000-4000-8000-000000000000"
  blocked_models = ["gpt-5"]
}`),
			ExpectError: regexpMust(`set_team_model_policy failed[\s\S]*No team with that id`),
		}},
	})
}
