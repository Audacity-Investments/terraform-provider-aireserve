package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const policyConfig = `
resource "aireserve_federation_policy" "runner" {
  name            = "Deploy"
  issuer          = "https://token.actions.githubusercontent.com"
  audience        = "https://api.aireserve.com"
  subject_pattern = "repo:acme/infra:ref:refs/heads/main"
}`

func TestFederationPolicyLifecycleAndInventory(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_federation_policy.runner"
	const inventory = "data.aireserve_federation_policies.all"
	initial := h.config(policyConfig + `
data "aireserve_federation_policies" "all" {
  depends_on = [aireserve_federation_policy.runner]
}`)
	replacement := strings.Replace(initial, `githubusercontent.com"`, `githubusercontent.com/"
  max_token_minutes = 15
  scopes = ["mcp:read"]`, 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: initial, ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "scopes", "mcp:read", "mcp:write"),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("max_token_minutes"), knownvalue.Int64Exact(60)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("last_used_at"), knownvalue.Null()),
				statecheck.ExpectKnownValue(inventory, tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue(inventory, tfjsonpath.New("truncated"), knownvalue.Bool(false)),
				statecheck.ExpectKnownValue(inventory, tfjsonpath.New("policies").AtSliceIndex(0).AtMapKey("created_by_email"), knownvalue.StringExact("admin@example.org")),
			}},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{Config: replacement, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
			}, ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "scopes", "mcp:read"),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("max_token_minutes"), knownvalue.Int64Exact(15)),
			}},
			{Config: replacement, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				h.fake.settings.federationPolicies = nil
			}, Config: replacement, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
			}},
		},
	})
	if h.fake.callCount("create_federation_policy") != 3 || h.fake.callCount("delete_federation_policy") != 2 || len(h.fake.settings.federationPolicies) != 0 {
		t.Fatal("expected create, replacement, recreation after drift and destroy")
	}
}

func TestFederationPolicyProtectsOwnLogin(t *testing.T) {
	h := federatedHarness(t, "oidc.test")
	h.fake.settings.federationPolicies = []map[string]any{{
		"policyId": testPolicyID, "name": "Deploy", "issuer": "https://token.actions.githubusercontent.com",
		"audience": "https://api.aireserve.com", "subjectPattern": "repo:acme/infra:ref:refs/heads/main",
		"scopes": []string{"mcp:read", "mcp:write"}, "maxTokenMinutes": 60, "createdAt": fakeNow,
	}}
	login := `
provider "aireserve" {
  federation_policy_id = "` + testPolicyID + `"
  oidc_token = "oidc.test"
}`
	guard := regexpMust("Cannot remove the provider's own federation policy")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: login + policyConfig + `
import {
  to = aireserve_federation_policy.runner
  id = "` + testPolicyID + `"
}`},
			{Config: login + strings.Replace(policyConfig, "main", "dev", 1), ExpectError: guard},
			{Config: login, ExpectError: guard},
			// A separate credential can take over and destroy it normally.
			{Config: `provider "aireserve" { management_token = "` + testToken + `" }` + policyConfig},
		},
	})
	if h.fake.callCount("delete_federation_policy") != 1 || h.fake.callCount("create_federation_policy") != 0 {
		t.Fatal("the current sign-in policy was replaced or removed")
	}
}

func TestFederationPolicyValidation(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(strings.Replace(policyConfig, "https://token", "http://token", 1)), ExpectError: regexpMust("Invalid OIDC issuer")},
			{Config: h.config(strings.Replace(policyConfig, "repo:", "*", 1)), ExpectError: regexpMust("literal prefix")},
			{Config: h.config(strings.Replace(policyConfig, "}", "  max_token_minutes = 721\n}", 1)), ExpectError: regexpMust("720")},
			{Config: h.config(strings.Replace(policyConfig, "}", "  scopes = [\"unknown\"]\n}", 1)), ExpectError: regexpMust("mcp:read")},
		},
	})
	if h.fake.callCount("create_federation_policy") != 0 {
		t.Fatal("invalid policy reached the server")
	}
}
