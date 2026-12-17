package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestScimDirectoryDataSourceBeforeAndAfterEnable(t *testing.T) {
	h := newHarness(t)
	config := h.config(`data "aireserve_scim_directory" "this" {}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("enabled"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("idp_kind"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("base_url"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("managed_users"), knownvalue.Int64Exact(0)),
				},
			},
			{
				PreConfig: func() {
					h.fake.enableScim(true)
					h.fake.pushScimGroup("Engineering", nil, 31)
					h.fake.addUser("priya@acme.test", nil)
					h.fake.mu.Lock()
					for _, u := range h.fake.org.users {
						okta := "okta"
						u.ManagedBy = &okta
					}
					h.fake.mu.Unlock()
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("idp_kind"), knownvalue.StringExact("okta")),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("role_mapping_enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("base_url"), knownvalue.StringExact("https://api.aireserve.com/scim/v2")),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("token_prefix"), knownvalue.StringExact("aireserve_scim_k3")),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("managed_users"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue("data.aireserve_scim_directory.this", tfjsonpath.New("groups"), knownvalue.Int64Exact(1)),
				},
			},
		},
	})
}

func TestScimGroupsDataSourceFilters(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	objectID := "11111111-2222-3333-4444-555555555555"
	engineering := h.fake.pushScimGroup("Engineering", nil, 31)
	finance := h.fake.pushScimGroup("Finance", &objectID, 4)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
data "aireserve_scim_groups" "all" {}
data "aireserve_scim_groups" "by_name" { display_name = "engineering" }
data "aireserve_scim_groups" "by_external_id" { external_id = "` + objectID + `" }
data "aireserve_scim_groups" "none" { display_name = "Nobody" }`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(2)),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.by_name", tfjsonpath.New("groups"), knownvalue.ListSizeExact(1)),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.by_name", tfjsonpath.New("groups").AtSliceIndex(0).AtMapKey("id"), knownvalue.StringExact(engineering)),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.by_name", tfjsonpath.New("groups").AtSliceIndex(0).AtMapKey("external_id"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.by_name", tfjsonpath.New("groups").AtSliceIndex(0).AtMapKey("member_count"), knownvalue.Int64Exact(31)),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.by_external_id", tfjsonpath.New("groups").AtSliceIndex(0).AtMapKey("id"), knownvalue.StringExact(finance)),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.by_external_id", tfjsonpath.New("groups").AtSliceIndex(0).AtMapKey("external_id"), knownvalue.StringExact(objectID)),
				statecheck.ExpectKnownValue("data.aireserve_scim_groups.none", tfjsonpath.New("groups"), knownvalue.ListSizeExact(0)),
			},
		}},
	})
}

func TestScimGroupMappingsExampleKeepsEveryActiveTeam(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	group := h.fake.pushScimGroup("Engineering", nil, 3)
	retired := h.fake.pushScimGroup("Engineering", nil, 0)
	h.fake.scim.groups[retired].Active = false
	home, extra := h.fake.nextID("7ea0"), h.fake.nextID("7ea0")
	h.fake.teams[home] = &fakeTeam{ID: home, Name: "Platform"}
	h.fake.teams[extra] = &fakeTeam{ID: extra, Name: "Research"}
	// Both teams grant access, but the server placed all three people on Platform.
	for _, m := range []*fakeScimGroupMapping{
		{ID: h.fake.nextID("3f7c"), GroupID: group, TeamID: home, Precedence: 10, Placed: 3},
		{ID: h.fake.nextID("3f7c"), GroupID: group, TeamID: extra, Precedence: 100, Placed: 0},
		{ID: h.fake.nextID("3f7c"), GroupID: retired, TeamID: home, Precedence: 10, Placed: 0},
	} {
		h.fake.scim.groupMappings[m.ID] = m
	}
	example, err := os.ReadFile("../../examples/data-sources/aireserve_scim_group_mappings/data-source.tf")
	if err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(string(example)),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mappings.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(3)),
				statecheck.ExpectKnownOutputValue("team_ids_by_group", knownvalue.ObjectExact(map[string]knownvalue.Check{
					group: knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact(home), knownvalue.StringExact(extra)}),
				})),
			},
		}},
	})
}

func TestScimMappingAndIssueDataSources(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(true)
	h.fake.pushScimGroup("Engineering", nil, 31)
	h.fake.pushScimGroup("AI Reserve Admins", nil, 3)
	h.fake.addScimIssue("priya@acme.test", "team_move_refused", "Could not move to Platform: the person's cap exceeds its budget.")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "platform" { name = "Platform" }
data "aireserve_scim_groups" "engineering" { display_name = "Engineering" }
data "aireserve_scim_groups" "admins" { display_name = "AI Reserve Admins" }

resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = data.aireserve_scim_groups.engineering.groups[0].id
  team_id       = aireserve_team.platform.id
  precedence    = 10
}

resource "aireserve_scim_org_role_mapping" "admins" {
  scim_group_id = data.aireserve_scim_groups.admins.groups[0].id
  role          = "enterprise_admin"
  precedence    = 1
}

data "aireserve_scim_group_mapping" "engineering" {
  id = aireserve_scim_group_mapping.engineering.id
}

data "aireserve_scim_group_mappings" "all" {
  depends_on = [aireserve_scim_group_mapping.engineering]
}

data "aireserve_scim_org_role_mappings" "all" {
  depends_on = [aireserve_scim_org_role_mapping.admins]
}

data "aireserve_scim_sync_issues" "all" {}`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mapping.engineering", tfjsonpath.New("group_display_name"), knownvalue.StringExact("Engineering")),
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mapping.engineering", tfjsonpath.New("team_name"), knownvalue.StringExact("Platform")),
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mapping.engineering", tfjsonpath.New("precedence"), knownvalue.Int64Exact(10)),
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mapping.engineering", tfjsonpath.New("placed_count"), knownvalue.Int64Exact(31)),
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mappings.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue("data.aireserve_scim_group_mappings.all", tfjsonpath.New("mappings").AtSliceIndex(0).AtMapKey("team_name"), knownvalue.StringExact("Platform")),
				statecheck.ExpectKnownValue("data.aireserve_scim_org_role_mappings.all", tfjsonpath.New("role_mapping_enabled"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue("data.aireserve_scim_org_role_mappings.all", tfjsonpath.New("mappings").AtSliceIndex(0).AtMapKey("role"), knownvalue.StringExact("enterprise_admin")),
				statecheck.ExpectKnownValue("data.aireserve_scim_org_role_mappings.all", tfjsonpath.New("mappings").AtSliceIndex(0).AtMapKey("group_display_name"), knownvalue.StringExact("AI Reserve Admins")),
				statecheck.ExpectKnownValue("data.aireserve_scim_sync_issues.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue("data.aireserve_scim_sync_issues.all", tfjsonpath.New("issues").AtSliceIndex(0).AtMapKey("user_email"), knownvalue.StringExact("priya@acme.test")),
				statecheck.ExpectKnownValue("data.aireserve_scim_sync_issues.all", tfjsonpath.New("issues").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("team_move_refused")),
			},
		},
			// Removing the only enterprise_admin mapping is refused while roles
			// follow groups; the switch goes off (on the portal) before the
			// configuration is taken down.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.scim.roleMappingEnabled = false
					h.fake.mu.Unlock()
				},
				Config: h.config(`data "aireserve_scim_sync_issues" "all" {}`),
			},
		},
	})
}

func TestScimGroupMappingDataSourceUnknownIdIsAnError(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      h.config(`data "aireserve_scim_group_mapping" "missing" { id = "3f7c0000-0000-4000-8000-000000000000" }`),
			ExpectError: regexpMust(`get_scim_group_mapping failed[\s\S]*not_found`),
		}},
	})
}
