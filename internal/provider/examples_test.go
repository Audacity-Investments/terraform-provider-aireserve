package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func exampleHCL(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile("../../examples/" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

const platformExampleTeam = `resource "aireserve_team" "platform" { name = "Platform" }
`

func TestAPIKeysExampleSkipsUnlimitedKeys(t *testing.T) {
	h := newHarness(t)
	tags := []map[string]any{{"key": "team", "value": "billing"}}
	limit := 100.0
	h.fake.keys["a"] = &fakeKey{ID: "a", Name: "Unlimited", Tags: tags}
	h.fake.keys["b"] = &fakeKey{ID: "b", Name: "Near", Tags: tags, LimitUsd: &limit, WindowUsage: 95}
	h.fake.keys["c"] = &fakeKey{ID: "c", Name: "At 10%", Tags: tags, LimitUsd: &limit, WindowUsage: 90}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(platformExampleTeam + exampleHCL(t, "data-sources/aireserve_api_keys/data-source.tf")),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownOutputValue("billing_keys_near_their_limit", knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("Near")})),
			},
		}},
	})
}

func TestCatalogExamplesAreReadOnly(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.selectionLocked = true
	config := h.config(exampleHCL(t, "data-sources/aireserve_providers/data-source.tf") +
		exampleHCL(t, "data-sources/aireserve_model/data-source.tf"))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownOutputValue("non_pool_provider_slugs", knownvalue.ListSizeExact(5)),
				statecheck.ExpectKnownOutputValue("opus_output_price_per_1m", knownvalue.Float64Exact(75)),
			}},
			// The catalog has no price for auto.
			{Config: strings.Replace(config, `"claude-opus-4"`, `"auto"`, 1), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_model.opus", tfjsonpath.New("pricing"), knownvalue.Null()),
			}},
		},
	})
	for _, op := range []string{"set_model_governance", "set_allowed_providers", "set_blocked_providers"} {
		if h.fake.callCount(op) != 0 {
			t.Errorf("catalog lookup unexpectedly called %s", op)
		}
	}
}

func TestModelsExampleRejectsEmptySelection(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.blockedMakers = []string{"Anthropic"}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      h.config(platformExampleTeam + exampleHCL(t, "data-sources/aireserve_models/data-source.tf")),
			PlanOnly:    true,
			ExpectError: regexpMust(`No unblocked Anthropic models`),
		}},
	})
}

func TestScimOrgRoleMappingExampleRequiresOneActiveGroupPerName(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	oldAdmins := h.fake.pushScimGroup("AI Reserve Admins", nil, 0)
	oldAnalysts := h.fake.pushScimGroup("Analysts", nil, 0)
	admins := h.fake.pushScimGroup("AI Reserve Admins", nil, 3)
	analysts := h.fake.pushScimGroup("Analysts", nil, 12)
	setActive := func(id string, active bool) {
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		h.fake.scim.groups[id].Active = active
	}
	setActive(oldAnalysts, false)
	config := h.config(exampleHCL(t, "resources/aireserve_scim_org_role_mapping/resource.tf"))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config, PlanOnly: true, ExpectError: regexpMust(`Sync exactly one active AI Reserve Admins group`)},
			{
				PreConfig: func() {
					setActive(oldAdmins, false)
					setActive(analysts, false)
				},
				Config: config, PlanOnly: true, ExpectError: regexpMust(`Sync exactly one active Analysts group`),
			},
			{
				PreConfig: func() { setActive(analysts, true) },
				Config:    config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.admins", tfjsonpath.New("scim_group_id"), knownvalue.StringExact(admins)),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("scim_group_id"), knownvalue.StringExact(analysts)),
				},
			},
		},
	})
}

func TestCustomerBudgetExampleDisablesExistingHardStop(t *testing.T) {
	h := newHarness(t)
	h.fake.org.customers["acme-corp"] = &fakeCustomerBudget{AmountUsd: 5000, Period: "monthly", HardStop: true}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(exampleHCL(t, "resources/aireserve_customer_budget/resource.tf")),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_customer_budget.acme", tfjsonpath.New("hard_stop"), knownvalue.Bool(false)),
				statecheck.ExpectKnownValue("aireserve_customer_budget.pilot", tfjsonpath.New("hard_stop"), knownvalue.Bool(true)),
			},
		}},
	})
}
