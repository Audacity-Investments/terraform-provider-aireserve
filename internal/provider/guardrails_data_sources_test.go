package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestGuardrailsDataSources(t *testing.T) {
	h := newHarness(t)
	block, audit, redact := "block", "audit", "redact"
	h.fake.guardrails.org = fakeGuardrailRule{Secrets: &block, Allowlist: []string{"runbook"}}
	for i := range 25 {
		team := fmt.Sprintf("team-%02d", i)
		h.fake.teams[team] = &fakeTeam{ID: team, Name: "Team " + team}
		h.fake.guardrails.rules["team:"+team] = &fakeGuardrailRule{Pii: &redact, Allowlist: []string{"playbook"}}
	}
	team := "team-00"
	user := h.fake.addUser("ana@example.org", &team)
	h.fake.guardrails.rules["user:"+user] = &fakeGuardrailRule{Secrets: &audit}
	h.fake.keys["z"] = &fakeKey{ID: "z", Name: "Personal", UserID: &user}
	h.fake.keys["unmanaged"] = &fakeKey{ID: "unmanaged", Name: "Inherited", TeamID: &team}
	h.fake.guardrails.rules["key:z"] = &fakeGuardrailRule{Injection: &block}
	const list = "data.aireserve_guardrail_rules.all"
	const single = "data.aireserve_guardrails."
	last := tfjsonpath.New("rules").AtSliceIndex(26)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
data "aireserve_guardrails" "org" {}
data "aireserve_guardrails" "team" { team_id = "team-00" }
data "aireserve_guardrails" "member" { user_id = "` + user + `" }
data "aireserve_guardrails" "personal" { api_key_id = "z" }
data "aireserve_guardrails" "inherited" { api_key_id = "unmanaged" }
data "aireserve_guardrail_rules" "all" {}`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(single+"org", tfjsonpath.New("scope"), knownvalue.StringExact("organization")),
				statecheck.ExpectKnownValue(single+"team", tfjsonpath.New("effective").AtMapKey("pii"), knownvalue.StringExact("redact")),
				statecheck.ExpectKnownValue(single+"member", tfjsonpath.New("declared").AtMapKey("secrets"), knownvalue.StringExact("audit")),
				statecheck.ExpectKnownValue(single+"member", tfjsonpath.New("effective").AtMapKey("secrets"), knownvalue.StringExact("block")),
				statecheck.ExpectKnownValue(single+"personal", tfjsonpath.New("effective_from").AtMapKey("secrets"), knownvalue.StringExact("organization")),
				statecheck.ExpectKnownValue(single+"inherited", tfjsonpath.New("inherits"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue(single+"inherited", tfjsonpath.New("declared").AtMapKey("injection_allowlist"), knownvalue.Null()),
				statecheck.ExpectKnownValue(single+"inherited", tfjsonpath.New("effective").AtMapKey("injection_allowlist"), knownvalue.ListSizeExact(2)),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("organization").AtMapKey("effective").AtMapKey("secrets"), knownvalue.StringExact("block")),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("total_count"), knownvalue.Int64Exact(27)),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("rules"), knownvalue.ListSizeExact(27)),
				statecheck.ExpectKnownValue(list, last.AtMapKey("owner"), knownvalue.StringExact("ana@example.org")),
				statecheck.ExpectKnownValue(list, last.AtMapKey("team"), knownvalue.Null()),
				statecheck.ExpectKnownValue(list, last.AtMapKey("effective_from").AtMapKey("pii"), knownvalue.StringExact("team")),
				statecheck.ExpectKnownValue(list, last.AtMapKey("effective").AtMapKey("injection"), knownvalue.StringExact("block")),
			}},
			{Config: h.config(`
data "aireserve_guardrails" "ambiguous" {
  team_id    = "team-00"
  api_key_id = "z"
}`), ExpectError: regexpMust("Invalid Attribute Combination")},
			{Config: h.config(`data "aireserve_guardrails" "missing" { api_key_id = "none" }`), ExpectError: regexpMust("get_api_key_guardrails failed")},
		},
	})
}
