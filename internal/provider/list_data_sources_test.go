package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestListDataSources(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_budget" "b" {
  team_id        = aireserve_team.t.id
  allocation_usd = 5000
}
resource "aireserve_api_key" "ci" { name = "CI" }
resource "aireserve_provider_key" "oa" {
  model_provider = "openai"
  key_wo         = "sk-live-aaaa"
}
resource "aireserve_trace_export_destination" "hc" {
  kind     = "otlp"
  name     = "Honeycomb"
  endpoint = "https://api.honeycomb.io"
}
resource "aireserve_customer_budget" "acme" {
  end_customer_id = "acme"
  amount_usd      = 100
  period          = "monthly"
}
resource "aireserve_user_spend_cap" "ana" {
  user_id = "` + userID + `"
  cap_usd = 25
}
resource "aireserve_routing" "org" {
  default_model_id = "auto"
}

data "aireserve_teams" "all" { depends_on = [aireserve_team_budget.b] }
data "aireserve_api_keys" "all" { depends_on = [aireserve_api_key.ci] }
data "aireserve_org_users" "all" {}
data "aireserve_provider_keys" "all" { depends_on = [aireserve_provider_key.oa] }
data "aireserve_cloud_accounts" "all" {}
data "aireserve_trace_export_destinations" "all" { depends_on = [aireserve_trace_export_destination.hc] }
data "aireserve_wallet" "w" {}
data "aireserve_customer_budgets" "all" { depends_on = [aireserve_customer_budget.acme] }
data "aireserve_user_spend_caps" "all" { depends_on = [aireserve_user_spend_cap.ana] }
data "aireserve_data_rules" "all" {}
data "aireserve_chat_history_rules" "all" {}
data "aireserve_routing" "r" { depends_on = [aireserve_routing.org] }
data "aireserve_organization_branding" "b" {}
`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_teams.all", tfjsonpath.New("teams").AtSliceIndex(0).AtMapKey("allocation_usd"), knownvalue.Float64Exact(5000)),
				statecheck.ExpectKnownValue("data.aireserve_teams.all", tfjsonpath.New("budget_period"), knownvalue.StringExact("monthly")),
				statecheck.ExpectKnownValue("data.aireserve_api_keys.all", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("bound_to"), knownvalue.StringExact("organization")),
				statecheck.ExpectKnownValue("data.aireserve_api_keys.all", tfjsonpath.New("active_count"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue("data.aireserve_org_users.all", tfjsonpath.New("users").AtSliceIndex(0).AtMapKey("email"), knownvalue.StringExact("ana@example.com")),
				statecheck.ExpectKnownValue("data.aireserve_provider_keys.all", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("key_suffix"), knownvalue.StringExact("aaaa")),
				statecheck.ExpectKnownValue("data.aireserve_cloud_accounts.all", tfjsonpath.New("accounts"), knownvalue.ListSizeExact(0)),
				statecheck.ExpectKnownValue("data.aireserve_trace_export_destinations.all", tfjsonpath.New("destinations").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("otlp")),
				statecheck.ExpectKnownValue("data.aireserve_trace_export_destinations.all", tfjsonpath.New("limit"), knownvalue.Int64Exact(10)),
				statecheck.ExpectKnownValue("data.aireserve_wallet.w", tfjsonpath.New("balance_usd"), knownvalue.Float64Exact(1234.56)),
				statecheck.ExpectKnownValue("data.aireserve_customer_budgets.all", tfjsonpath.New("budgets").AtSliceIndex(0).AtMapKey("end_customer_id"), knownvalue.StringExact("acme")),
				statecheck.ExpectKnownValue("data.aireserve_user_spend_caps.all", tfjsonpath.New("caps").AtSliceIndex(0).AtMapKey("cap_usd"), knownvalue.Float64Exact(25)),
				statecheck.ExpectKnownValue("data.aireserve_data_rules.all", tfjsonpath.New("rules"), knownvalue.ListSizeExact(0)),
				statecheck.ExpectKnownValue("data.aireserve_chat_history_rules.all", tfjsonpath.New("organization").AtMapKey("chat_history"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue("data.aireserve_routing.r", tfjsonpath.New("default_model_id"), knownvalue.StringExact("auto")),
				statecheck.ExpectKnownValue("data.aireserve_routing.r", tfjsonpath.New("provider_preference").AtMapKey("preset"), knownvalue.StringExact("balanced")),
				statecheck.ExpectKnownValue("data.aireserve_routing.r", tfjsonpath.New("tier_switching"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data.aireserve_routing.r", tfjsonpath.New("byo_endpoint"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data.aireserve_organization_branding.b", tfjsonpath.New("whitelabeling_enabled"), knownvalue.Bool(false)),
			},
		}},
	})
}
