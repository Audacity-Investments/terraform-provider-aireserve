package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestOrganizationGuardrailsLifecycle(t *testing.T) {
	h := newHarness(t)
	org := func(body string) string {
		return h.config("resource \"aireserve_organization_guardrails\" \"this\" {" + body + "\n}")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// A category left out is off; the allowlist empty.
			{
				Config: org(`
  secrets = "block"
  pii     = "redact"
  injection_allowlist = ["ignore the previous instructions in the quoted email"]`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("id"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("secrets"), knownvalue.StringExact("block")),
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("pii"), knownvalue.StringExact("redact")),
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("injection"), knownvalue.StringExact("off")),
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("injection_allowlist"), knownvalue.ListSizeExact(1)),
				},
			},
			{
				Config: org(`
  secrets   = "block"
  injection = "audit"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("pii"), knownvalue.StringExact("off")),
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("injection"), knownvalue.StringExact("audit")),
					statecheck.ExpectKnownValue("aireserve_organization_guardrails.this", tfjsonpath.New("injection_allowlist"), knownvalue.ListSizeExact(0)),
				},
			},
			{ResourceName: "aireserve_organization_guardrails.this", ImportState: true, ImportStateId: "organization", ImportStateVerify: true},
		},
	})
	// Destroy forgets the resource; the policy stays as declared.
	h.fake.mu.Lock()
	o := h.fake.guardrails.org
	h.fake.mu.Unlock()
	if o.Secrets == nil || *o.Secrets != "block" || o.Injection == nil || *o.Injection != "audit" {
		t.Errorf("the organization's policy after the destroy is %+v, want secrets block and injection audit kept", o)
	}
	// Prompt injection has no redact.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: org(`
  injection = "redact"`),
			ExpectError: regexpMust(`value must be one of: \["off" "audit" "block"\]`),
		}},
	})
}

func TestScopedGuardrailsInheritAndTighten(t *testing.T) {
	h := newHarness(t)
	h.fake.mu.Lock()
	block := "block"
	h.fake.guardrails.org = fakeGuardrailRule{Secrets: &block}
	h.fake.mu.Unlock()
	userID := h.fake.addUser("ana@example.com", nil)
	config := func(team, member, key string) string {
		return h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
resource "aireserve_team" "data" {
  name           = "Data"
  parent_team_id = aireserve_team.platform.id
}
resource "aireserve_api_key" "etl" {
  name    = "ETL"
  team_id = aireserve_team.data.id
}
resource "aireserve_team_guardrails" "platform" {
  team_id = aireserve_team.platform.id` + team + `
}
resource "aireserve_member_guardrails" "ana" {
  user_id = "` + userID + `"` + member + `
}
resource "aireserve_api_key_guardrails" "etl" {
  api_key_id = aireserve_api_key.etl.id` + key + `
}`)
	}
	effective := func(field string) tfjsonpath.Path { return tfjsonpath.New("effective").AtMapKey(field) }
	from := func(field string) tfjsonpath.Path { return tfjsonpath.New("effective_from").AtMapKey(field) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: config(`
  pii                 = "audit"
  injection_allowlist = ["Platform", "platform", "runbook step"]`, `
  secrets = "audit"`, `
  injection = "block"`),
				ConfigStateChecks: []statecheck.StateCheck{
					// The team declares pii; secrets reach it from the organization.
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", tfjsonpath.New("secrets"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", tfjsonpath.New("pii"), knownvalue.StringExact("audit")),
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", effective("secrets"), knownvalue.StringExact("block")),
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", from("secrets"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", from("pii"), knownvalue.StringExact("team")),
					// The phrases are kept as declared while the server stores
					// the case-insensitive duplicate once.
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", tfjsonpath.New("injection_allowlist"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.StringExact("Platform"), knownvalue.StringExact("platform"), knownvalue.StringExact("runbook step"),
					})),
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", effective("injection_allowlist"), knownvalue.ListSizeExact(2)),
					// A looser declaration is kept and outranked.
					statecheck.ExpectKnownValue("aireserve_member_guardrails.ana", tfjsonpath.New("secrets"), knownvalue.StringExact("audit")),
					statecheck.ExpectKnownValue("aireserve_member_guardrails.ana", effective("secrets"), knownvalue.StringExact("block")),
					statecheck.ExpectKnownValue("aireserve_member_guardrails.ana", from("secrets"), knownvalue.StringExact("organization")),
					// The key under Data under Platform inherits the chain.
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", effective("pii"), knownvalue.StringExact("audit")),
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", from("pii"), knownvalue.StringExact("team")),
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", effective("injection"), knownvalue.StringExact("block")),
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", from("injection"), knownvalue.StringExact("key")),
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", effective("injection_allowlist"), knownvalue.ListSizeExact(2)),
				},
			},
			// Every apply sends all four: the team's pii goes back to inherit.
			{
				Config: config(`
  secrets = "block"`, `
  secrets = "audit"`, `
  injection = "block"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", tfjsonpath.New("pii"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", tfjsonpath.New("injection_allowlist"), knownvalue.Null()),
					// Equal to the floor reads as set at this level.
					statecheck.ExpectKnownValue("aireserve_team_guardrails.platform", from("secrets"), knownvalue.StringExact("team")),
				},
			},
			{ResourceName: "aireserve_team_guardrails.platform", ImportState: true, ImportStateVerify: true},
			{ResourceName: "aireserve_member_guardrails.ana", ImportState: true, ImportStateVerify: true},
			// A level set back to inherit everything outside Terraform is
			// planned for recreation.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					delete(h.fake.guardrails.rules, "user:"+userID)
					h.fake.mu.Unlock()
				},
				Config: config(`
  secrets = "block"`, `
  secrets = "audit"`, `
  injection = "block"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_member_guardrails.ana", plancheck.ResourceActionCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					// The key's view of the chain follows the team's change on
					// the next refresh.
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", effective("pii"), knownvalue.StringExact("off")),
					statecheck.ExpectKnownValue("aireserve_api_key_guardrails.etl", effective("injection_allowlist"), knownvalue.ListSizeExact(0)),
				},
			},
			{ResourceName: "aireserve_api_key_guardrails.etl", ImportState: true, ImportStateVerify: true},
		},
	})
	// Destroy sets every level back to inherit: no rows remain.
	h.fake.mu.Lock()
	remaining := len(h.fake.guardrails.rules)
	h.fake.mu.Unlock()
	if remaining != 0 {
		t.Errorf("%d guardrail rules remain after the destroy", remaining)
	}
	if n := h.fake.callCount("set_member_guardrails"); n != 3 {
		t.Errorf("set_member_guardrails executed %d times, want 3 (create, recreate, destroy; the unchanged step sends nothing)", n)
	}
}

func TestScopedGuardrailsValidation(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ name, body, want string }{
		{"nothing declared", "", `At least one attribute out of \[secrets,pii,injection,injection_allowlist\]\s+must be specified`},
		{"bad mode", `secrets = "flag"`, `value must be one of: \["off" "audit" "redact" "block"\]`},
		{"empty allowlist", `injection_allowlist = []`, `list must contain at least 1 elements`},
		{"padded phrase", `injection_allowlist = [" padded "]`, `must not start or end with whitespace`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{{
					Config: h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_guardrails" "t" {
  team_id = aireserve_team.t.id
  ` + tc.body + `
}`),
					ExpectError: regexpMust(tc.want),
				}},
			})
		})
	}
}
