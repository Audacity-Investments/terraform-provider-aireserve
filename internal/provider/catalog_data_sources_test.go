package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestCatalogDataSources(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.blockedModels = []string{"gpt-5-pro"}
	h.fake.settings.selectionLocked = true
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
data "aireserve_models" "all" {}

data "aireserve_models" "openai_usable" {
  maker           = "OpenAI"
  include_blocked = false
}

data "aireserve_models" "fireworks" {
  serving_provider = "fireworks"
}

data "aireserve_models" "flash" {
  query = "FLASH"
}

data "aireserve_model" "opus" {
  id = "claude-opus-4"
}

data "aireserve_model" "flash" {
  id = "deepseek-v4-flash"
}

data "aireserve_providers" "all" {}

# The catalog feeds a policy without copying ids by hand.
resource "aireserve_model_governance" "org" {
  allowed_models    = [for m in data.aireserve_models.openai_usable.models : m.id]
  allowed_providers = [for p in data.aireserve_providers.all.providers : p.slug if !p.same_weights_pool]
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.aireserve_models.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(5)),
					statecheck.ExpectKnownValue("data.aireserve_models.all", tfjsonpath.New("selection_locked"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("data.aireserve_models.all", tfjsonpath.New("models").AtSliceIndex(2).AtMapKey("blocked"), knownvalue.Bool(true)),
					// The maker filter plus include_blocked = false leaves one OpenAI model.
					statecheck.ExpectKnownValue("data.aireserve_models.openai_usable", tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue("data.aireserve_models.openai_usable", tfjsonpath.New("models").AtSliceIndex(0).AtMapKey("id"), knownvalue.StringExact("gpt-5")),
					statecheck.ExpectKnownValue("data.aireserve_models.fireworks", tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue("data.aireserve_models.flash", tfjsonpath.New("models").AtSliceIndex(0).AtMapKey("name"), knownvalue.StringExact("DeepSeek V4 Flash")),
					// One model: pricing present, no same-weights siblings.
					statecheck.ExpectKnownValue("data.aireserve_model.opus", tfjsonpath.New("maker"), knownvalue.StringExact("Anthropic")),
					statecheck.ExpectKnownValue("data.aireserve_model.opus", tfjsonpath.New("pricing").AtMapKey("output_per_1m_tokens"), knownvalue.Float64Exact(75)),
					statecheck.ExpectKnownValue("data.aireserve_model.opus", tfjsonpath.New("serving_options"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_model.opus", tfjsonpath.New("catalog_id"), knownvalue.StringExact("anthropic/claude-opus-4")),
					// A same-weights family: three legs, the :auto id, the hosting provider's display name.
					statecheck.ExpectKnownValue("data.aireserve_model.flash", tfjsonpath.New("compute_provider"), knownvalue.StringExact("Fireworks AI")),
					statecheck.ExpectKnownValue("data.aireserve_model.flash", tfjsonpath.New("serving_options").AtMapKey("auto_model_id"), knownvalue.StringExact("deepseek-v4-flash:auto")),
					statecheck.ExpectKnownValue("data.aireserve_model.flash", tfjsonpath.New("serving_options").AtMapKey("providers").AtSliceIndex(1).AtMapKey("provider"), knownvalue.StringExact("together")),
					// Providers, and the governance that read them.
					statecheck.ExpectKnownValue("data.aireserve_providers.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(8)),
					statecheck.ExpectKnownValue("data.aireserve_providers.all", tfjsonpath.New("providers").AtSliceIndex(0).AtMapKey("slug"), knownvalue.StringExact("bedrock")),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("allowed_models"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("gpt-5")})),
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("allowed_providers"), knownvalue.ListSizeExact(5)),
				},
			},
		},
	})
}

// A filter the registry does not know is refused by the server, and a model
// id the catalog does not list fails the read with the fix.
func TestCatalogDataSourcesRefusals(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config:      h.config(`data "aireserve_models" "m" { maker = "anthropic" }`),
				ExpectError: regexpMust(`list_models failed[\s\S]*registry label`),
			},
			{
				Config:      h.config(`data "aireserve_models" "m" { serving_provider = "nope" }`),
				ExpectError: regexpMust(`list_models failed[\s\S]*Unknown serving provider`),
			},
			{
				Config:      h.config(`data "aireserve_model" "m" { id = "gpt-4o" }`),
				ExpectError: regexpMust(`Unknown model[\s\S]*lists no model with the id`),
			},
		},
	})
}
