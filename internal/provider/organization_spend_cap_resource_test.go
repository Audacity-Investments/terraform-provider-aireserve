package provider

import (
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

func TestOrganizationSpendCapLifecycle(t *testing.T) {
	h := newHarness(t)
	cap := func(amount string) string {
		return h.config(`resource "aireserve_organization_spend_cap" "org" { cap_usd = ` + amount + ` }`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cap("10000"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_spend_cap.org", tfjsonpath.New("id"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_organization_spend_cap.org", tfjsonpath.New("cap_usd"), knownvalue.Float64Exact(10000)),
					statecheck.ExpectKnownValue("aireserve_organization_spend_cap.org", tfjsonpath.New("budget_period"), knownvalue.StringExact("monthly")),
					statecheck.ExpectKnownValue("aireserve_organization_spend_cap.org", tfjsonpath.New("spend_usd"), knownvalue.Float64Exact(42.5)),
				},
			},
			{Config: cap("12000")},
			{ResourceName: "aireserve_organization_spend_cap.org", ImportState: true, ImportStateId: "organization", ImportStateVerify: true},
			// Drift: the cap cleared by hand is planned for re-application.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.clientCap = nil
					h.fake.mu.Unlock()
				},
				Config: cap("12000"),
			},
		},
	})
	if n := h.fake.callCount("set_client_spend_cap"); n != 4 {
		t.Errorf("set_client_spend_cap called %d times, want 4 (create, update, recreate, destroy=null)", n)
	}
}

func TestOrganizationSpendCapAndUnassignedPoolKeepStateOnReadFailure(t *testing.T) {
	for _, tc := range []struct{ kind, read string }{
		{"aireserve_organization_spend_cap", "get_client_spend_summary"},
		{"aireserve_unassigned_pool_cap", "get_team_allocations"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/v1/admin/"+tc.read {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				h.fake.handle(w, req)
			}))
			defer server.Close()
			t.Setenv(admin.BaseURLEnv, server.URL)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				// Destroy must be possible from the failed apply's state alone.
				AdditionalCLIOptions: &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
				Steps: []resource.TestStep{
					{
						Config:      h.config(`resource "` + tc.kind + `" "cap" { cap_usd = 100 }`),
						ExpectError: regexpMust(tc.read + ` failed`),
					},
					{
						Config: h.config(`# removed`),
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(tc.kind+".cap", plancheck.ResourceActionDestroy),
						}},
					},
				},
			})
			h.fake.mu.Lock()
			defer h.fake.mu.Unlock()
			if h.fake.org.clientCap != nil || h.fake.org.unassignedCap != nil {
				t.Fatal("acknowledged cap was not removed after failed readback")
			}
		})
	}
}

func TestOrganizationSpendCapClearRefusedWhileOverPromised(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_organization_spend_cap" "org" { cap_usd = 10 }`)},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.overPromised = true
					h.fake.mu.Unlock()
				},
				Config:      h.config(`# removed`),
				ExpectError: regexpMust(`set_client_spend_cap failed[\s\S]*promise more than the wallet holds`),
			},
			// Let the destroy at the end of the test succeed.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.overPromised = false
					h.fake.mu.Unlock()
				},
				Config: h.config(`# removed`),
			},
		},
	})
}
