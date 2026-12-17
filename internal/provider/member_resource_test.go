package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestMemberLifecycle(t *testing.T) {
	h := newHarness(t)
	member := func(body string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_member" "ana" {
  email = "ana@example.com"` + body + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: member("\n  name = \"Ana\"\n  team_id = aireserve_team.t.id"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("role"), knownvalue.StringExact("user")),
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("team_name"), knownvalue.StringExact("Platform")),
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("is_active"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("deleted"), knownvalue.Bool(false)),
				},
			},
			// Role, name and team change: three ops, no reinvite.
			{
				Config: member("\n  name = \"Ana B.\"\n  role = \"enterprise_admin\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("role"), knownvalue.StringExact("enterprise_admin")),
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("name"), knownvalue.StringExact("Ana B.")),
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("team_name"), knownvalue.Null()),
				},
			},
			// Deactivate through the resource.
			{
				Config: member("\n  name = \"Ana B.\"\n  role = \"enterprise_admin\"\n  active = false"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("is_active"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName: "aireserve_member.ana", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"send_onboarding_email", "team_id"},
			},
		},
	})
	if n := h.fake.callCount("invite_user"); n != 1 {
		t.Errorf("invite_user called %d times, want 1", n)
	}
	if n := h.fake.callCount("set_user_org_role"); n != 1 {
		t.Errorf("set_user_org_role called %d times, want 1", n)
	}
	if n := h.fake.callCount("assign_member_team"); n != 1 {
		t.Errorf("assign_member_team called %d times, want 1", n)
	}
	// Once to deactivate; the destroy sees an inactive member and sends nothing.
	if n := h.fake.callCount("set_member_active"); n != 1 {
		t.Errorf("set_member_active called %d times, want 1", n)
	}
}

// A deactivated member still counts as one of their team's members, so the
// destroy has to move them to Unassigned or the team's own destroy is refused.
func TestMemberDestroyedWithItsTeam(t *testing.T) {
	for _, tc := range []struct {
		name, body      string
		wantDeactivates int
	}{
		{"active", "", 1},
		// Already inactive: nothing to deactivate, but still on the team.
		{"inactive", "\n  active = false", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{{Config: h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_member" "ana" {
  email   = "ana@example.com"
  team_id = aireserve_team.t.id` + tc.body + `
}`)}},
			})
			if n := h.fake.callCount("delete_team"); n != 1 {
				t.Errorf("delete_team called %d times, want 1", n)
			}
			if n := h.fake.callCount("set_member_active"); n != tc.wantDeactivates {
				t.Errorf("set_member_active called %d times, want %d", n, tc.wantDeactivates)
			}
			h.fake.mu.Lock()
			defer h.fake.mu.Unlock()
			if len(h.fake.teams) != 0 {
				t.Error("the team should be deleted once its member is moved to Unassigned")
			}
			for _, u := range h.fake.org.users {
				if u.Active || u.TeamID != nil {
					t.Errorf("destroy should leave the member inactive and unassigned, got active=%v team=%v", u.Active, u.TeamID)
				}
			}
		})
	}
}

func TestMemberDeletedInPortalRecreates(t *testing.T) {
	h := newHarness(t)
	config := h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for _, u := range h.fake.org.users {
						u.Deleted = true
						u.Email = "deleted+" + u.Email
					}
					h.fake.mu.Unlock()
				},
				Config: config,
			},
		},
	})
	if n := h.fake.callCount("invite_user"); n != 2 {
		t.Errorf("invite_user called %d times, want 2 (create, recreate after portal delete)", n)
	}
	if n := h.fake.callCount("set_member_active"); n != 1 {
		t.Errorf("set_member_active called %d times, want 1 (destroy deactivates the live member)", n)
	}
}

func TestMemberDuplicateEmailIsTheServersFailure(t *testing.T) {
	h := newHarness(t)
	h.fake.addUser("ana@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`),
			ExpectError: regexpMust(`invite_user failed[\s\S]*already exists`),
		}},
	})
}

// A member the identity provider writes through SCIM (AIR-1878): the row
// says so, the provider refuses to change what the identity provider owns,
// and a destroy leaves the account to it.
func TestMemberManagedByIdentityProvider(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(true)
	config := func(body string) string {
		return h.config(`
resource "aireserve_member" "priya" {
  email = "priya@example.com"` + body + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: config("\n  name = \"Priya\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member.priya", tfjsonpath.New("managed_by"), knownvalue.Null()),
				},
			},
			// Okta takes the account over (the IdP linked it with a PUT); the next refresh reads managed_by.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for _, u := range h.fake.org.users {
						okta := "okta"
						u.ManagedBy = &okta
					}
					h.fake.mu.Unlock()
				},
				Config: config("\n  name = \"Priya\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member.priya", tfjsonpath.New("managed_by"), knownvalue.StringExact("okta")),
				},
			},
			// A rename is refused by the provider itself, naming Okta, before any call.
			{
				Config:      config("\n  name = \"Priya R.\""),
				ExpectError: regexpMust(`Managed by Okta[\s\S]*Change name`),
			},
			// Do not send a competing role write even when a manual override could succeed.
			{
				Config:      config("\n  name = \"Priya\"\n  role = \"viewer\""),
				ExpectError: regexpMust(`Managed by Okta[\s\S]*Change role`),
			},
		},
	})
	if n := h.fake.callCount("update_member_profile"); n != 0 {
		t.Errorf("update_member_profile called %d times, want 0 (the provider refused before calling)", n)
	}
	// The destroy did not deactivate the account: Okta decides that.
	if n := h.fake.callCount("set_member_active"); n != 0 {
		t.Errorf("set_member_active called %d times, want 0 (a managed member is left to the identity provider)", n)
	}
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	for _, u := range h.fake.org.users {
		if !u.Active {
			t.Errorf("%s was deactivated by the destroy", u.Email)
		}
	}
}

func TestMemberImportPreservesAccess(t *testing.T) {
	h := newHarness(t)
	id := h.fake.addUser("inactive@example.com", nil)
	h.fake.org.users[id].Active = false
	h.fake.org.users[id].Role = "viewer"
	config := h.config(`
import {
  to = aireserve_member.inactive
  id = "` + id + `"
}
resource "aireserve_member" "inactive" { email = "inactive@example.com" }`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{Config: config, ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectKnownValue("aireserve_member.inactive", tfjsonpath.New("role"), knownvalue.StringExact("viewer")),
			statecheck.ExpectKnownValue("aireserve_member.inactive", tfjsonpath.New("active"), knownvalue.Bool(false)),
		}}},
	})
	for _, op := range []string{"set_member_active", "set_user_org_role"} {
		if n := h.fake.callCount(op); n != 0 {
			t.Errorf("unexpected permission change: %s called %d times", op, n)
		}
	}
}

func TestMemberInactiveAtInvite(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`resource "aireserve_member" "ana" {
  email = "ana@example.com"
  active = false
  send_onboarding_email = false
}`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("is_active"), knownvalue.Bool(false)),
			},
		}},
	})
	if n := h.fake.callCount("set_member_active"); n != 1 {
		t.Errorf("set_member_active called %d times, want 1 at invite", n)
	}
}

func TestMemberSCIMAdoptionDoesNotApplyInviteDefaults(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(true)
	config := h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config},
			{Config: config, PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				idp, team := "entra", "eng"
				for _, u := range h.fake.org.users {
					u.ManagedBy, u.TeamID, u.Role, u.Active = &idp, &team, "viewer", false
				}
			}, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("team_id"), knownvalue.StringExact("eng")),
				statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("role"), knownvalue.StringExact("viewer")),
				statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("active"), knownvalue.Bool(false)),
			}},
		},
	})
	for _, op := range []string{"set_member_active", "set_user_org_role", "assign_member_team"} {
		if n := h.fake.callCount(op); n != 0 {
			t.Errorf("unexpected directory override: %s called %d times", op, n)
		}
	}
}

// PreApply checks run after the CLI saves the plan, without a second refresh.
type changeMemberAfterPlan struct {
	fake   *fakeAdmin
	change func(*fakeUser)
}

func (a changeMemberAfterPlan) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	a.fake.mu.Lock()
	defer a.fake.mu.Unlock()
	for _, u := range a.fake.org.users {
		a.change(u)
	}
}

func TestMemberReactivatedAfterDestroyPlan(t *testing.T) {
	for _, tc := range []struct {
		name       string
		managedBy  *string
		wantWrites int
	}{
		{"manual", nil, 1},
		{"adopted", strp("okta"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			id := h.fake.addUser("ana@example.com", nil)
			h.fake.org.users[id].Active = false
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: h.config(`
import {
  to = aireserve_member.ana
  id = "` + id + `"
}
resource "aireserve_member" "ana" { email = "ana@example.com" }`),
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue("aireserve_member.ana", tfjsonpath.New("is_active"), knownvalue.Bool(false)),
						}},
					{Config: h.config(`# removed`), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("aireserve_member.ana", plancheck.ResourceActionDestroy),
						changeMemberAfterPlan{h.fake, func(u *fakeUser) {
							u.Active, u.ManagedBy = true, tc.managedBy
						}},
					}}},
				},
			})
			for _, op := range []string{"confirm:set_member_active", "set_member_active"} {
				if n := h.fake.callCount(op); n != tc.wantWrites {
					t.Errorf("%s called %d times, want %d", op, n, tc.wantWrites)
				}
			}
			h.fake.mu.Lock()
			defer h.fake.mu.Unlock()
			if h.fake.org.users[id].Active != (tc.managedBy != nil) {
				t.Error("destroy should only deactivate a reactivated manual account")
			}
		})
	}
}

func TestMemberSCIMAdoptionAfterPlan(t *testing.T) {
	for _, action := range []plancheck.ResourceActionType{plancheck.ResourceActionUpdate, plancheck.ResourceActionDestroy} {
		t.Run(string(action), func(t *testing.T) {
			h := newHarness(t)
			h.fake.enableScim(false) // The server would accept a manual role override.
			step := resource.TestStep{
				Config: h.config(`# removed`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_member.ana", action),
					changeMemberAfterPlan{h.fake, func(u *fakeUser) { u.ManagedBy = strp("okta") }},
				}},
			}
			if action == plancheck.ResourceActionUpdate {
				step.Config = h.config(`resource "aireserve_member" "ana" {
  email = "ana@example.com"
  role  = "viewer"
}`)
				step.ExpectError = regexpMust(`(?i)ownership changed[\s\S]*refresh and replan`)
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`)},
					step,
				},
			})
			for _, op := range []string{"update_member_profile", "set_user_org_role", "assign_member_team", "set_member_active"} {
				if h.fake.callCount(op) != 0 || h.fake.callCount("confirm:"+op) != 0 {
					t.Errorf("saved plan attempted %s after directory adoption", op)
				}
			}
		})
	}
}

func TestMemberSCIMAdoptionDuringDeactivate(t *testing.T) {
	h := newHarness(t)
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "set_member_active" {
			idp := "okta"
			h.fake.org.users[str(in, "userId")].ManagedBy = &idp
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`)},
			{Config: h.config(`# removed`)},
		},
	})
	if n := h.fake.callCount("set_member_active"); n != 1 {
		t.Errorf("expected one refused deactivation, got %d", n)
	}
}

func TestMemberSCIMUnknownFields(t *testing.T) {
	h := newHarness(t)
	h.fake.enableScim(false)
	const addr = "aireserve_member.ana"
	config := func(email string) string {
		return h.config(`
resource "terraform_data" "directory" {
  input = { email = "` + email + `", name = "Ana", role = "user", team = "eng", active = true }
}
resource "aireserve_member" "ana" {
  email   = terraform_data.directory.output.email
  name    = terraform_data.directory.output.name
  role    = terraform_data.directory.output.role
  team_id = terraform_data.directory.output.team
  active  = terraform_data.directory.output.active
  send_onboarding_email = false
}`)
	}
	checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}
	for _, field := range []string{"email", "name", "role", "team_id", "active"} {
		checks = append(checks, plancheck.ExpectUnknownValue(addr, tfjsonpath.New(field)))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`)},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					defer h.fake.mu.Unlock()
					idp, name, team := "okta", "Ana", "eng"
					for _, u := range h.fake.org.users {
						u.ManagedBy, u.Name, u.TeamID = &idp, &name, &team
					}
				},
				Config:           config("ana@example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: checks},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("send_onboarding_email"), knownvalue.Bool(false)),
				},
			},
			{
				Config:           config("other@example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: checks},
				ExpectError:      regexpMust(`Managed by Okta[\s\S]*Change email`),
			},
		},
	})
	if h.fake.callCount("invite_user") != 1 || h.fake.callCount("set_member_active") != 0 {
		t.Fatal("an unknown email must not replace a directory-managed account")
	}
}

func TestMemberManualEmailChangeReplaces(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`)},
			{
				Config: h.config(`resource "aireserve_member" "ana" { email = "ana@example.org" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_member.ana", plancheck.ResourceActionReplace),
				}},
			},
		},
	})
}

func TestMemberCreateUsesTheInvitedId(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`resource "aireserve_member" "ana" { email = "ana@example.com" }`),
		}},
	})
	if n := h.fake.callCount("list_org_users"); n != 0 {
		t.Errorf("list_org_users called %d times, want 0 (invite_user returns the id and get_org_user reads it)", n)
	}
	if n := h.fake.callCount("get_org_user"); n < 1 {
		t.Errorf("get_org_user called %d times, want the typed read", n)
	}
}
