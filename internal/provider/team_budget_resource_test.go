package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestTeamBudgetLifecycle(t *testing.T) {
	h := newHarness(t)
	budget := func(allocation, keys string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_budget" "b" {
  team_id        = aireserve_team.t.id
  allocation_usd = ` + allocation + keys + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: budget("5000", "\n  team_keys_budget_usd = 1500"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("allocation_usd"), knownvalue.Float64Exact(5000)),
					statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("team_keys_budget_usd"), knownvalue.Float64Exact(1500)),
					statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("budget_period"), knownvalue.StringExact("monthly")),
				},
			},
			// Drop the keys budget: set_team_cap with teamKeysBudgetUsd: null.
			{
				Config: budget("6000", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("allocation_usd"), knownvalue.Float64Exact(6000)),
					statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("team_keys_budget_usd"), knownvalue.Null()),
				},
			},
			{
				ResourceName:      "aireserve_team_budget.b",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
	if n := h.fake.callCount("remove_team_cap"); n != 1 {
		t.Errorf("remove_team_cap called %d times, want 1 (destroy)", n)
	}
	if n := h.fake.callCount("set_team_cap"); n != 2 {
		t.Errorf("set_team_cap called %d times, want 2", n)
	}
}

func TestTeamBudgetServerRefusalIsTheApplyError(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_budget" "b" {
  team_id              = aireserve_team.t.id
  allocation_usd       = 100
  team_keys_budget_usd = 500
}`),
			ExpectError: regexpMust(`set_team_cap failed[\s\S]*has to fit in the team's own budget`),
		}},
	})
}
