package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// Fail just one operation during Create. Refresh and destroy see the state
// left by the successful writes.
func failCreateOperation(t *testing.T, h *harness, op string, failure reply) {
	t.Helper()
	var failed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/admin/"+op && !failed.Swap(true) {
			w.WriteHeader(failure.status)
			_ = json.NewEncoder(w).Encode(failure.body)
			return
		}
		h.fake.handle(w, req)
	}))
	t.Cleanup(server.Close)
	t.Setenv(admin.BaseURLEnv, server.URL)
}

// With refresh disabled the next destroy plan shows exactly what Terraform
// kept from the failed apply, before a successful read can mask missing state.
type expectFailedCreateState map[string]any

func (want expectFailedCreateState) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	if len(req.Plan.ResourceChanges) != 1 {
		resp.Error = fmt.Errorf("expected one resource after failed create, got %d", len(req.Plan.ResourceChanges))
		return
	}
	got, _ := req.Plan.ResourceChanges[0].Change.Before.(map[string]any)
	if !maps.Equal(got, want) {
		resp.Error = fmt.Errorf("state after failed create: got %#v, want %#v", got, want)
	}
}

func TestMemberInviteSurvivesReadFailure(t *testing.T) {
	for name, failure := range map[string]reply{
		"unavailable": refused(http.StatusServiceUnavailable, "unavailable", "Try again"),
		"not found":   notFound("User not found"),
		"wrong ID":    executed("User", map[string]any{"id": "different"}),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			failCreateOperation(t, h, "get_org_user", failure)
			const teamID = "7ea40001-0000-4000-8000-000000000000"
			h.fake.teams[teamID] = &fakeTeam{ID: teamID, Name: "Platform"}
			const addr = "aireserve_member.ana"
			cfg := h.config(`resource "aireserve_member" "ana" {
  email = "ana@example.com"
  role = "viewer"
  team_id = "` + teamID + `"
  send_onboarding_email = false
}`)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: cfg, ConfigStateChecks: []statecheck.StateCheck{
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact("5e110001-0000-4000-8000-000000000000")),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("active"), knownvalue.Bool(true)),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("is_active"), knownvalue.Bool(true)),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("deleted"), knownvalue.Bool(false)),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("name"), knownvalue.Null()),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("team_name"), knownvalue.Null()),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("managed_by"), knownvalue.Null()),
					}},
					{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue(addr, tfjsonpath.New("team_name"), knownvalue.StringExact("Platform")),
						}},
				},
			})
			if h.fake.callCount("invite_user") != 1 || h.fake.callCount("set_member_active") != 1 || h.fake.callCount("list_org_users") != 0 {
				t.Fatal("expected one invite and final deactivation by ID, without an email lookup")
			}
		})
	}
}

func TestMemberInactiveInviteNeedsLiveOwnershipCheck(t *testing.T) {
	h := newHarness(t)
	failCreateOperation(t, h, "get_org_user", refused(http.StatusServiceUnavailable, "unavailable", "Try again"))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_member" "ana" {
  email = "ana@example.com"
  name = "Ana"
  active = false
  send_onboarding_email = false
}`), ExpectError: regexpMust(`Could not deactivate invited member[\s\S]*get_org_user[\s\S]*503`)},
			{Config: h.config(`# removed`), PreConfig: func() {
				if h.fake.callCount("confirm:set_member_active") != 0 {
					t.Error("attempted deactivation without checking directory ownership")
				}
			}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("aireserve_member.ana", plancheck.ResourceActionDestroy),
				expectFailedCreateState{
					"id": "5e110001-0000-4000-8000-000000000000", "email": "ana@example.com", "name": "Ana", "role": "user",
					"send_onboarding_email": false, "active": true, "is_active": true, "deleted": false,
					"team_id": nil, "team_name": nil, "managed_by": nil,
				},
			}}},
		},
	})
	if h.fake.callCount("invite_user") != 1 || h.fake.callCount("set_member_active") != 1 {
		t.Fatal("expected destroy to deactivate the account created before the read failed")
	}
}

func TestOrganizationBrandingCreateKeepsOnlyAcknowledgedWrites(t *testing.T) {
	for _, tc := range []struct {
		fail string
		want expectFailedCreateState
	}{
		{"set_whitelabeling", nil},
		{"set_window_title", expectFailedCreateState{
			"id": "organization", "whitelabeling_enabled": true, "window_title": nil, "has_logo": nil, "updated_at": nil,
		}},
		{"get_org_branding", expectFailedCreateState{
			"id": "organization", "whitelabeling_enabled": true, "window_title": "Acme AI", "has_logo": nil, "updated_at": nil,
		}},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			h := newHarness(t)
			failCreateOperation(t, h, tc.fail, refused(http.StatusServiceUnavailable, "unavailable", "Try again"))
			checks := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
			if tc.want != nil {
				checks = []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_organization_branding.b", plancheck.ResourceActionDestroy),
					tc.want,
				}
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
				Steps: []resource.TestStep{
					{Config: h.config(`resource "aireserve_organization_branding" "b" {
  whitelabeling_enabled = true
  window_title = "Acme AI"
}`), ExpectError: regexpMust(tc.fail + ` failed[\s\S]*503`)},
					{Config: h.config(`# removed`), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: checks}},
				},
			})
			h.fake.mu.Lock()
			defer h.fake.mu.Unlock()
			if h.fake.org.whitelabeling || h.fake.org.windowTitle != nil {
				t.Error("destroy left branding changes from the failed apply")
			}
		})
	}
}
