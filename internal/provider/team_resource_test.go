package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestTeamLifecycle(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
resource "aireserve_team" "data" {
  name           = "Data"
  parent_team_id = aireserve_team.platform.id
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team.platform", tfjsonpath.New("name"), knownvalue.StringExact("Platform")),
					statecheck.ExpectKnownValue("aireserve_team.platform", tfjsonpath.New("parent_team_id"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team.platform", tfjsonpath.New("member_count"), knownvalue.Int64Exact(0)),
					statecheck.ExpectKnownValue("aireserve_team.data", tfjsonpath.New("parent_team_id"), knownvalue.NotNull()),
				},
			},
			// Rename in place: rename_team, no replacement.
			{
				Config: h.config(`
resource "aireserve_team" "platform" { name = "Platform Engineering" }
resource "aireserve_team" "data" {
  name           = "Data"
  parent_team_id = aireserve_team.platform.id
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team.platform", tfjsonpath.New("name"), knownvalue.StringExact("Platform Engineering")),
				},
			},
			// Import by id round-trips.
			{
				ResourceName:      "aireserve_team.data",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
	if n := h.fake.callCount("create_team"); n != 2 {
		t.Errorf("create_team called %d times, want 2 (rename must not replace)", n)
	}
	if n := h.fake.callCount("rename_team"); n != 1 {
		t.Errorf("rename_team called %d times, want 1", n)
	}
	if n := h.fake.callCount("delete_team"); n != 2 {
		t.Errorf("delete_team called %d times, want 2 (destroy at the end)", n)
	}
}

func TestTeamGoneOutsideTerraformIsRecreated(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_team" "t" { name = "Ephemeral" }`)},
			{
				// Delete it behind Terraform's back: the next refresh gets
				// code: not_found (HTTP 404) and plans a recreation, never an error.
				PreConfig: func() {
					h.fake.mu.Lock()
					for id := range h.fake.teams {
						delete(h.fake.teams, id)
					}
					h.fake.mu.Unlock()
				},
				Config:             h.config(`resource "aireserve_team" "t" { name = "Ephemeral" }`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestTeamDataSource(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "t" { name = "Finance" }
resource "aireserve_team_budget" "b" {
  team_id              = aireserve_team.t.id
  allocation_usd       = 500
  team_keys_budget_usd = 100
}
data "aireserve_team" "t" {
  id         = aireserve_team.t.id
  depends_on = [aireserve_team_budget.b]
}`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_team.t", tfjsonpath.New("name"), knownvalue.StringExact("Finance")),
				statecheck.ExpectKnownValue("data.aireserve_team.t", tfjsonpath.New("allocation_usd"), knownvalue.Float64Exact(500)),
				statecheck.ExpectKnownValue("data.aireserve_team.t", tfjsonpath.New("team_keys_budget_usd"), knownvalue.Float64Exact(100)),
				statecheck.ExpectKnownValue("data.aireserve_team.t", tfjsonpath.New("budget_period"), knownvalue.StringExact("monthly")),
			},
		}},
	})
}
