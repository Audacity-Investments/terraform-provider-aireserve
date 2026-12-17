package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestScimRoleMappingSwitch(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	groupID := h.fake.pushScimGroup("Admins", nil, 2)
	h.fake.scim.roleMappings["admin"] = &fakeScimRoleMapping{ID: "admin", GroupID: groupID, Role: "enterprise_admin"}
	const addr = "aireserve_scim_role_mapping_enabled.org"
	on := h.config(`resource "aireserve_scim_role_mapping_enabled" "org" { enabled = true }`)
	off := h.config(`resource "aireserve_scim_role_mapping_enabled" "org" { enabled = false }`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: off}, // Adopt without rewriting the existing switch.
			{Config: on, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(organizationID)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("directory_id"), knownvalue.NotNull()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
			}},
			{ResourceName: addr, ImportState: true, ImportStateId: organizationID, ImportStateVerify: true},
			{Config: on, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{Config: off, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
			}},
			{Config: on},
			{PreConfig: func() { h.fake.enableScim(false) }, Config: on, ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
			}},
			{ResourceName: addr, ImportState: true, ImportStateId: groupID, ExpectError: regexpMust("Unexpected import id")},
		},
	})
	if !h.fake.scim.enabled || !h.fake.scim.roleMappingEnabled || len(h.fake.scim.roleMappings) != 1 {
		t.Fatal("destroy changed role mapping or provisioning")
	}
	if h.fake.callCount("set_scim_role_mapping_enabled") != 4 || h.fake.callCount("disable_scim") != 0 {
		t.Fatal("unexpected SCIM write")
	}
}

func TestScimRoleMappingSwitchRefusesUnsafeEnablement(t *testing.T) {
	h := newHarness(t)
	on := h.config(`resource "aireserve_scim_role_mapping_enabled" "org" { enabled = true }`)
	refused := regexpMust("No active SCIM admin group with members")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_scim_role_mapping_enabled" "org" {}`), ExpectError: regexpMust("Missing required argument")},
			{Config: on, ExpectError: regexpMust("SCIM provisioning is not enabled")},
			{PreConfig: func() { h.fake.enableScim(false) }, Config: on, ExpectError: refused},
			{PreConfig: func() {
				id := h.fake.pushScimGroup("Empty", nil, 0)
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				h.fake.scim.roleMappings["admin"] = &fakeScimRoleMapping{ID: "admin", GroupID: id, Role: "enterprise_admin"}
			}, Config: on, ExpectError: refused},
			{PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				group := h.fake.scim.groups[h.fake.scim.roleMappings["admin"].GroupID]
				group.Active, group.MemberCount = false, 2
			}, Config: on, ExpectError: refused},
		},
	})
	if h.fake.callCount("set_scim_role_mapping_enabled") != 0 || h.fake.callCount("enable_scim") != 0 {
		t.Fatal("unsafe configuration reached a SCIM write")
	}
}
