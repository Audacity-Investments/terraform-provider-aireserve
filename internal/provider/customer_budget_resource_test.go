package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestCustomerBudgetLifecycle(t *testing.T) {
	h := newHarness(t)
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "set_customer_budget" && in["amountUsd"] == float64(9000) {
			for _, field := range []string{"hardStop", "alertThresholds"} {
				if _, sent := in[field]; sent {
					t.Errorf("amount-only change replayed %s", field)
				}
			}
		}
	}
	budget := func(amount, extra string) string {
		return h.config(`
resource "aireserve_customer_budget" "acme" {
  end_customer_id = "acme-corp"
  amount_usd      = ` + amount + `
  period          = "monthly"` + extra + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: budget("5000", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("id"), knownvalue.StringExact("acme-corp")),
					// Server defaults for a new budget, read back.
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("hard_stop"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("alert_thresholds"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.Int64Exact(50), knownvalue.Int64Exact(80), knownvalue.Int64Exact(100),
					})),
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("spent_usd"), knownvalue.Float64Exact(12.34)),
				},
			},
			{
				Config: budget("8000", "\n  hard_stop        = true\n  alert_thresholds = [90]"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("amount_usd"), knownvalue.Float64Exact(8000)),
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("hard_stop"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("alert_thresholds"), knownvalue.ListExact([]knownvalue.Check{knownvalue.Int64Exact(90)})),
				},
			},
			{ResourceName: "aireserve_customer_budget.acme", ImportState: true, ImportStateVerify: true},
			{
				Config: budget("9000", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("hard_stop"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("alert_thresholds"), knownvalue.ListExact([]knownvalue.Check{knownvalue.Int64Exact(90)})),
				},
			},
		},
	})
	if n := h.fake.callCount("set_customer_budget"); n != 3 {
		t.Errorf("set_customer_budget called %d times, want 3", n)
	}
	if n := h.fake.callCount("remove_customer_budget"); n != 1 {
		t.Errorf("remove_customer_budget called %d times, want 1", n)
	}
}

// The CLI saves the plan before this check and applies it without refreshing.
type changeBudgetAfterPlan func()

func (change changeBudgetAfterPlan) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	change()
}

func TestCustomerBudgetOmittedSettingsDriftAfterPlan(t *testing.T) {
	const addr = "aireserve_customer_budget.acme"
	for _, tc := range []struct {
		omitted, configured string
		edit                func(*fakeCustomerBudget)
	}{
		{"hardStop", "alert_thresholds = [90]", func(b *fakeCustomerBudget) { b.HardStop = true }},
		{"alertThresholds", "hard_stop = true", func(b *fakeCustomerBudget) { b.Thresholds = []float64{90} }},
	} {
		t.Run(tc.omitted, func(t *testing.T) {
			h := newHarness(t)
			h.fake.onCall = func(op string, in map[string]any) {
				if _, sent := in[tc.omitted]; op == "set_customer_budget" && sent {
					t.Errorf("sent omitted %s: %v", tc.omitted, in)
				}
			}
			initial := h.config(`
resource "aireserve_customer_budget" "acme" {
  end_customer_id = "acme-corp"
  amount_usd = 100
  period = "monthly"
}`)
			update := strings.Replace(initial, "amount_usd = 100", "amount_usd = 200\n  "+tc.configured, 1)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: initial},
					{
						Config: update,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
							changeBudgetAfterPlan(func() {
								h.fake.mu.Lock()
								defer h.fake.mu.Unlock()
								tc.edit(h.fake.org.customers["acme-corp"])
							}),
						}},
						ExpectError: regexpMust(`(?i)customer budget changed[\s\S]*new\s+plan`),
					},
					{
						PreConfig: func() {
							if h.fake.callCount("confirm:set_customer_budget") != 1 || h.fake.callCount("set_customer_budget") != 1 {
								t.Fatal("stale plan attempted to write the budget")
							}
						},
						// A fresh plan applies the explicit field and keeps the other admin's change.
						Config: update,
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue(addr, tfjsonpath.New("amount_usd"), knownvalue.Float64Exact(200)),
							statecheck.ExpectKnownValue(addr, tfjsonpath.New("hard_stop"), knownvalue.Bool(true)),
							statecheck.ExpectKnownValue(addr, tfjsonpath.New("alert_thresholds"), knownvalue.ListExact([]knownvalue.Check{knownvalue.Int64Exact(90)})),
						},
					},
				},
			})
		})
	}
}

func TestCustomerBudgetOmittedSettingsChangeDuringWrite(t *testing.T) {
	const addr = "aireserve_customer_budget.acme"
	h := newHarness(t)
	initial := h.config(`
resource "aireserve_customer_budget" "acme" {
  end_customer_id = "acme-corp"
  amount_usd = 100
  period = "monthly"
}`)
	update := strings.Replace(initial, "amount_usd = 100", "amount_usd = 200", 1)
	h.fake.onCall = func(op string, in map[string]any) {
		if op != "set_customer_budget" || in["amountUsd"] != float64(200) {
			return
		}
		for _, field := range []string{"hardStop", "alertThresholds"} {
			if _, sent := in[field]; sent {
				t.Errorf("amount-only update sent %s", field)
			}
		}
		// Another admin commits between the saved-plan check and the upsert.
		budget := h.fake.org.customers["acme-corp"]
		budget.HardStop = true
		budget.Thresholds = []float64{90}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: initial},
			{
				Config: update,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("hard_stop")),
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("alert_thresholds")),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("amount_usd"), knownvalue.Float64Exact(200)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("hard_stop"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("alert_thresholds"), knownvalue.ListExact([]knownvalue.Check{knownvalue.Int64Exact(90)})),
				},
			},
			{Config: update, PlanOnly: true},
		},
	})
	if n := h.fake.callCount("set_customer_budget"); n != 2 {
		t.Errorf("got %d budget writes, want only create and update", n)
	}
}

func TestCustomerBudgetDriftRecreates(t *testing.T) {
	h := newHarness(t)
	config := h.config(`
resource "aireserve_customer_budget" "p" {
  end_customer_id = "project-x"
  amount_usd      = 100
  period          = "total"
  starts_at       = "2026-12-01"
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_customer_budget.p", tfjsonpath.New("period_start"), knownvalue.StringExact("2026-12-01")),
				},
			},
			{
				Config: strings.Replace(config, "100", "200", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					changeBudgetAfterPlan(func() {
						h.fake.mu.Lock()
						delete(h.fake.org.customers, "project-x")
						h.fake.mu.Unlock()
					}),
				}},
				ExpectError: regexpMust(`(?i)customer budget changed[\s\S]*new\s+plan`),
			},
			{Config: config},
		},
	})
	if n := h.fake.callCount("set_customer_budget"); n != 2 {
		t.Errorf("set_customer_budget called %d times, want 2 (create, recreate after drift)", n)
	}
}

func TestCustomerBudgetStartOnMonthlyIsTheServersRefusal(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_customer_budget" "p" {
  end_customer_id = "project-x"
  amount_usd      = 100
  period          = "monthly"
  starts_at       = "2026-12-01"
}`),
			ExpectError: regexpMust(`set_customer_budget failed[\s\S]*only fits a project budget`),
		}},
	})
}
