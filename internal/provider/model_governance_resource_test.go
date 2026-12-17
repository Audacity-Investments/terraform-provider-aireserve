package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestModelGovernanceLifecycle(t *testing.T) {
	h := newHarness(t)
	// Set by hand before Terraform: a block list the configuration does not
	// repeat, so adoption clears it (the resource declares the whole governance).
	h.fake.settings.blockedModels = []string{"gpt-5-pro"}

	cfg := func(locked bool, makers, blockedProviders string) string {
		return h.config(`
resource "aireserve_model_governance" "org" {
  selection_locked  = ` + boolString(locked) + `
  allowed_makers    = ` + makers + `
  allowed_providers = ["anthropic", "openai"]
  blocked_providers = ` + blockedProviders + `
}
data "aireserve_model_governance" "org" { depends_on = [aireserve_model_governance.org] }`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(true, `["Anthropic", "OpenAI"]`, `["deepinfra"]`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("id"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("selection_locked"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("blocked_models"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("allowed_models"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("allowed_makers"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("Anthropic"), knownvalue.StringExact("OpenAI")})),
					statecheck.ExpectKnownValue("data.aireserve_model_governance.org", tfjsonpath.New("blocked_providers"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("deepinfra")})),
				},
			},
			{
				Config:           cfg(true, `["Anthropic", "OpenAI"]`, `["deepinfra"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			// One governance change and one provider change: two ops.
			{
				Config: cfg(false, `["Anthropic"]`, `[]`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("selection_locked"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("blocked_providers"), knownvalue.ListExact([]knownvalue.Check{})),
				},
			},
			{ResourceName: "aireserve_model_governance.org", ImportState: true, ImportStateId: "organization", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"blocked_providers"}},
			// Drift: a maker added by hand is planned away.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.settings.allowedMakers = []string{"Anthropic", "Google"}
					h.fake.mu.Unlock()
				},
				Config: cfg(false, `["Anthropic"]`, `[]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_model_governance.org", plancheck.ResourceActionUpdate)},
				},
			},
		},
	})
	if n := h.fake.callCount("set_model_governance"); n != 3 {
		t.Errorf("set_model_governance called %d times, want 3 (adopt, unlock+makers, drift)", n)
	}
	if n := h.fake.callCount("set_allowed_providers"); n != 1 {
		t.Errorf("set_allowed_providers called %d times, want 1 (adopt)", n)
	}
	if n := h.fake.callCount("set_blocked_providers"); n != 2 {
		t.Errorf("set_blocked_providers called %d times, want 2 (adopt, clear)", n)
	}
	if got := h.fake.settings.blockedModels; len(got) != 0 {
		t.Errorf("blocked models = %v, want cleared on adoption", got)
	}
}

// The server's refusals reach the plan: a maker spelled wrong and an unknown
// provider slug are refused before anything else is written.
func TestModelGovernanceSurfacesRefusals(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_model_governance" "org" {
  allowed_makers = ["anthropic"]
}`),
				ExpectError: regexpMust(`set_model_governance failed[\s\S]*Unknown model maker`),
			},
			{
				Config: h.config(`
resource "aireserve_model_governance" "org" {
  blocked_providers = ["nope"]
}`),
				ExpectError: regexpMust(`set_blocked_providers failed[\s\S]*Unknown serving provider`),
			},
		},
	})
}
