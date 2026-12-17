package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// The group is the identity provider's: the tests push it the way Okta would
// and manage only the mapping on top of it (AIR-1878).

func TestScimGroupMappingExampleMapsOneActiveGroupToTwoTeams(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	retired := h.fake.pushScimGroup("Engineering", nil, 0)
	h.fake.scim.groups[retired].Active = false
	active := h.fake.pushScimGroup("Engineering", nil, 3)
	example, err := os.ReadFile("../../examples/resources/aireserve_scim_group_mapping/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	config := h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
resource "aireserve_team" "research" { name = "Research" }
` + string(example))
	const first = "aireserve_scim_group_mapping.engineering"
	const second = "aireserve_scim_group_mapping.engineering_research"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(first, tfjsonpath.New("scim_group_id"), knownvalue.StringExact(active)),
				statecheck.ExpectKnownValue(first, tfjsonpath.New("team_name"), knownvalue.StringExact("Platform")),
				statecheck.ExpectKnownValue(second, tfjsonpath.New("scim_group_id"), knownvalue.StringExact(active)),
				statecheck.ExpectKnownValue(second, tfjsonpath.New("team_name"), knownvalue.StringExact("Research")),
			}},
			{Config: config, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			}},
		},
	})
	if h.fake.callCount("set_scim_group_mapping") != 2 || h.fake.callCount("remove_scim_group_mapping") != 2 {
		t.Fatal("expected one create and one removal for each group/team pair")
	}
}

func TestScimGroupMappingLifecycle(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	group := h.fake.pushScimGroup("Engineering", nil, 31)
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "remove_scim_group_mapping" && in["keepMembers"] != false {
			t.Errorf("remove_scim_group_mapping keepMembers = %v, want false", in["keepMembers"])
		}
	}
	mapping := func(precedence, extra string) string {
		return h.config(`
resource "aireserve_team" "platform" { name = "Platform" }

data "aireserve_scim_groups" "engineering" {
  display_name = "Engineering"
}

resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = data.aireserve_scim_groups.engineering.groups[0].id
  team_id       = aireserve_team.platform.id` + precedence + extra + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: mapping("", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("scim_group_id"), knownvalue.StringExact(group)),
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("precedence"), knownvalue.Int64Exact(100)),
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("keep_members"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("group_display_name"), knownvalue.StringExact("Engineering")),
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("group_active"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("team_name"), knownvalue.StringExact("Platform")),
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("placed_count"), knownvalue.Int64Exact(31)),
				},
			},
			// An empty re-plan: nothing in the read disagrees with the configuration.
			{
				Config: mapping("", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Precedence changes in place: the same group and team, re-set.
			{
				Config: mapping("\n  precedence    = 10", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_scim_group_mapping.engineering", plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("precedence"), knownvalue.Int64Exact(10)),
				},
			},
			// keep_members is the configuration's alone: changing it is an in-place update with no server call.
			{
				Config: mapping("\n  precedence    = 10", "\n  keep_members  = false"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_scim_group_mapping.engineering", plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("keep_members"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName:            "aireserve_scim_group_mapping.engineering",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"keep_members"},
			},
		},
	})
	if n := h.fake.callCount("set_scim_group_mapping"); n != 2 {
		t.Errorf("set_scim_group_mapping called %d times, want 2 (create, precedence)", n)
	}
	if n := h.fake.callCount("remove_scim_group_mapping"); n != 1 {
		t.Errorf("remove_scim_group_mapping called %d times, want 1 (destroy)", n)
	}
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	if len(h.fake.scim.groupMappings) != 0 {
		t.Errorf("mapping still present after destroy")
	}
}

func TestScimGroupMappingDestroyKeepsMembersByDefault(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	h.fake.pushScimGroup("Research", nil, 11)
	var keepSeen []bool
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "remove_scim_group_mapping" {
			keep, _ := in["keepMembers"].(bool)
			keepSeen = append(keepSeen, keep)
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "research" { name = "Research" }
data "aireserve_scim_groups" "research" { display_name = "Research" }
resource "aireserve_scim_group_mapping" "research" {
  scim_group_id = data.aireserve_scim_groups.research.groups[0].id
  team_id       = aireserve_team.research.id
}`),
		}},
	})
	if len(keepSeen) != 1 || !keepSeen[0] {
		t.Errorf("remove_scim_group_mapping keepMembers = %v, want [true]", keepSeen)
	}
}

func TestScimGroupMappingChangingTeamReplaces(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	h.fake.pushScimGroup("Engineering", nil, 31)
	config := func(team string) string {
		return h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
resource "aireserve_team" "data" { name = "Data" }
data "aireserve_scim_groups" "engineering" { display_name = "Engineering" }
resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = data.aireserve_scim_groups.engineering.groups[0].id
  team_id       = aireserve_team.` + team + `.id
  keep_members  = false
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config("platform")},
			{
				Config: config("data"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_scim_group_mapping.engineering", plancheck.ResourceActionReplace)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_group_mapping.engineering", tfjsonpath.New("team_name"), knownvalue.StringExact("Data")),
				},
			},
		},
	})
	if n := h.fake.callCount("remove_scim_group_mapping"); n != 2 {
		t.Errorf("remove_scim_group_mapping called %d times, want 2 (replace, destroy)", n)
	}
}

func TestScimGroupMappingRemovedElsewhereIsRecreated(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	h.fake.pushScimGroup("Engineering", nil, 3)
	config := h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
data "aireserve_scim_groups" "engineering" { display_name = "Engineering" }
resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = data.aireserve_scim_groups.engineering.groups[0].id
  team_id       = aireserve_team.platform.id
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					// An admin removed the mapping on the portal: get_scim_group_mapping answers not_found.
					h.fake.mu.Lock()
					for id := range h.fake.scim.groupMappings {
						delete(h.fake.scim.groupMappings, id)
					}
					h.fake.mu.Unlock()
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_scim_group_mapping.engineering", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestScimGroupMappingRefusalsAreTheApplyError(t *testing.T) {
	h := newHarness(t)
	// Provisioning is not enabled: the server refuses every mapping write.
	h.fake.pushScimGroup("Engineering", nil, 3)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// Precedence is validated before any call (and before anything exists to destroy).
			{
				Config: h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
data "aireserve_scim_groups" "engineering" { display_name = "Engineering" }
resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = data.aireserve_scim_groups.engineering.groups[0].id
  team_id       = aireserve_team.platform.id
  precedence    = 0
}`),
				ExpectError: regexpMust(`precedence[\s\S]*between 1 and 10000`),
			},
			{
				Config: h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
data "aireserve_scim_groups" "engineering" { display_name = "Engineering" }
resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = data.aireserve_scim_groups.engineering.groups[0].id
  team_id       = aireserve_team.platform.id
}`),
				ExpectError: regexpMust(`set_scim_group_mapping failed[\s\S]*not enabled`),
			},
		},
	})
	if n := h.fake.callCount("set_scim_group_mapping"); n != 1 {
		t.Errorf("set_scim_group_mapping called %d times, want 1 (the refused one; precedence 0 never reaches the server)", n)
	}
}
