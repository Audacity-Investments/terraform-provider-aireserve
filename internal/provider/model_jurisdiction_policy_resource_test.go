package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
)

func jurisdictionConfig(countries, regions string) string {
	return `
resource "aireserve_model_jurisdiction_policy" "org" {
  allowed_origin_countries   = ` + countries + `
  allowed_processing_regions = ` + regions + `
}
data "aireserve_model_jurisdiction_policy" "org" {
  depends_on = [aireserve_model_jurisdiction_policy.org]
}`
}

func TestModelJurisdictionLifecycle(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_model_jurisdiction_policy.org"
	initial := h.config(jurisdictionConfig(`["US", "FR"]`, `["US"]`))
	regionOnly := h.config(jurisdictionConfig("[]", `["US"]`))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: initial, ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "allowed_origin_countries", "US", "FR"),
				expectSet("data."+addr, "allowed_processing_regions", "US"),
			}},
			{ResourceName: addr, ImportState: true, ImportStateId: organizationID, ImportStateVerify: true},
			{ResourceName: addr, ImportState: true, ImportStateId: "wrong", ExpectError: regexpMust("Unexpected import id")},
			{Config: h.config(jurisdictionConfig(`["FR", "US"]`, `["US"]`)), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			}},
			{Config: regionOnly, ConfigStateChecks: []statecheck.StateCheck{
				expectSet("data."+addr, "allowed_origin_countries"),
				expectSet(addr, "allowed_processing_regions", "US"),
			}},
			{PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				h.fake.settings.processingRegions = []string{}
			}, Config: regionOnly, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
			}},
		},
	})
	if h.fake.callCount("set_model_jurisdiction_policy") != 3 || !sameStrings(h.fake.settings.processingRegions, []string{"US"}) {
		t.Fatal("expected create, an explicit clear, drift correction and no change on destroy")
	}
}

func TestModelJurisdictionRejectsConcurrentChange(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.originCountries = []string{"US"}
	// Change the policy after the refresh, just before the server compares it.
	h.fake.onCall = func(op string, _ map[string]any) {
		if op == "set_model_jurisdiction_policy" {
			h.fake.settings.originCountries = []string{"GB"}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(jurisdictionConfig("[]", "[]")), ExpectError: regexpMust("jurisdiction policy already exists")},
			{Config: h.config(jurisdictionConfig(`["US"]`, "[]"))}, // matching adoption is read-only
			{Config: h.config(jurisdictionConfig("[]", "[]")), ExpectError: regexpMust("Policy changed since the last read")},
		},
	})
	if h.fake.callCount("set_model_jurisdiction_policy") != 1 || !sameStrings(h.fake.settings.originCountries, []string{"GB"}) {
		t.Fatal("concurrent policy change was retried or overwritten")
	}
}

func TestModelJurisdictionRequiresExplicitUppercaseSets(t *testing.T) {
	h := newHarness(t)
	invalid := regexpMust(`Use\s+uppercase\s+jurisdiction\s+codes`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(jurisdictionConfig(`["us"]`, "[]")), ExpectError: invalid},
			{Config: h.config(jurisdictionConfig("[]", `["us"]`)), ExpectError: invalid},
			{Config: h.config(`resource "aireserve_model_jurisdiction_policy" "org" { allowed_origin_countries = [] }`), ExpectError: regexpMust("Missing required argument")},
		},
	})
}
