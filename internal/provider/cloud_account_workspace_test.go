package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestWorkspaceCloudAccountSiblings(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_cloud_account.app"
	const slot = testCredentialScope + "/bedrock"
	const sibling = otherCredentialScope + "/bedrock"
	h.fake.org.cloudAccounts["bedrock"] = &fakeCloudAccount{AuthKind: "api-key", Secret: "default-0000"}
	h.fake.org.cloudAccounts[sibling] = &fakeCloudAccount{AuthKind: "api-key", Secret: "sibling-9999"}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "connect_cloud_account" || op == "disconnect_cloud_account" {
			if in["workspaceId"] != testCredentialScope || in["platform"] != "bedrock" {
				t.Errorf("%s targeted the wrong account", op)
			}
		}
		if op == "connect_cloud_account" && h.fake.org.cloudAccounts[slot] == nil && in["createOnly"] != true {
			t.Error("creating or recreating the workspace account must set createOnly")
		}
	}
	cfg := func(region, version string) string {
		return h.config(`
resource "aireserve_cloud_account" "app" {
  workspace_id      = "` + testCredentialScope + `"
  platform          = "bedrock"
  auth_kind         = "api-key"
  region            = "` + region + `"
  secret_wo         = "example-` + version + `"
  secret_wo_version = "` + version + `"
}
data "aireserve_cloud_account" "app" {
  workspace_id = aireserve_cloud_account.app.workspace_id
  platform     = "bedrock"
  depends_on   = [aireserve_cloud_account.app]
}
data "aireserve_cloud_accounts" "app" {
  workspace_id = "` + testCredentialScope + `"
  depends_on   = [aireserve_cloud_account.app]
}
data "aireserve_cloud_accounts" "default" { depends_on = [aireserve_cloud_account.app] }`)
	}
	first, rotated := cfg("us-east-1", "1111"), cfg("eu-west-1", "2222")
	row := tfjsonpath.New("accounts").AtSliceIndex(0)
	const list = "data.aireserve_cloud_accounts.app"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: first, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(slot)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("secret_wo"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data."+addr, tfjsonpath.New("id"), knownvalue.StringExact(slot)),
				statecheck.ExpectKnownValue("data."+addr, tfjsonpath.New("secret_suffix"), knownvalue.StringExact("1111")),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("accounts"), knownvalue.ListSizeExact(1)),
				statecheck.ExpectKnownValue(list, row.AtMapKey("workspace_id"), knownvalue.StringExact(testCredentialScope)),
				statecheck.ExpectKnownValue("data.aireserve_cloud_accounts.default", tfjsonpath.New("accounts"), knownvalue.ListSizeExact(1)),
				statecheck.ExpectKnownValue("data.aireserve_cloud_accounts.default", row.AtMapKey("workspace_id"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data.aireserve_cloud_accounts.default", row.AtMapKey("secret_suffix"), knownvalue.StringExact("0000")),
			}},
			{Config: first, PlanOnly: true},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"region", "secret_wo_version"}},
			{Config: cfg("eu-west-1", "1111"), PlanOnly: true, ExpectError: regexpMust("New credential version required")},
			{Config: rotated, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data."+addr, tfjsonpath.New("region"), knownvalue.StringExact("eu-west-1")),
				statecheck.ExpectKnownValue(list, row.AtMapKey("secret_suffix"), knownvalue.StringExact("2222")),
			}},
			{Config: rotated, PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				delete(h.fake.org.cloudAccounts, slot)
			}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate),
			}}},
		},
	})
	if h.fake.callCount("connect_cloud_account") != 3 || h.fake.callCount("disconnect_cloud_account") != 1 {
		t.Error("expected only create, reconnect, recreation and final removal")
	}
	if accounts := h.fake.org.cloudAccounts; len(accounts) != 2 || accounts["bedrock"] == nil || accounts[sibling] == nil ||
		accounts["bedrock"].Secret != "default-0000" || accounts[sibling].Secret != "sibling-9999" {
		t.Error("workspace changes touched a sibling cloud account")
	}
}

func TestWorkspaceCloudAccountAdoption(t *testing.T) {
	h := newHarness(t)
	const slot = testCredentialScope + "/bedrock"
	h.fake.org.cloudAccounts[slot] = &fakeCloudAccount{AuthKind: "api-key", Secret: "existing-1111"}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "disconnect_cloud_account" && (in["workspaceId"] != testCredentialScope || in["platform"] != "bedrock") {
			t.Error("destroy did not target the adopted workspace account")
		}
	}
	cfg := func(id, fields string) string {
		return h.config(`
import {
  to = aireserve_cloud_account.app
  id = "` + id + `"
}
resource "aireserve_cloud_account" "app" {
  platform  = "bedrock"
  auth_kind = "api-key"
  ` + fields + `
}`)
	}
	const scope = `workspace_id = "` + testCredentialScope + `"`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(testCredentialScope+"/openai", scope), PlanOnly: true, ExpectError: regexpMust("Invalid credential import ID")},
			{Config: cfg(fakeDefaultCredentialScope+"/bedrock", ""), PlanOnly: true, ExpectError: regexpMust("Omit workspaceId")},
			{Config: cfg(slot, ""), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
			{Config: cfg(slot, scope), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_cloud_account.app", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("1111")),
			}},
			{Config: cfg(slot, scope), PlanOnly: true},
			{Config: cfg(slot, `
  region = "us-east-1"
  secret_wo = "wrong-workspace-2222"
  secret_wo_version = "1"`), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
		},
	})
	if h.fake.callCount("connect_cloud_account") != 0 || h.fake.callCount("disconnect_cloud_account") != 1 || len(h.fake.org.cloudAccounts) != 0 {
		t.Error("expected adoption with no reconnect and only the final destroy")
	}
}

func TestWorkspaceCloudAccountDefersUnknownIdentity(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_cloud_account.app"
	cfg := func(trigger, workspace, platform, version string) string {
		return h.config(`
resource "terraform_data" "identity" {
  input            = { workspace_id = "` + workspace + `", platform = "` + platform + `" }
  triggers_replace = "` + trigger + `"
}
resource "aireserve_cloud_account" "app" {
  workspace_id      = terraform_data.identity.output.workspace_id
  platform          = terraform_data.identity.output.platform
  auth_kind         = "api-key"
  region            = "us-east-1"
  secret_wo         = "test-secret-` + version + `"
  secret_wo_version = "` + version + `"
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("1", testCredentialScope, "bedrock", "1111")},
			// Replacing the dependency makes both identifiers unknown, not different.
			{Config: cfg("2", testCredentialScope, "bedrock", "1111"), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("workspace_id")),
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("platform")),
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				},
			}},
			// Re-check the resolved values before any rotation can target another slot.
			{Config: cfg("3", otherCredentialScope, "bedrock", "2222"),
				ExpectError: regexpMust(`Error running apply[\s\S]*Immutable credential workspace`)},
			{Config: cfg("4", testCredentialScope, "azure-foundry", "2222"),
				ExpectError: regexpMust(`Error running apply[\s\S]*Immutable credential type`)},
			{Config: cfg("5", testCredentialScope, "bedrock", "1111"), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(testCredentialScope+"/bedrock")),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("secret_suffix"), knownvalue.StringExact("1111")),
			}},
		},
	})
	if h.fake.callCount("connect_cloud_account") != 1 || h.fake.callCount("disconnect_cloud_account") != 1 {
		t.Error("an unresolved identity must not rotate, move or replace a credential")
	}
}

func TestWorkspaceCloudAccountRejectsMismatchedConnection(t *testing.T) {
	for _, tc := range []struct {
		field string
		alter func(map[string]any)
		want  string
	}{
		{"workspace", func(in map[string]any) { delete(in, "workspaceId") }, "different credential or workspace"},
		{"platform", func(in map[string]any) {
			in["platform"], in["host"] = "azure-foundry", "acme.openai.azure.com"
		}, "different credential or workspace"},
		{"auth kind", func(in map[string]any) {
			in["authKind"], in["accessKeyId"] = "access-key", "AKIAEXAMPLE"
		}, "Unexpected cloud account authentication"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			h := newHarness(t)
			h.fake.onCall = func(op string, in map[string]any) {
				if op == "connect_cloud_account" {
					tc.alter(in)
				}
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{{
					Config: h.config(`resource "aireserve_cloud_account" "app" {
  workspace_id = "` + testCredentialScope + `"
  platform     = "bedrock"
  auth_kind    = "api-key"
  region       = "us-east-1"
  secret_wo    = "test-value-1234"
}`), ExpectError: regexpMust(tc.want),
				}},
			})
			if h.fake.callCount("disconnect_cloud_account") != 0 {
				t.Error("Terraform claimed a different account")
			}
		})
	}
}

// Even if an operation advertises workspaceId but responds with default
// metadata, the provider must not present those credentials as scoped.
func TestWorkspaceCredentialRejectsUnscopedResponses(t *testing.T) {
	h := newHarness(t)
	h.fake.keys["one"] = &fakeKey{ID: "one", Name: "Default"}
	h.fake.org.providerKeys["openai"] = "default-1234"
	h.fake.org.cloudAccounts["bedrock"] = &fakeCloudAccount{AuthKind: "api-key", Secret: "default-1234"}
	h.fake.onCall = func(_ string, in map[string]any) { delete(in, "workspaceId") }
	var steps []resource.TestStep
	for _, lookup := range []struct{ name, field string }{
		{"api_keys", ""}, {"provider_keys", ""}, {"cloud_accounts", ""},
		{"provider_key", `model_provider = "openai"`}, {"cloud_account", `platform = "bedrock"`},
	} {
		steps = append(steps, resource.TestStep{
			Config: h.config(`data "aireserve_` + lookup.name + `" "bad" {
  workspace_id = "` + testCredentialScope + `"
  ` + lookup.field + `
}`), PlanOnly: true, ExpectError: regexpMust("different credential or workspace"),
		})
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: h.factories, Steps: steps})
}
