package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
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

func TestTeamBudgetCreateWithExistingRateLimits(t *testing.T) {
	h := newHarness(t)
	const id = "7ea40001-0000-4000-8000-000000000000"
	allocation, zero := 1000.0, 0.0 // Zero is a stored restriction, not an absent window.
	h.fake.teams[id] = &fakeTeam{ID: id, AllocationUsd: &allocation, RateLimits: fakeRateLimits{TPD: &zero}}
	sent := recordInputs(h, "set_team_cap")
	budget := `resource "aireserve_team_budget" "b" {
  team_id        = "` + id + `"
  allocation_usd = 1000
}`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config:      h.config(budget),
				ExpectError: regexpMust(`Team rate limits already exist[\s\S]*Import`),
			},
			{
				PreConfig: func() {
					if len(sent()) != 0 || h.fake.callCount("remove_team_cap") != 0 {
						t.Fatal("create must not overwrite a budget with unplanned rate limit removals")
					}
				},
				Config: h.config(budget + `
import {
  to = aireserve_team_budget.b
  id = "` + id + `"
}`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_team_budget.b", plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("rate_limit"), knownvalue.Null()),
				},
			},
		},
	})
	inputs := sent()
	if len(inputs) != 1 {
		t.Fatalf("expected one budget write after import, got %v", inputs)
	}
	for _, field := range rateLimitFields {
		if value, ok := inputs[0][field.param]; !ok || value != nil {
			t.Errorf("imported budget did not clear %s: %v", field.param, inputs[0])
		}
	}
}

func TestTeamBudgetCreateWithoutRateLimitOnOlderServer(t *testing.T) {
	h := newHarness(t)
	const id = "7ea40001-0000-4000-8000-000000000000"
	team := &fakeTeam{ID: id}
	h.fake.teams[id] = team
	sent := recordInputs(h, "set_team_cap")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/admin/get_team" {
			h.fake.handle(w, req)
			return
		}
		// Older get_team replies omit the four rate limit fields entirely.
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		_ = json.NewEncoder(w).Encode(executed("Team", map[string]any{
			"teamId": team.ID, "allocatedUsd": team.AllocationUsd, "budgetPeriod": "monthly",
		}).body)
	}))
	defer server.Close()
	t.Setenv(admin.BaseURLEnv, server.URL)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`resource "aireserve_team_budget" "b" {
  team_id        = "` + id + `"
  allocation_usd = 1000
}`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_team_budget.b", tfjsonpath.New("rate_limit"), knownvalue.Null()),
			},
		}},
	})
	inputs := sent()
	if len(inputs) != 1 {
		t.Fatalf("expected one budget write, got %v", inputs)
	}
	for _, field := range rateLimitFields {
		if _, ok := inputs[0][field.param]; ok {
			t.Errorf("sent unsupported field %s: %v", field.param, inputs[0])
		}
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
