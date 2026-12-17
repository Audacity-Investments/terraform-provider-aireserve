package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestWorkspaceProviderKeySiblings(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_provider_key.app"
	const slot = testCredentialScope + "/openai"
	const sibling = otherCredentialScope + "/openai"
	const keyID = "22222222-0000-4000-8000-000000000002"
	scope := testCredentialScope
	h.fake.keys[keyID] = &fakeKey{ID: keyID, Name: "App", WorkspaceID: &scope}
	h.fake.org.providerKeys["openai"] = "default-0000"
	h.fake.org.providerKeys[sibling] = "sibling-9999"
	h.fake.onCall = func(op string, in map[string]any) {
		switch op {
		case "set_provider_key", "set_provider_key_policy", "remove_provider_key":
			if in["workspaceId"] != testCredentialScope || in["provider"] != "openai" {
				t.Errorf("%s targeted the wrong credential", op)
			}
		}
		if _, exists := h.fake.org.providerKeys[slot]; op == "set_provider_key" && !exists && in["createOnly"] != true {
			t.Error("creating or recreating the workspace key must set createOnly")
		}
	}
	cfg := func(secret, version string) string {
		return h.config(`
resource "aireserve_provider_key" "app" {
  model_provider      = "openai"
  workspace_id        = "` + testCredentialScope + `"
  key_wo              = "` + secret + `"
  key_wo_version      = "` + version + `"
  allowed_api_key_ids = ["` + keyID + `"]
  allowed_models      = ["gpt-5.4"]
  enabled             = true
}
data "aireserve_provider_key" "app" {
  model_provider = "openai"
  workspace_id   = aireserve_provider_key.app.workspace_id
  depends_on     = [aireserve_provider_key.app]
}
data "aireserve_provider_keys" "app" {
  workspace_id = "` + testCredentialScope + `"
  depends_on   = [aireserve_provider_key.app]
}
data "aireserve_provider_keys" "default" { depends_on = [aireserve_provider_key.app] }`)
	}
	first := cfg("example-1111", "1")
	rotated := cfg("example-2222", "2")
	const list = "data.aireserve_provider_keys.app"
	row := tfjsonpath.New("keys").AtSliceIndex(0)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: first, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(slot)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("key_wo"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data."+addr, tfjsonpath.New("id"), knownvalue.StringExact(slot)),
				expectSet("data."+addr, "allowed_api_key_ids", keyID),
				statecheck.ExpectKnownValue(list, tfjsonpath.New("keys"), knownvalue.ListSizeExact(1)),
				statecheck.ExpectKnownValue(list, row.AtMapKey("workspace_id"), knownvalue.StringExact(testCredentialScope)),
				statecheck.ExpectKnownValue(list, row.AtMapKey("key_suffix"), knownvalue.StringExact("1111")),
				statecheck.ExpectKnownValue("data.aireserve_provider_keys.default", tfjsonpath.New("keys"), knownvalue.ListSizeExact(1)),
				statecheck.ExpectKnownValue("data.aireserve_provider_keys.default", row.AtMapKey("key_suffix"), knownvalue.StringExact("0000")),
			}},
			{Config: first, PlanOnly: true},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key_wo_version"}},
			{Config: first, PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				h.fake.org.keyPolicies[slot]["enabled"] = false
			}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
			}}},
			{Config: rotated, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data."+addr, tfjsonpath.New("key_suffix"), knownvalue.StringExact("2222")),
				expectSet("data."+addr, "allowed_models", "gpt-5.4"),
			}},
			{Config: rotated, PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				delete(h.fake.org.providerKeys, slot)
				delete(h.fake.org.keyPolicies, slot)
			}, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate),
			}}},
		},
	})
	if h.fake.callCount("set_provider_key") != 3 || h.fake.callCount("set_provider_key_policy") != 1 || h.fake.callCount("remove_provider_key") != 1 {
		t.Error("expected create, policy repair, rotation, recreation and final removal")
	}
	if keys := h.fake.org.providerKeys; len(keys) != 2 || keys["openai"] != "default-0000" || keys[sibling] != "sibling-9999" {
		t.Error("workspace changes touched a sibling provider key")
	}
}

func TestWorkspaceProviderKeyAdoption(t *testing.T) {
	h := newHarness(t)
	const slot = testCredentialScope + "/openai"
	h.fake.org.providerKeys[slot] = "existing-1111"
	h.fake.org.keyPolicies[slot] = map[string]any{"enabled": false, "allowedModels": []string{"gpt-5.4"}}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "remove_provider_key" && (in["workspaceId"] != testCredentialScope || in["provider"] != "openai") {
			t.Error("destroy did not target the adopted workspace key")
		}
	}
	cfg := func(id, fields string) string {
		return h.config(`
import {
  to = aireserve_provider_key.app
  id = "` + id + `"
}
resource "aireserve_provider_key" "app" {
  model_provider = "openai"
  ` + fields + `
}`)
	}
	const scope = `workspace_id = "` + testCredentialScope + `"`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("default/openai", ""), PlanOnly: true, ExpectError: regexpMust("Invalid credential import ID")},
			{Config: cfg(slot+"/extra", scope), PlanOnly: true, ExpectError: regexpMust("Invalid credential import ID")},
			{Config: cfg(slot, ""), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
			{Config: cfg(slot, scope), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_provider_key.app", tfjsonpath.New("enabled"), knownvalue.Bool(false)),
				expectSet("aireserve_provider_key.app", "allowed_models", "gpt-5.4"),
			}},
			{Config: cfg(slot, scope), PlanOnly: true},
			{Config: cfg(slot, `
  key_wo = "wrong-workspace-2222"
  key_wo_version = "1"`), PlanOnly: true, ExpectError: regexpMust("Immutable credential workspace")},
		},
	})
	if h.fake.callCount("set_provider_key") != 0 || h.fake.callCount("set_provider_key_policy") != 0 {
		t.Error("adoption replaced the scoped key or changed its eligibility")
	}
	if h.fake.callCount("remove_provider_key") != 1 || len(h.fake.org.providerKeys) != 0 || len(h.fake.org.keyPolicies) != 0 {
		t.Error("expected one final removal of the adopted key and its policy")
	}
}

func TestWorkspaceProviderKeyRejectsCrossWorkspaceEligibility(t *testing.T) {
	h := newHarness(t)
	const defaultKey = "11111111-0000-4000-8000-000000000001"
	h.fake.keys[defaultKey] = &fakeKey{ID: defaultKey, Name: "Default"}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "set_provider_key" {
			ids, _ := strs(in, "allowedApiKeyIds")
			if in["workspaceId"] != testCredentialScope || in["provider"] != "openai" || len(ids) != 1 || ids[0] != defaultKey {
				t.Error("expected the scoped key request to include the default workspace's API key ID")
			}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`resource "aireserve_provider_key" "app" {
  model_provider      = "openai"
  workspace_id        = "` + testCredentialScope + `"
  key_wo              = "example-1234"
  allowed_api_key_ids = ["` + defaultKey + `"]
}`), ExpectError: regexpMust(`Allowed API keys must belong`),
		}},
	})
	if h.fake.callCount("set_provider_key") != 1 || h.fake.callCount("set_provider_key_policy") != 0 || h.fake.callCount("remove_provider_key") != 0 {
		t.Error("expected a single refused create with no follow-up writes")
	}
	if len(h.fake.org.providerKeys) != 0 || len(h.fake.org.keyPolicies) != 0 {
		t.Error("invalid eligibility left a credential or policy behind")
	}
}
