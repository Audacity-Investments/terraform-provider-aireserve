package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const testCredentialScope = "abc12345-0000-4000-8000-000000000001"
const otherCredentialScope = "abc12345-0000-4000-8000-000000000002"

func TestWorkspaceAPIKeys(t *testing.T) {
	h := newHarness(t)
	h.fake.workspaces[testCredentialScope] = &fakeCredentialWorkspace{Name: "Production"}
	h.fake.onCall = func(op string, in map[string]any) {
		switch op {
		case "create_client_api_key", "create_team_api_key":
			if str(in, "name") == "App" && (in["paused"] != true || in["ipAllowlist"] == nil || in["allowedCountries"] == nil || in["byokMode"] != "required") {
				t.Error("workspace credential minted without its pause, billing or network controls")
			}
			if str(in, "name") != "app" && (in["workspaceId"] != testCredentialScope || in["computeAccess"] != "none") {
				t.Error("custom workspace keys must be minted in scope without compute access")
			}
		case "get_client_api_key":
			if len(in) != 1 || str(in, "keyId") == "" {
				t.Error("a key lookup takes only keyId")
			}
		}
	}
	cfg := h.config(`
resource "terraform_data" "scope" { input = "` + testCredentialScope + `" }
resource "aireserve_team" "platform" { name = "Platform" }
resource "aireserve_credential_workspace_grant" "platform" {
  workspace_id = terraform_data.scope.output
  subject_kind = "team"
  subject_id   = aireserve_team.platform.id
}
resource "aireserve_api_key" "default" { name = "app" }
resource "aireserve_api_key" "app" {
  workspace_id      = "` + testCredentialScope + `"
  name              = "App"
  paused            = true
  byok_mode         = "required"
  ip_allowlist      = ["192.0.2.0/24"]
  allowed_countries = ["US"]
}
resource "aireserve_api_key" "team" {
  workspace_id = terraform_data.scope.output
  name         = "Team"
  team_id      = aireserve_team.platform.id
  depends_on   = [aireserve_credential_workspace_grant.platform]
}
data "aireserve_api_key" "app" { id = aireserve_api_key.app.id }
data "aireserve_api_keys" "default" {
  depends_on = [aireserve_api_key.app, aireserve_api_key.team, aireserve_api_key.default]
}
data "aireserve_api_keys" "workspace" {
  workspace_id = "` + testCredentialScope + `"
  depends_on   = [aireserve_api_key.app, aireserve_api_key.team, aireserve_api_key.default]
}`)
	const app = "aireserve_api_key.app"
	const team = "aireserve_api_key.team"
	const list = "data.aireserve_api_keys.workspace"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectKnownValue(app, tfjsonpath.New("compute_access"), knownvalue.StringExact("none")),
			}}, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(app, tfjsonpath.New("id"), knownvalue.StringRegexp(credentialWorkspaceUUID)),
				statecheck.ExpectKnownValue(team, tfjsonpath.New("workspace_id"), knownvalue.StringExact(testCredentialScope)),
				statecheck.ExpectKnownValue(team, tfjsonpath.New("compute_access"), knownvalue.StringExact("none")),
				statecheck.ExpectKnownValue("data."+app, tfjsonpath.New("workspace_id"), knownvalue.StringExact(testCredentialScope)),
				statecheck.ExpectKnownValue("data."+app, tfjsonpath.New("byok_mode"), knownvalue.StringExact("required")),
				statecheck.ExpectKnownValue("data."+app, tfjsonpath.New("paused"), knownvalue.Bool(true)),
				expectSet("data."+app, "allowed_countries", "US"),
				expectSet("data."+app, "ip_allowlist", "192.0.2.0/24"),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("total_count"), knownvalue.Int64Exact(2)),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("workspace_id"), knownvalue.StringExact(testCredentialScope)),
				statecheck.ExpectKnownValue("data.aireserve_api_keys.default", tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue("data.aireserve_api_keys.default", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("workspace_id"), knownvalue.Null()),
			}},
			{Config: cfg, PlanOnly: true},
			{ResourceName: app, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key"}},
			{ResourceName: team, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key"}},
		},
	})
}

func TestWorkspaceAPIKeyReplacementNeedsKnownWorkspace(t *testing.T) {
	h := newHarness(t)
	h.fake.workspaces[testCredentialScope] = &fakeCredentialWorkspace{Name: "Production"}
	const addr = "aireserve_api_key.app"
	cfg := func(name, revision string) string {
		return h.config(`
resource "terraform_data" "scope" {
  input = "` + testCredentialScope + `"
  triggers_replace = ["` + revision + `"]
}
resource "aireserve_api_key" "app" {
  name = "` + name + `"
  workspace_id = terraform_data.scope.output
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// A first mint can wait for the dependency to supply its workspace.
			{Config: cfg("App", "1"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectUnknownValue(addr, tfjsonpath.New("workspace_id")),
			}}, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("workspace_id"), knownvalue.StringExact(testCredentialScope)),
			}},
			// Replacing the dependency makes its output unknown again. The
			// rename must not revoke the key before the scope can be verified.
			{Config: cfg("Renamed", "2"), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
			// A forced replacement has no mint-only change and this key has
			// no network lists. It still needs a known workspace before revoke.
			{PreConfig: func() { t.Setenv("TF_CLI_ARGS_plan", "-replace="+addr) },
				Config: cfg("App", "2"), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
			{Config: cfg("App", "1"), PlanOnly: true, ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
				}}},
			{PreConfig: func() {
				t.Setenv("TF_CLI_ARGS_plan", "")
				if h.fake.callCount("confirm:revoke_client_api_key") != 0 || h.fake.callCount("create_client_api_key") != 1 {
					t.Fatal("attempted to replace a key while its workspace was unknown")
				}
			}, Config: cfg("Renamed", "1"), PlanOnly: true, ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
				}}},
		},
	})
}

func TestWorkspaceAPIKeyAdoption(t *testing.T) {
	h := newHarness(t)
	const id = "12345678-0000-4000-8000-000000000001"
	workspace := testCredentialScope
	h.fake.keys[id] = &fakeKey{ID: id, Name: "Existing", WorkspaceID: &workspace, ComputeAccess: "none",
		BYOKMode: "required", IPAllowlist: []string{"192.0.2.0/24"}, AllowedCountries: []string{"GB"}}
	cfg := func(extra string) string {
		return h.config(`
import {
  to = aireserve_api_key.existing
  id = "` + id + `"
}
resource "aireserve_api_key" "existing" {
  name = "Existing"
  ` + extra + `
}`)
	}
	const scope = `workspace_id = "` + testCredentialScope + `"`
	const addr = "aireserve_api_key.existing"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(""), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
			{Config: cfg(scope), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("key"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("byok_mode"), knownvalue.StringExact("required")),
				expectSet(addr, "allowed_countries", "GB"),
			}},
			{Config: cfg(scope), PlanOnly: true},
			{Config: cfg(`workspace_id = "` + otherCredentialScope + `"`), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
			{Config: cfg(scope + "\n  category = \"new\""), PlanOnly: true, ExpectError: regexpMust("Cannot replace an imported API key")},
			{Config: cfg(scope + `
  byok_mode = "preferred"
  allowed_countries = ["CA"]`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("workspace_id"), knownvalue.StringExact(testCredentialScope)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("byok_mode"), knownvalue.StringExact("preferred")),
				expectSet(addr, "ip_allowlist", "192.0.2.0/24"), expectSet(addr, "allowed_countries", "CA"),
			}},
		},
	})
	if h.fake.callCount("create_client_api_key") != 0 || h.fake.callCount("revoke_client_api_key") != 1 ||
		h.fake.callCount("set_api_key_byok_mode") != 1 || h.fake.callCount("set_api_key_network_rules") != 1 {
		t.Error("expected only explicit BYOK/network changes and the final destroy")
	}
}

func TestWorkspaceAPIKeyValidation(t *testing.T) {
	h := newHarness(t)
	cfg := func(workspace, extra string) string {
		return h.config(`resource "aireserve_api_key" "k" {
  name = "Custom"
  workspace_id = "` + workspace + `"
  ` + extra + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("default", ""), ExpectError: regexpMust(`workspace_id[\s\S]*UUID`)},
			{Config: cfg("ABC12345-0000-4000-8000-000000000001", ""), ExpectError: regexpMust(`workspace_id[\s\S]*lowercase UUID`)},
			{Config: cfg(testCredentialScope, `compute_access = "read"`), ExpectError: regexpMust("cannot grant compute access")},
			{Config: cfg(testCredentialScope, `compute_access = "manage"`), ExpectError: regexpMust("cannot grant compute access")},
			{Config: cfg(testCredentialScope, `end_customer_id = "customer"`), ExpectError: regexpMust("cannot bind an end customer")},
			{Config: h.config(`data "aireserve_api_keys" "wrong" { workspace_id = "` + fakeDefaultCredentialScope + `" }`),
				ExpectError: regexpMust("Omit workspaceId")},
		},
	})
	if h.fake.callCount("create_client_api_key") != 0 {
		t.Error("invalid workspace permissions reached the mint operation")
	}
}
