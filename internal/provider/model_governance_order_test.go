package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestModelGovernanceListOrder(t *testing.T) {
	h := newHarness(t)
	initial := h.config(`
resource "aireserve_model_governance" "org" {
  allowed_models    = ["claude-opus-4", "gpt-5"]
  blocked_models    = ["deepseek-v4-flash", "gpt-5-pro"]
  allowed_makers    = ["Anthropic", "OpenAI"]
  blocked_makers    = ["DeepSeek", "Meta"]
  allowed_providers = ["anthropic", "openai"]
  blocked_providers = ["fireworks", "together"]
}`)
	reordered := h.config(`
resource "aireserve_model_governance" "org" {
  allowed_models    = ["gpt-5", "claude-opus-4"]
  blocked_models    = ["gpt-5-pro", "deepseek-v4-flash"]
  allowed_makers    = ["OpenAI", "Anthropic"]
  blocked_makers    = ["Meta", "DeepSeek"]
  allowed_providers = ["openai", "anthropic"]
  blocked_providers = ["together", "fireworks"]
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: initial},
			{Config: reordered},
			{Config: reordered, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.settings.blockedProviders = []string{"fireworks", "vertex"}
					h.fake.mu.Unlock()
				},
				Config: reordered,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_model_governance.org", plancheck.ResourceActionUpdate),
				}},
			},
		},
	})
	// Only the initial writes and the repair of changed membership.
	for op, want := range map[string]int{"set_model_governance": 1, "set_allowed_providers": 1, "set_blocked_providers": 2} {
		if got := h.fake.callCount(op); got != want {
			t.Errorf("%s called %d times, want %d", op, got, want)
		}
	}
}
