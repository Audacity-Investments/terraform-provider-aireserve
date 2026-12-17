package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestOrganizationBrandingLifecycle(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_organization_branding" "b" {
  whitelabeling_enabled = true
  window_title          = "Acme AI"
}
data "aireserve_organization_branding" "b" { depends_on = [aireserve_organization_branding.b] }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_branding.b", tfjsonpath.New("id"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_organization_branding.b", tfjsonpath.New("has_logo"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("data.aireserve_organization_branding.b", tfjsonpath.New("window_title"), knownvalue.StringExact("Acme AI")),
				},
			},
			// Only the title changes: one op.
			{
				Config: h.config(`
resource "aireserve_organization_branding" "b" {
  whitelabeling_enabled = true
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_branding.b", tfjsonpath.New("window_title"), knownvalue.Null()),
				},
			},
			{ResourceName: "aireserve_organization_branding.b", ImportState: true, ImportStateId: "organization", ImportStateVerify: true},
			// Drift: whitelabeling turned off by hand is planned back on.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.whitelabeling = false
					h.fake.mu.Unlock()
				},
				Config: h.config(`
resource "aireserve_organization_branding" "b" {
  whitelabeling_enabled = true
}`),
			},
			// Omitting the switch disables whitelabeling, even when it is on.
			{
				Config: h.config(`resource "aireserve_organization_branding" "b" {}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_branding.b", tfjsonpath.New("whitelabeling_enabled"), knownvalue.Bool(false)),
				},
			},
		},
	})
	if n := h.fake.callCount("set_whitelabeling"); n != 4 {
		t.Errorf("set_whitelabeling called %d times, want 4 (create, drift, default, destroy)", n)
	}
	if n := h.fake.callCount("set_window_title"); n != 3 {
		t.Errorf("set_window_title called %d times, want 3 (create, clear, destroy)", n)
	}
}

func TestOrganizationBrandingImportIdIsFixed(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_organization_branding" "b" {}`)},
			{
				ResourceName: "aireserve_organization_branding.b", ImportState: true, ImportStateId: "something-else",
				ExpectError: regexpMust(`Unexpected import id`),
			},
		},
	})
}
