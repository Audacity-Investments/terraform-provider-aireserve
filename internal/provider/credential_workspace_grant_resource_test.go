package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func workspaceGrantConfig(workspaceID, kind, subjectID string) string {
	return fmt.Sprintf(`
resource "aireserve_credential_workspace_grant" "access" {
  workspace_id = %q
  subject_kind = %q
  subject_id   = %q
}`, workspaceID, kind, subjectID)
}

func TestCredentialWorkspaceGrantRequiresImport(t *testing.T) {
	h := newHarness(t)
	const unrelated = "cb8a43f5-2d61-4ca0-94b1-0427e5e39c5d"
	w := &fakeCredentialWorkspace{Name: "Analytics", UserIDs: []string{workspaceUserID}, TeamIDs: []string{unrelated}}
	h.fake.workspaces[customWorkspaceID] = w
	const addr = "aireserve_credential_workspace_grant.access"
	existing := h.config(workspaceGrantConfig(customWorkspaceID, "user", workspaceUserID))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: existing, ExpectError: regexpMust(`Credential workspace grant already exists[\s\S]*import`)},
			{Config: existing + `
import {
  to = aireserve_credential_workspace_grant.access
  id = "` + customWorkspaceID + `/user/` + workspaceUserID + `"
}`},
			{Config: existing, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{ResourceName: addr, ImportState: true, ImportStateId: customWorkspaceID + "/team/" + workspaceUserID,
				ExpectError: regexpMust("Credential workspace grant not found")},
			{ResourceName: addr, ImportState: true, ImportStateId: customWorkspaceID + "/group/" + workspaceUserID,
				ExpectError: regexpMust("Invalid credential workspace grant ID")},
			{Config: h.config(workspaceGrantConfig(customWorkspaceID, "team", workspaceTeamID)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
				}}},
		},
	})
	// Only replacement (one removal, one addition) and final destroy write.
	if h.fake.callCount("set_credential_workspace_grant") != 3 || len(w.UserIDs) != 0 || !slices.Equal(w.TeamIDs, []string{unrelated}) {
		t.Fatal("unexpected grant write or change to an unrelated grant")
	}
}

func TestCredentialWorkspaceGrantConcurrentCreation(t *testing.T) {
	h := newHarness(t)
	w := &fakeCredentialWorkspace{Name: "Analytics"}
	h.fake.workspaces[customWorkspaceID] = w
	// Another admin creates the grant after the preflight read, just as
	// the confirmed write arrives. Only createOnly can prevent adoption.
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "set_credential_workspace_grant" && in["granted"] == true {
			w.TeamIDs = []string{workspaceTeamID}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      h.config(workspaceGrantConfig(customWorkspaceID, "team", workspaceTeamID)),
			ExpectError: regexpMust(`set_credential_workspace_grant failed[\s\S]*grant already exists[\s\S]*Import`),
		}},
	})
	if h.fake.callCount("set_credential_workspace_grant") != 1 || !slices.Equal(w.TeamIDs, []string{workspaceTeamID}) {
		t.Fatal("a competing grant was overwritten or destroyed")
	}
}

func TestCredentialWorkspaceGrantRequiresCreateOnlySupport(t *testing.T) {
	h := newHarness(t)
	h.fake.workspaces[customWorkspaceID] = &fakeCredentialWorkspace{Name: "Analytics"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/admin/ops" {
			_, _ = w.Write([]byte(`{"ops":[
				{"id":"get_credential_workspace","inputSchema":{"properties":{"workspaceId":{}}}},
				{"id":"set_credential_workspace_grant","inputSchema":{"properties":{"workspaceId":{},"granted":{}}}}
			]}`))
			return
		}
		h.fake.handle(w, r)
	}))
	defer server.Close()
	t.Setenv(admin.BaseURLEnv, server.URL)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      h.config(workspaceGrantConfig(customWorkspaceID, "user", workspaceUserID)),
			ExpectError: regexpMust(`set_credential_workspace_grant\.createOnly`),
		}},
	})
	if h.fake.callCount("confirm:set_credential_workspace_grant") != 0 {
		t.Fatal("cannot send an unguarded grant creation")
	}
}

func TestCredentialWorkspaceRejectsDefaultAndInvalidIDs(t *testing.T) {
	h := newHarness(t)
	readOnly := regexpMust("Default credential workspace is read-only")
	grant := workspaceGrantConfig(fakeDefaultCredentialWorkspaceID, "team", workspaceTeamID)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(grant), ExpectError: readOnly},
			{Config: h.config(grant + `
import {
  to = aireserve_credential_workspace_grant.access
  id = "` + fakeDefaultCredentialWorkspaceID + `/team/` + workspaceTeamID + `"
}`), ExpectError: readOnly},
			{Config: h.config(`
resource "aireserve_credential_workspace" "analytics" { name = "Analytics" }
import {
  to = aireserve_credential_workspace.analytics
  id = "` + fakeDefaultCredentialWorkspaceID + `"
}`), ExpectError: readOnly},
			{Config: h.config(workspaceGrantConfig(customWorkspaceID, "group", workspaceTeamID)), ExpectError: regexpMust("subject_kind")},
			{Config: h.config(workspaceGrantConfig(customWorkspaceID, "user", strings.ToUpper(workspaceUserID))), ExpectError: regexpMust("lowercase UUID")},
			{Config: h.config(workspaceGrantConfig("default", "team", workspaceTeamID)), ExpectError: regexpMust("lowercase UUID")},
			{Config: h.config(`data "aireserve_credential_workspace" "bad" { id = "default" }`), ExpectError: regexpMust("lowercase UUID")},
		},
	})
	for _, op := range []string{"create_credential_workspace", "rename_credential_workspace", "delete_credential_workspace", "set_credential_workspace_grant"} {
		if h.fake.callCount("confirm:"+op) != 0 {
			t.Errorf("unexpected write to default: %s", op)
		}
	}
}
