package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAPIKeyBYOKMode(t *testing.T) {
	h := newHarness(t)
	cfg := func(mode string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Data" }
resource "aireserve_api_key" "team" {
  name      = "Data key"
  team_id   = aireserve_team.t.id
  byok_mode = "required"
}
resource "aireserve_api_key" "org" {
  name      = "Reports"
  byok_mode = "` + mode + `"
}
data "aireserve_api_key" "team" { id = aireserve_api_key.team.id }`)
	}
	mode := func(addr, want string) statecheck.StateCheck {
		return statecheck.ExpectKnownValue(addr, tfjsonpath.New("byok_mode"), knownvalue.StringExact(want))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("invalid"), PlanOnly: true, ExpectError: regexpMust(`byok_mode value must be one of`)},
			{Config: cfg("disabled"), ConfigStateChecks: []statecheck.StateCheck{
				mode("aireserve_api_key.team", "required"),
				mode("data.aireserve_api_key.team", "required"),
				mode("aireserve_api_key.org", "disabled"),
			}},
			{Config: cfg("disabled"), PlanOnly: true},
			{Config: cfg("preferred"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("aireserve_api_key.org", plancheck.ResourceActionUpdate),
			}}, ConfigStateChecks: []statecheck.StateCheck{
				mode("aireserve_api_key.org", "preferred"),
				statecheck.ExpectKnownValue("aireserve_api_key.org", tfjsonpath.New("key"), knownvalue.NotNull()),
			}},
			{Config: cfg("inherit"), ConfigStateChecks: []statecheck.StateCheck{mode("aireserve_api_key.org", "inherit")}},
			{ResourceName: "aireserve_api_key.team", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key"}},
		},
	})
	for op, want := range map[string]int{"create_client_api_key": 1, "create_team_api_key": 1, "set_api_key_byok_mode": 2} {
		if n := h.fake.callCount(op); n != want {
			t.Errorf("%s called %d times, want %d (mode supplied at mint; only explicit changes need the setter)", op, n, want)
		}
	}
}

func TestAPIKeyBYOKAdoption(t *testing.T) {
	h := newHarness(t)
	h.fake.keys["existing"] = &fakeKey{ID: "existing", Name: "Existing", ComputeAccess: "none", BYOKMode: "required"}
	h.fake.keys["legacy"] = &fakeKey{ID: "legacy", Name: "Legacy", ComputeAccess: "none"} // no byokMode on the wire
	adopt := h.config(`
import {
  to = aireserve_api_key.k
  id = "existing"
}
data "aireserve_api_key" "legacy" { id = "legacy" }
resource "aireserve_api_key" "k" { name = "Existing" }`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: adopt, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_api_key.k", tfjsonpath.New("key"), knownvalue.Null()),
				statecheck.ExpectKnownValue("aireserve_api_key.k", tfjsonpath.New("byok_mode"), knownvalue.StringExact("required")),
				statecheck.ExpectKnownValue("data.aireserve_api_key.legacy", tfjsonpath.New("byok_mode"), knownvalue.StringExact("inherit")),
			}},
			{Config: adopt, PlanOnly: true},
			{Config: h.config(`resource "aireserve_api_key" "k" {
  name   = "Existing"
  paused = true
}`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_api_key.k", tfjsonpath.New("byok_mode"), knownvalue.StringExact("required")),
			}},
		},
	})
	for _, op := range []string{"create_client_api_key", "set_api_key_byok_mode"} {
		if n := h.fake.callCount(op); n != 0 {
			t.Errorf("%s called %d times on adoption or pause, want none", op, n)
		}
	}
}
