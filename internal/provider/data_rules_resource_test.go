package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestTeamDataRulesLifecycle(t *testing.T) {
	h := newHarness(t)
	rules := func(body string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_data_rules" "r" {
  team_id = aireserve_team.t.id` + body + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: rules("\n  zero_retention_only = \"on\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_data_rules.r", tfjsonpath.New("zero_retention_only"), knownvalue.StringExact("on")),
					statecheck.ExpectKnownValue("aireserve_team_data_rules.r", tfjsonpath.New("prc_models_blocked"), knownvalue.StringExact("inherit")),
					statecheck.ExpectKnownValue("aireserve_team_data_rules.r", tfjsonpath.New("applies").AtMapKey("zero_retention_only"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_team_data_rules.r", tfjsonpath.New("applies").AtMapKey("prc_models_blocked"), knownvalue.Bool(false)),
				},
			},
			{
				Config: rules("\n  prc_models_blocked = \"on\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_data_rules.r", tfjsonpath.New("zero_retention_only"), knownvalue.StringExact("inherit")),
					statecheck.ExpectKnownValue("aireserve_team_data_rules.r", tfjsonpath.New("prc_models_blocked"), knownvalue.StringExact("on")),
				},
			},
			{ResourceName: "aireserve_team_data_rules.r", ImportState: true, ImportStateVerify: true},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for k := range h.fake.org.dataRules {
						delete(h.fake.org.dataRules, k)
					}
					h.fake.mu.Unlock()
				},
				Config: rules("\n  prc_models_blocked = \"on\""),
			},
		},
	})
	if n := h.fake.callCount("set_team_data_rules"); n != 4 {
		t.Errorf("set_team_data_rules called %d times, want 4 (create, update, re-apply, destroy=all inherit)", n)
	}
}

func TestMemberAndAPIKeyDataRules(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_api_key" "ci" { name = "CI" }
resource "aireserve_member_data_rules" "ana" {
  user_id                 = "` + userID + `"
  training_models_blocked = "on"
}
resource "aireserve_api_key_data_rules" "ci" {
  api_key_id                          = aireserve_api_key.ci.id
  unverified_retention_models_blocked = "on"
}
data "aireserve_data_rules" "all" { depends_on = [aireserve_member_data_rules.ana, aireserve_api_key_data_rules.ci] }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member_data_rules.ana", tfjsonpath.New("applies").AtMapKey("training_models_blocked"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_api_key_data_rules.ci", tfjsonpath.New("unverified_retention_models_blocked"), knownvalue.StringExact("on")),
					statecheck.ExpectKnownValue("data.aireserve_data_rules.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(2)),
					statecheck.ExpectKnownValue("data.aireserve_data_rules.all", tfjsonpath.New("organization").AtMapKey("prc_models_blocked"), knownvalue.Bool(true)),
				},
			},
			{ResourceName: "aireserve_member_data_rules.ana", ImportState: true, ImportStateVerify: true},
			{ResourceName: "aireserve_api_key_data_rules.ci", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestDataRulesRevokedKeyIsTheServersFailure(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_api_key_data_rules" "x" {
  api_key_id          = "00000000-0000-4000-8000-000000000000"
  zero_retention_only = "on"
}`),
			ExpectError: regexpMust(`set_api_key_data_rules failed[\s\S]*Key not found`),
		}},
	})
}
