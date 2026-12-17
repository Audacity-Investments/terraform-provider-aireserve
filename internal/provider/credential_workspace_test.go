package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fw "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

const (
	customWorkspaceID = "aed81370-f79d-4dd0-8020-d580b7a41737"
	workspaceUserID   = "af1c62df-f340-4dc7-abb0-7aec8ee68b87"
	workspaceTeamID   = "7b271faf-0d50-4c09-b809-d8f41f8074ef"
)

func TestCredentialWorkspaceLifecycle(t *testing.T) {
	h := newHarness(t)
	const (
		firstID   = "00000001-0000-4000-8000-000000000000"
		workspace = "aireserve_credential_workspace.analytics"
		user      = "aireserve_credential_workspace_grant.analyst"
		team      = "aireserve_credential_workspace_grant.research"
		lookup    = "data.aireserve_credential_workspace.analytics"
	)
	initial := h.config(`
resource "aireserve_credential_workspace" "analytics" { name = "Analytics" }
resource "aireserve_credential_workspace_grant" "analyst" {
  workspace_id = aireserve_credential_workspace.analytics.id
  subject_kind = "user"
  subject_id   = "` + workspaceUserID + `"
}
resource "aireserve_credential_workspace_grant" "research" {
  workspace_id = aireserve_credential_workspace.analytics.id
  subject_kind = "team"
  subject_id   = "` + workspaceTeamID + `"
}`)
	inspect := initial + `
data "aireserve_credential_workspace" "analytics" {
  id         = aireserve_credential_workspace.analytics.id
  depends_on = [aireserve_credential_workspace_grant.analyst, aireserve_credential_workspace_grant.research]
}`
	renamed := strings.Replace(initial, "Analytics", "Insights", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: inspect, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(user, tfjsonpath.New("id"), knownvalue.StringExact(firstID+"/user/"+workspaceUserID)),
				statecheck.ExpectKnownValue(team, tfjsonpath.New("id"), knownvalue.StringExact(firstID+"/team/"+workspaceTeamID)),
				statecheck.ExpectKnownValue(lookup, tfjsonpath.New("name"), knownvalue.StringExact("Analytics")),
				statecheck.ExpectKnownValue(lookup, tfjsonpath.New("is_default"), knownvalue.Bool(false)),
				expectSet(lookup, "user_ids", workspaceUserID),
				expectSet(lookup, "team_ids", workspaceTeamID),
			}},
			{ResourceName: workspace, ImportState: true, ImportStateVerify: true},
			{ResourceName: user, ImportState: true, ImportStateVerify: true},
			{ResourceName: team, ImportState: true, ImportStateVerify: true},
			{Config: inspect, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{Config: renamed, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(workspace, plancheck.ResourceActionUpdate),
			}}, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(workspace, tfjsonpath.New("id"), knownvalue.StringExact(firstID)),
				statecheck.ExpectKnownValue(workspace, tfjsonpath.New("name"), knownvalue.StringExact("Insights")),
			}},
			// Repair only the missing direct grant and the name changed in the portal.
			{Config: renamed, PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				w := h.fake.workspaces[firstID]
				w.Name, w.UserIDs = "Renamed manually", nil
			}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(workspace, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(user, plancheck.ResourceActionCreate),
				plancheck.ExpectResourceAction(team, plancheck.ResourceActionNoop),
			}}},
			// The same typed not_found evicts both the workspace and its grants.
			{Config: renamed, PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				delete(h.fake.workspaces, firstID)
			}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(workspace, plancheck.ResourceActionCreate),
				plancheck.ExpectResourceAction(user, plancheck.ResourceActionCreate),
				plancheck.ExpectResourceAction(team, plancheck.ResourceActionCreate),
			}}},
		},
	})
	for op, want := range map[string]int{
		"create_credential_workspace": 2, "rename_credential_workspace": 2,
		"delete_credential_workspace": 1, "set_credential_workspace_grant": 7,
	} {
		if got, confirmations := h.fake.callCount(op), h.fake.callCount("confirm:"+op); got != want || confirmations != want {
			t.Errorf("%s: %d executions and %d confirmations, want %d each", op, got, confirmations, want)
		}
	}
	if len(h.fake.workspaces) != 1 || h.fake.workspaces[fakeDefaultCredentialWorkspaceID] == nil {
		t.Fatal("destroy should leave only the implicit workspace")
	}
}

func TestCredentialWorkspaceRenameRequiresMatchingReceipt(t *testing.T) {
	h := newHarness(t)
	h.fake.workspaces[customWorkspaceID] = &fakeCredentialWorkspace{Name: "Other"}
	var preflight bool
	h.fake.onCall = func(op string, in map[string]any) {
		switch op {
		case "get_credential_workspace":
			preflight = true
		case "rename_credential_workspace":
			if !preflight {
				t.Error("rename skipped the live workspace check")
			}
			// Simulate a successful response for a different workspace.
			in["workspaceId"] = customWorkspaceID
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_credential_workspace" "prod" { name = "Staging" }`)},
			{Config: h.config(`resource "aireserve_credential_workspace" "prod" { name = "Production" }`),
				ExpectError: regexpMust("Unexpected credential workspace ID")},
		},
	})
	if h.fake.callCount("rename_credential_workspace") != 1 || h.fake.workspaces[customWorkspaceID] == nil {
		t.Fatal("expected one rename without adopting the other workspace")
	}
}

func TestCredentialWorkspaceInventoryAndDefault(t *testing.T) {
	h := newHarness(t)
	for i := range 25 {
		h.fake.workspaces[h.fake.nextID("")] = &fakeCredentialWorkspace{Name: fmt.Sprintf("Project %d", i)}
	}
	h.fake.workspaces[customWorkspaceID] = &fakeCredentialWorkspace{Name: "Analytics"}
	const all = "data.aireserve_credential_workspaces.all"
	const implicit = "data.aireserve_credential_workspace.implicit"
	const inventory = `data "aireserve_credential_workspaces" "all" {}`
	rows := tfjsonpath.New("workspaces")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(inventory + `
data "aireserve_credential_workspace" "implicit" {
  id = one([for w in data.aireserve_credential_workspaces.all.workspaces : w.id if w.is_default])
}`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(all, tfjsonpath.New("total_count"), knownvalue.Int64Exact(27)),
				statecheck.ExpectKnownValue(all, rows.AtSliceIndex(26).AtMapKey("id"), knownvalue.StringExact(customWorkspaceID)),
				statecheck.ExpectKnownValue(all, rows.AtSliceIndex(26).AtMapKey("name"), knownvalue.StringExact("Analytics")),
				statecheck.ExpectKnownValue(implicit, tfjsonpath.New("id"), knownvalue.StringExact(fakeDefaultCredentialWorkspaceID)),
				statecheck.ExpectKnownValue(implicit, tfjsonpath.New("name"), knownvalue.StringExact("default")),
				statecheck.ExpectKnownValue(implicit, tfjsonpath.New("is_default"), knownvalue.Bool(true)),
				expectSet(implicit, "user_ids"), expectSet(implicit, "team_ids"),
			}},
			{Config: h.config(`data "aireserve_credential_workspace" "missing" { id = "c47771a4-a1bd-4bb3-b0f6-f153359eaf9e" }`),
				ExpectError: regexpMust(`get_credential_workspace failed[\s\S]*not_found`)},
			// An ignored page parameter must not produce duplicates or an endless loop.
			{Config: h.config(inventory), PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				h.fake.onCall = func(op string, in map[string]any) {
					if op == "list_credential_workspaces" {
						in["page"] = float64(1)
					}
				}
			}, ExpectError: regexpMust("Incomplete credential workspace list")},
		},
	})
}

func TestCredentialWorkspaceDestroyDoesNotCascade(t *testing.T) {
	h := newHarness(t)
	w := &fakeCredentialWorkspace{Name: "Analytics", TeamIDs: []string{workspaceTeamID}, HasKeyHistory: true}
	h.fake.workspaces[customWorkspaceID] = w
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
resource "aireserve_credential_workspace" "analytics" { name = "Analytics" }
import {
  to = aireserve_credential_workspace.analytics
  id = "` + customWorkspaceID + `"
}`)},
			{Config: h.config(""), ExpectError: regexpMust("Credential workspace still has direct grants")},
			{Config: h.config(""), PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				w.TeamIDs = nil
			}, ExpectError: regexpMust(`delete_credential_workspace failed[\s\S]*Workspace is not empty[\s\S]*key history`)},
			// Stop managing the workspace without discarding its key history.
			{Config: h.config(`
removed {
  from = aireserve_credential_workspace.analytics
  lifecycle { destroy = false }
}`)},
		},
	})
	if h.fake.callCount("delete_credential_workspace") != 1 || h.fake.workspaces[customWorkspaceID] != w {
		t.Fatal("expected just the server's refusal for retained history")
	}
	for _, op := range []string{"set_credential_workspace_grant", "revoke_client_api_key", "remove_provider_key", "disconnect_cloud_account"} {
		if h.fake.callCount(op) != 0 {
			t.Errorf("destroy must not call %s", op)
		}
	}
}

func TestCredentialWorkspaceDefaultDestroyWithoutRefresh(t *testing.T) {
	h := newHarness(t)
	client := admin.New(h.fake.server.URL, testToken)
	ctx := t.Context()
	id := types.StringValue(fakeDefaultCredentialWorkspaceID)
	for _, tc := range []struct {
		r     fw.Resource
		model any
	}{
		{&credentialWorkspaceResource{client}, credentialWorkspaceModel{ID: id, Name: types.StringValue("Stale name")}},
		{&credentialWorkspaceGrantResource{client}, credentialWorkspaceGrantModel{
			ID: types.StringValue(fakeDefaultCredentialWorkspaceID + "/user/" + workspaceUserID), WorkspaceID: id,
			SubjectKind: types.StringValue("user"), SubjectID: types.StringValue(workspaceUserID),
		}},
	} {
		var schema fw.SchemaResponse
		tc.r.Schema(ctx, fw.SchemaRequest{}, &schema)
		state := tfsdk.State{Schema: schema.Schema}
		if d := state.Set(ctx, tc.model); d.HasError() {
			t.Fatal(d)
		}
		var resp fw.DeleteResponse
		tc.r.Delete(ctx, fw.DeleteRequest{State: state}, &resp)
		if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != "Default credential workspace is read-only" {
			t.Errorf("%T should refuse default even with stale state: %v", tc.r, resp.Diagnostics)
		}
	}
	if h.fake.callCount("confirm:delete_credential_workspace") != 0 || h.fake.callCount("confirm:set_credential_workspace_grant") != 0 {
		t.Fatal("destroy attempted to modify default")
	}
}

func TestCredentialWorkspaceNameValidation(t *testing.T) {
	h := newHarness(t)
	var steps []resource.TestStep
	for _, name := range []string{
		"", " ", " padded", "padded ", "DeFaUlT", "a\tb", "a\u200bb", "a  b", "a\u00a0b",
		"a[approval-report]b", strings.Repeat("a", 81), strings.Repeat("🌱", 41),
	} {
		steps = append(steps, resource.TestStep{
			Config:      h.config(fmt.Sprintf(`resource "aireserve_credential_workspace" "invalid" { name = %q }`, name)),
			ExpectError: regexpMust("Invalid credential workspace name"),
		})
	}
	steps = append(steps, resource.TestStep{
		Config: h.config(`
resource "terraform_data" "late" { input = "DEFAULT" }
resource "aireserve_credential_workspace" "invalid" { name = terraform_data.late.output }`),
		ExpectError: regexpMust("Invalid credential workspace name"),
	})
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: h.factories, Steps: steps})
	if h.fake.callCount("create_credential_workspace") != 0 {
		t.Fatal("invalid names must not reach the server")
	}
}

func TestCredentialWorkspaceCreateRequiresKnownNameReadSupportAndID(t *testing.T) {
	production := types.StringValue("Production")
	for _, tc := range []struct {
		label      string
		name       types.String
		advertised bool
		id         string
		want       string
	}{
		{"unknown name", types.StringUnknown(), true, "", "Unknown credential workspace name"},
		{"missing read operation", production, false, "", "Cannot verify credential workspace read support in the admin catalog"},
		{"missing ID", production, true, "", "Missing credential workspace ID"},
		{"invalid ID", production, true, strings.ToUpper(customWorkspaceID), "Missing credential workspace ID"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case !tc.advertised && r.URL.Path == "/v1/admin/ops":
					_, _ = w.Write([]byte(`{"ops":[{"id":"create_credential_workspace","inputSchema":{"properties":{"name":{}}}}]}`))
				case r.URL.Path == "/v1/admin/ops":
					_ = json.NewEncoder(w).Encode(map[string]any{"ops": fakeCredentialWorkspaceOps()})
				case tc.advertised && known(tc.name) && r.URL.Path == "/v1/admin/create_credential_workspace":
					_ = json.NewEncoder(w).Encode(executed("Created", map[string]any{"id": tc.id}).body)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			ctx := t.Context()
			r := &credentialWorkspaceResource{client: admin.New(server.URL, testToken)}
			var schema fw.SchemaResponse
			r.Schema(ctx, fw.SchemaRequest{}, &schema)
			req := fw.CreateRequest{Plan: tfsdk.Plan{Schema: schema.Schema}}
			if d := req.Plan.Set(ctx, credentialWorkspaceModel{ID: types.StringUnknown(), Name: tc.name}); d.HasError() {
				t.Fatal(d)
			}
			resp := fw.CreateResponse{State: tfsdk.State{Schema: schema.Schema}}
			r.Create(ctx, req, &resp)
			if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != tc.want || !resp.State.Raw.IsNull() {
				t.Fatalf("expected %q and no state, got %v", tc.want, resp.Diagnostics)
			}
		})
	}
}

func TestCredentialWorkspaceReadFailsClosed(t *testing.T) {
	for name, response := range map[string]reply{
		"advertised but denied": refused(http.StatusForbidden, "forbidden", "Read denied"),
		"unavailable operation": refused(404, "unknown_op", "Unknown operation"),
		"missing grants": executed("Workspace", map[string]any{
			"id": customWorkspaceID, "isDefault": false, "name": "Analytics",
		}),
		"invalid grant": executed("Workspace", map[string]any{
			"id": customWorkspaceID, "isDefault": false, "name": "Analytics", "userIds": []string{""}, "teamIds": []string{},
		}),
		"missing default flag": executed("Workspace", map[string]any{
			"id": customWorkspaceID, "name": "Analytics", "userIds": []string{}, "teamIds": []string{},
		}),
		"wrong workspace": executed("Workspace", map[string]any{
			"id": fakeDefaultCredentialWorkspaceID, "isDefault": false, "name": "Another", "userIds": []string{}, "teamIds": []string{},
		}),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/admin/ops" {
					_ = json.NewEncoder(w).Encode(map[string]any{"ops": fakeCredentialWorkspaceOps()})
					return
				}
				w.WriteHeader(response.status)
				_ = json.NewEncoder(w).Encode(response.body)
			}))
			defer server.Close()
			var d diag.Diagnostics
			read := customCredentialWorkspace(t.Context(), admin.New(server.URL, testToken), customWorkspaceID, true, &d)
			if read != nil || !d.HasError() {
				t.Fatal("invalid read must fail, not evict a resource or allow a write")
			}
		})
	}
}
