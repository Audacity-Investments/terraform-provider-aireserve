package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestOrganizationTextOnlyReconcilesServerTrimming(t *testing.T) {
	padded := types.StringValue("\ufeffAcme\n")
	if !textOrPrior(padded, strp("Acme")).Equal(padded) {
		t.Error("JavaScript trim removes a leading BOM")
	}
	if !textOrPrior(types.StringValue("\u0085"), nil).IsNull() {
		t.Error("JavaScript trim does not clear a next-line character")
	}
	if got := textOrPrior(types.StringValue("Acme  AI"), strp("Acme AI")); got.ValueString() != "Acme AI" {
		t.Error("a change inside the text must remain visible")
	}
}

func TestOrganizationTextRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.instructions = "Previous instructions"
	cfg := h.config(`
resource "aireserve_organization_settings" "org" {
  context      = "  Acme  "
  instructions = "   "
}
resource "aireserve_organization_branding" "org" { window_title = "  Acme AI  " }
data "aireserve_organization_settings" "org" { depends_on = [aireserve_organization_settings.org] }
data "aireserve_organization_branding" "org" { depends_on = [aireserve_organization_branding.org] }`)
	const settings = "aireserve_organization_settings.org"
	const branding = "aireserve_organization_branding.org"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(settings, tfjsonpath.New("context"), knownvalue.StringExact("  Acme  ")),
					statecheck.ExpectKnownValue(settings, tfjsonpath.New("instructions"), knownvalue.StringExact("   ")),
					statecheck.ExpectKnownValue(branding, tfjsonpath.New("window_title"), knownvalue.StringExact("  Acme AI  ")),
					statecheck.ExpectKnownValue("data."+settings, tfjsonpath.New("context"), knownvalue.StringExact("Acme")),
					statecheck.ExpectKnownValue("data."+settings, tfjsonpath.New("instructions"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data."+branding, tfjsonpath.New("window_title"), knownvalue.StringExact("Acme AI")),
				},
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.settings.context = "Different context"
					h.fake.settings.instructions = "New instructions"
					h.fake.org.windowTitle = strp("Different title")
					h.fake.mu.Unlock()
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(settings, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(branding, plancheck.ResourceActionUpdate),
				}},
			},
		},
	})
}
