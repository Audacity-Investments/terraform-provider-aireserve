package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestScimOrgRoleMappingLifecycle(t *testing.T) {
	h := newHarness(t)
	// Roles do not follow groups yet, so the final destroy may remove the
	// admins mapping; the refusal while they do is its own test below.
	h.fake.enableScim(false)
	admins := h.fake.pushScimGroup("AI Reserve Admins", nil, 3)
	analysts := h.fake.pushScimGroup("Analysts", nil, 12)
	config := func(role, precedence string) string {
		return h.config(`
data "aireserve_scim_groups" "admins" { display_name = "AI Reserve Admins" }
data "aireserve_scim_groups" "analysts" { display_name = "Analysts" }

resource "aireserve_scim_org_role_mapping" "admins" {
  scim_group_id = data.aireserve_scim_groups.admins.groups[0].id
  role          = "enterprise_admin"
  precedence    = 1
}

resource "aireserve_scim_org_role_mapping" "analysts" {
  scim_group_id = data.aireserve_scim_groups.analysts.groups[0].id
  role          = "` + role + `"` + precedence + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: config("viewer", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.admins", tfjsonpath.New("scim_group_id"), knownvalue.StringExact(admins)),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.admins", tfjsonpath.New("precedence"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("scim_group_id"), knownvalue.StringExact(analysts)),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("role"), knownvalue.StringExact("viewer")),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("precedence"), knownvalue.Int64Exact(100)),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("group_display_name"), knownvalue.StringExact("Analysts")),
				},
			},
			{
				Config: config("viewer", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// The role changes in place: one role mapping per group, re-set.
			{
				Config: config("user", "\n  precedence    = 50"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_scim_org_role_mapping.analysts", plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("role"), knownvalue.StringExact("user")),
					statecheck.ExpectKnownValue("aireserve_scim_org_role_mapping.analysts", tfjsonpath.New("precedence"), knownvalue.Int64Exact(50)),
				},
			},
			{
				ResourceName:      "aireserve_scim_org_role_mapping.analysts",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
	if n := h.fake.callCount("set_scim_org_role_mapping"); n != 3 {
		t.Errorf("set_scim_org_role_mapping called %d times, want 3 (two creates, one role change)", n)
	}
}

func TestScimOrgRoleMappingLastAdminRefusalSurfaces(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(true)
	h.fake.pushScimGroup("AI Reserve Admins", nil, 3)
	h.fake.pushScimGroup("Platform Admins", nil, 2)
	both := h.config(`
data "aireserve_scim_groups" "admins" { display_name = "AI Reserve Admins" }
data "aireserve_scim_groups" "platform" { display_name = "Platform Admins" }
resource "aireserve_scim_org_role_mapping" "admins" {
  scim_group_id = data.aireserve_scim_groups.admins.groups[0].id
  role          = "enterprise_admin"
}
resource "aireserve_scim_org_role_mapping" "platform" {
  scim_group_id = data.aireserve_scim_groups.platform.groups[0].id
  role          = "enterprise_admin"
}`)
	onlyAdmins := h.config(`
data "aireserve_scim_groups" "admins" { display_name = "AI Reserve Admins" }
resource "aireserve_scim_org_role_mapping" "admins" {
  scim_group_id = data.aireserve_scim_groups.admins.groups[0].id
  role          = "enterprise_admin"
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: both},
			// Two admin groups: removing one is fine.
			{Config: onlyAdmins},
			// Removing the last one while roles follow groups is the server's refusal, verbatim.
			{
				Config:      h.config(`data "aireserve_scim_groups" "admins" { display_name = "AI Reserve Admins" }`),
				ExpectError: regexpMust(`remove_scim_org_role_mapping failed[\s\S]*only group that grants the\s+enterprise admin role`),
			},
			// Turning role mapping off (on the portal) lets the destroy through.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.scim.roleMappingEnabled = false
					h.fake.mu.Unlock()
				},
				Config: h.config(`data "aireserve_scim_groups" "admins" { display_name = "AI Reserve Admins" }`),
			},
		},
	})
}

func TestScimOrgRoleMappingRejectsUnknownRole(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(true)
	h.fake.pushScimGroup("Analysts", nil, 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
data "aireserve_scim_groups" "analysts" { display_name = "Analysts" }
resource "aireserve_scim_org_role_mapping" "analysts" {
  scim_group_id = data.aireserve_scim_groups.analysts.groups[0].id
  role          = "admin"
}`),
			ExpectError: regexpMust(`role[\s\S]*enterprise_admin`),
		}},
	})
	if n := h.fake.callCount("set_scim_org_role_mapping"); n != 0 {
		t.Errorf("set_scim_org_role_mapping called %d times, want 0 (the role is validated before any call)", n)
	}
}
