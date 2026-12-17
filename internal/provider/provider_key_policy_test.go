package provider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestProviderKeyPolicyLifecycle(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_provider_key.k"
	check := func(name string, want knownvalue.Check) statecheck.StateCheck {
		return statecheck.ExpectKnownValue(addr, tfjsonpath.New(name), want)
	}
	cfg := func(secret, revision, filters string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Data" }
resource "aireserve_api_key" "ci" {
  name    = "CI"
  team_id = aireserve_team.t.id
}
resource "aireserve_provider_key" "k" {
  model_provider = "openai"
  key_wo         = "` + secret + `"
  key_wo_version = "` + revision + `"
  ` + filters + `
}`)
	}
	const restricted = `
  enabled             = false
  allowed_team_ids    = [aireserve_team.t.id]
  allowed_api_key_ids = [aireserve_api_key.ci.id]
  allowed_user_ids    = ["00000000-0000-4000-8000-000000000001"]
  allowed_models      = ["gpt-5.4-mini", "gpt-5.4"]`
	reordered := strings.Replace(restricted, `"gpt-5.4-mini", "gpt-5.4"`, `"gpt-5.4", "gpt-5.4-mini"`, 1)
	h.fake.onCall = func(op string, in map[string]any) {
		if _, exists := h.fake.org.providerKeys["openai"]; op == "set_provider_key" && !exists {
			if in["createOnly"] != true {
				t.Error("provider key creation must set createOnly")
			}
			if in["enabled"] != false || in["allowedTeamIds"] == nil || in["allowedApiKeyIds"] == nil ||
				in["allowedUserIds"] == nil || in["allowedModels"] == nil {
				t.Error("credential created without its complete policy")
			}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("example-aaaa", "1", restricted), ConfigStateChecks: []statecheck.StateCheck{
				check("key_wo", knownvalue.Null()), check("enabled", knownvalue.Bool(false)),
				check("allowed_team_ids", knownvalue.SetSizeExact(1)), check("allowed_api_key_ids", knownvalue.SetSizeExact(1)),
				check("allowed_user_ids", knownvalue.SetSizeExact(1)), check("allowed_models", knownvalue.SetSizeExact(2)),
			}},
			{Config: cfg("example-bbbb", "1", reordered), PlanOnly: true},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key_wo_version"}},
			// Changing scope alone must not send the new write-only value.
			{Config: cfg("example-bbbb", "1", `
  enabled        = true
  allowed_models = ["gpt-5.4"]`), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
			}}, ConfigStateChecks: []statecheck.StateCheck{
				check("key_suffix", knownvalue.StringExact("aaaa")), check("enabled", knownvalue.Bool(true)),
				check("allowed_team_ids", knownvalue.Null()), check("allowed_api_key_ids", knownvalue.Null()),
				check("allowed_user_ids", knownvalue.Null()), check("allowed_models", knownvalue.SetSizeExact(1)),
			}},
			{Config: cfg("example-bbbb", "1", ""), ConfigStateChecks: []statecheck.StateCheck{
				check("allowed_models", knownvalue.Null()), check("key_suffix", knownvalue.StringExact("aaaa")),
			}},
			// A simultaneous rotation and scope change is one set_provider_key.
			{Config: cfg("example-bbbb", "2", `allowed_team_ids = [aireserve_team.t.id]`), ConfigStateChecks: []statecheck.StateCheck{
				check("key_suffix", knownvalue.StringExact("bbbb")), check("allowed_team_ids", knownvalue.SetSizeExact(1)),
			}},
		},
	})
	for op, want := range map[string]int{"set_provider_key": 2, "set_provider_key_policy": 2, "remove_provider_key": 1} {
		if n := h.fake.callCount(op); n != want {
			t.Errorf("%s called %d times, want %d", op, n, want)
		}
	}
}

func TestProviderKeyPolicyAdoption(t *testing.T) {
	h := newHarness(t)
	const keyID = "00000000-0000-4000-8000-000000000002"
	h.fake.keys[keyID] = &fakeKey{ID: keyID, Name: "Allowed"}
	h.fake.org.providerKeys["openai"] = "existing-1234"
	h.fake.org.keyPolicies["openai"] = map[string]any{
		"enabled": false, "allowedTeamIds": []string{"00000000-0000-4000-8000-000000000001"},
		"allowedApiKeyIds": []string{keyID},
		"allowedUserIds":   []string{"00000000-0000-4000-8000-000000000003"},
		"allowedModels":    []string{"gpt-5.4", "gpt-5.4-mini"},
	}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "set_provider_key" && (len(in) != 3 || in["expectedPolicy"] == nil) {
			t.Error("rotation alone must send only provider, key and expectedPolicy")
		}
	}
	cfg := func(fields string) string {
		return h.config(`
import {
  to = aireserve_provider_key.k
  id = "openai"
}
resource "aireserve_provider_key" "k" {
  model_provider = "openai"
  ` + fields + `
}`)
	}
	check := func(name string, want knownvalue.Check) statecheck.StateCheck {
		return statecheck.ExpectKnownValue("aireserve_provider_key.k", tfjsonpath.New(name), want)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(""), ConfigStateChecks: []statecheck.StateCheck{
				check("enabled", knownvalue.Bool(false)), check("allowed_models", knownvalue.SetSizeExact(2)),
				check("key_wo", knownvalue.Null()), check("key_suffix", knownvalue.StringExact("1234")),
			}},
			{Config: cfg(""), PlanOnly: true},
			{Config: cfg(`
  key_wo         = "rotation-5678"
  key_wo_version = "1"`), ConfigStateChecks: []statecheck.StateCheck{
				check("enabled", knownvalue.Bool(false)), check("allowed_models", knownvalue.SetSizeExact(2)),
				check("key_suffix", knownvalue.StringExact("5678")),
			}},
			// Manage just one filter. The other imported restrictions must
			// survive the full policy replacement, even without a secret.
			{Config: cfg(`allowed_models = ["gpt-5.4"]`), ConfigStateChecks: []statecheck.StateCheck{
				check("enabled", knownvalue.Bool(false)), check("allowed_models", knownvalue.SetSizeExact(1)),
				check("allowed_team_ids", knownvalue.SetSizeExact(1)), check("allowed_api_key_ids", knownvalue.SetSizeExact(1)),
				check("allowed_user_ids", knownvalue.SetSizeExact(1)), check("key_suffix", knownvalue.StringExact("5678")),
			}},
			{Config: cfg("allowed_models = null"), ConfigStateChecks: []statecheck.StateCheck{
				check("enabled", knownvalue.Bool(false)), check("allowed_models", knownvalue.Null()),
				check("allowed_team_ids", knownvalue.SetSizeExact(1)), check("allowed_api_key_ids", knownvalue.SetSizeExact(1)),
				check("allowed_user_ids", knownvalue.SetSizeExact(1)),
			}},
		},
	})
	if n := h.fake.callCount("set_provider_key"); n != 1 {
		t.Errorf("set_provider_key called %d times, want only the explicit rotation", n)
	}
	if n := h.fake.callCount("set_provider_key_policy"); n != 2 {
		t.Errorf("set_provider_key_policy called %d times, want only the explicit filter change and clear", n)
	}
}

func TestProviderKeyPolicyRejectsStalePlans(t *testing.T) {
	const addr = "aireserve_provider_key.k"
	for _, tc := range []struct {
		name           string
		rotate, policy bool
	}{
		{"policy_only", false, true},
		{"rotation_with_policy", true, true},
		{"rotation_only", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			initial := h.config(`
resource "aireserve_provider_key" "k" {
  model_provider = "openai"
  key_wo = "original-aaaa"
  key_wo_version = "1"
}`)
			edit := initial
			models := statecheck.ExpectKnownValue(addr, tfjsonpath.New("allowed_models"), knownvalue.Null())
			if tc.policy {
				edit = strings.Replace(initial, "\n}", "\n  allowed_models = [\"gpt-5.4\"]\n}", 1)
				models = expectSet(addr, "allowed_models", "gpt-5.4")
			}
			op, suffix := "set_provider_key_policy", "aaaa"
			if tc.rotate {
				edit = strings.NewReplacer("original-aaaa", "rotated-bbbb", `"1"`, `"2"`).Replace(edit)
				op, suffix = "set_provider_key", "bbbb"
			}
			// Another administrator saves a pause and team restriction after
			// the plan and even the confirmation proposal, just before commit.
			h.fake.onCall = func(operation string, in map[string]any) {
				if operation == op && in["createOnly"] != true {
					h.fake.org.keyPolicies["openai"] = map[string]any{"enabled": false, "allowedTeamIds": []string{workspaceTeamID}}
					h.fake.onCall = nil
				}
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: initial},
					{Config: edit, ExpectError: regexpMust(`policy changed[\s\S]*new\s+plan`)},
					{Config: edit, PreConfig: func() {
						h.fake.mu.Lock()
						defer h.fake.mu.Unlock()
						current := h.fake.org.keyPolicies["openai"]
						if current["enabled"] != false || current["allowedModels"] != nil || h.fake.org.providerKeys["openai"] != "original-aaaa" {
							t.Error("stale plan changed the policy or secret")
						}
					}, ConfigStateChecks: []statecheck.StateCheck{
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("key_suffix"), knownvalue.StringExact(suffix)),
						expectSet(addr, "allowed_team_ids", workspaceTeamID),
						models,
					}},
				},
			})
		})
	}
}

func TestProviderKeyPolicyRequiresConditionalWrites(t *testing.T) {
	h := newHarness(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/admin/ops" {
			_, _ = w.Write([]byte(`{"ops":[
				{"id":"set_provider_key","inputSchema":{"properties":{"createOnly":{},"enabled":{},"allowedTeamIds":{},"allowedUserIds":{},"allowedApiKeyIds":{},"allowedModels":{}}}},
				{"id":"set_provider_key_policy","inputSchema":{"properties":{"enabled":{}}}}
			]}`))
			return
		}
		h.fake.handle(w, r)
	}))
	defer server.Close()
	t.Setenv(admin.BaseURLEnv, server.URL)
	config := func(version, extra string) string {
		return h.config(`
resource "aireserve_provider_key" "k" {
  model_provider = "openai"
  key_wo = "example-1234"
  key_wo_version = "` + version + `"
  ` + extra + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config("1", "")},
			{Config: config("1", "enabled = false"), ExpectError: regexpMust(`set_provider_key_policy\.expectedPolicy`)},
			{Config: config("2", "enabled = false"), ExpectError: regexpMust(`set_provider_key\.expectedPolicy`)},
			{Config: config("2", ""), ExpectError: regexpMust(`set_provider_key\.expectedPolicy`)},
		},
	})
	if h.fake.callCount("confirm:set_provider_key_policy") != 0 || h.fake.callCount("confirm:set_provider_key") != 1 {
		t.Fatal("an unsupported policy write reached the server")
	}
}

func TestProviderKeyPolicyValidation(t *testing.T) {
	h := newHarness(t)
	cfg := func(filter string) string {
		return h.config(`resource "aireserve_provider_key" "k" {
  model_provider = "openai"
  key_wo = "test-key-1234"
  ` + filter + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("allowed_team_ids = []"), PlanOnly: true, ExpectError: regexpMust(`allowed_team_ids[\s\S]*at least 1`)},
			{Config: cfg("allowed_user_ids = [null]"), PlanOnly: true, ExpectError: regexpMust(`allowed_user_ids`)},
			{Config: cfg(`allowed_user_ids = ["ABC12345-0000-4000-8000-000000000001"]`), PlanOnly: true, ExpectError: regexpMust(`allowed_user_ids[\s\S]*lowercase UUID`)},
			{Config: cfg(`allowed_models = [" "]`), PlanOnly: true, ExpectError: regexpMust(`allowed_models[\s\S]*blank`)},
			{Config: cfg(`allowed_models = ["gpt-5.4"]`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_provider_key.k", tfjsonpath.New("enabled"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue("aireserve_provider_key.k", tfjsonpath.New("allowed_team_ids"), knownvalue.Null()),
				statecheck.ExpectKnownValue("aireserve_provider_key.k", tfjsonpath.New("allowed_models"), knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact("gpt-5.4")})),
			}},
		},
	})
}
