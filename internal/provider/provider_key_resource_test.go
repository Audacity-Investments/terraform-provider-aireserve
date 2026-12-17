package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestProviderKeyLifecycle(t *testing.T) {
	h := newHarness(t)
	key := func(secret, version string) string {
		return h.config(`
resource "aireserve_provider_key" "openai" {
  model_provider = "openai"
  key_wo         = "` + secret + `"
  key_wo_version = "` + version + `"
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: key("sk-live-aaaa", "1"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_provider_key.openai", tfjsonpath.New("id"), knownvalue.StringExact("openai")),
					statecheck.ExpectKnownValue("aireserve_provider_key.openai", tfjsonpath.New("key_suffix"), knownvalue.StringExact("aaaa")),
					statecheck.ExpectKnownValue("aireserve_provider_key.openai", tfjsonpath.New("provider_name"), knownvalue.StringExact("OpenAI")),
					statecheck.ExpectKnownValue("aireserve_provider_key.openai", tfjsonpath.New("key_wo"), knownvalue.Null()),
				},
			},
			// A changed key with the same version is invisible: no set call.
			{Config: key("sk-live-bbbb", "1"), PlanOnly: true},
			{
				Config: key("sk-live-bbbb", "2"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_provider_key.openai", tfjsonpath.New("key_suffix"), knownvalue.StringExact("bbbb")),
				},
			},
			{ResourceName: "aireserve_provider_key.openai", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key_wo_version"}},
			// Drift: the key removed by hand is planned for re-application.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					delete(h.fake.org.providerKeys, "openai")
					h.fake.mu.Unlock()
				},
				Config: key("sk-live-bbbb", "2"),
			},
		},
	})
	if n := h.fake.callCount("set_provider_key"); n != 3 {
		t.Errorf("set_provider_key called %d times, want 3 (create, rotate, recreate)", n)
	}
	if n := h.fake.callCount("remove_provider_key"); n != 1 {
		t.Errorf("remove_provider_key called %d times, want 1", n)
	}
}

func TestProviderKeyReplacementRequiresDeployedInputs(t *testing.T) {
	for _, tc := range []struct {
		missing, properties, config string
	}{
		{"createOnly", `{"provider":{},"key":{}}`, ""},
		{"enabled", `{"createOnly":{}}`, "enabled = false"},
		{"workspaceId", `{"createOnly":{}}`, `workspace_id = "` + testCredentialScope + `"`},
	} {
		t.Run(tc.missing, func(t *testing.T) {
			h := newHarness(t)
			legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/admin/ops" {
					fmt.Fprintf(w, `{"ops":[
						{"id":"set_provider_key","inputSchema":{"properties":%s}},
						{"id":"get_provider_key","inputSchema":{"properties":{"workspaceId":{}}}},
						{"id":"remove_provider_key","inputSchema":{"properties":{"workspaceId":{}}}}
					]}`, tc.properties)
					return
				}
				h.fake.handle(w, r)
			}))
			defer legacy.Close()
			cfg := h.config(`resource "aireserve_provider_key" "original" {
  model_provider = "openai"
  key_wo = "fixture-1234"
  ` + tc.config + `
}`)
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: cfg},
					{Config: cfg, PlanOnly: true, PreConfig: func() {
						t.Setenv(admin.BaseURLEnv, legacy.URL)
						t.Setenv("TF_CLI_ARGS_plan", "-replace=aireserve_provider_key.original")
					}, ExpectError: regexpMust(`set_provider_key\.` + tc.missing)},
					{Config: cfg, Destroy: true, PreConfig: func() {
						t.Setenv("TF_CLI_ARGS_plan", "")
						if h.fake.callCount("confirm:remove_provider_key") != 0 {
							t.Fatal("unsupported replacement attempted removal")
						}
					}},
				},
			})
			if h.fake.callCount("set_provider_key") != 1 || h.fake.callCount("remove_provider_key") != 1 {
				t.Fatal("expected the initial key and a single explicit removal")
			}
		})
	}
}

func TestProviderKeyProvidersRequireSeparateAddresses(t *testing.T) {
	h := newHarness(t)
	h.fake.org.providerKeys["anthropic"] = "existing-cccc"
	key := func(name, provider string) string {
		return `
resource "aireserve_provider_key" "` + name + `" {
  model_provider = "` + provider + `"
  key_wo = "fixture-1234"
}`
	}
	original := key("original", "openai")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(original)},
			{Config: h.config(key("original", "anthropic")), ExpectError: regexpMust(`Immutable credential type[\s\S]*separate resource address`)},
			{Config: h.config(original + key("new", "kimi")), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("aireserve_provider_key.original", plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction("aireserve_provider_key.new", plancheck.ResourceActionCreate),
			}}},
		},
	})
	if h.fake.callCount("set_provider_key") != 2 || h.fake.callCount("remove_provider_key") != 2 ||
		h.fake.org.providerKeys["anthropic"] != "existing-cccc" {
		t.Fatal("changing model_provider must not remove the original or overwrite another key")
	}
}

func TestProviderKeyDestroyTakesNotFoundAsDone(t *testing.T) {
	h := newHarness(t)
	h.fake.org.providerKeyNF = true
	// Disappear after the destroy refresh, as the confirmed DELETE executes.
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "remove_provider_key" {
			delete(h.fake.org.providerKeys, "kimi")
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
resource "aireserve_provider_key" "k" {
  model_provider = "kimi"
  key_wo         = "kimi-key-1234"
}`)},
			{Config: h.config(`# removed`)},
		},
	})
	if h.fake.callCount("remove_provider_key") != 1 {
		t.Fatal("destroy did not attempt to remove the missing provider key")
	}
}

func TestProviderKeyCreateUsesReceiptBeforeAnyRefresh(t *testing.T) {
	for _, shape := range []string{"current", "legacy"} {
		t.Run(shape, func(t *testing.T) {
			h := newHarness(t)
			var refuseRead atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/admin/get_provider_key" && refuseRead.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if r.URL.Path == "/v1/admin/set_provider_key" && shape == "legacy" {
					rr := httptest.NewRecorder()
					h.fake.handle(rr, r)
					var out map[string]any
					_ = json.Unmarshal(rr.Body.Bytes(), &out)
					if data, ok := out["data"].(map[string]any); ok {
						// The original create-only receipt didn't include the
						// provider display name or the five policy fields.
						out["data"] = map[string]any{
							"provider": data["provider"], "workspaceId": data["workspaceId"], "replaced": data["replaced"],
							"keySuffix": data["keySuffix"], "updatedAt": data["updatedAt"],
						}
					}
					w.WriteHeader(rr.Code)
					_ = json.NewEncoder(w).Encode(out)
					return
				}
				h.fake.handle(w, r)
			}))
			defer server.Close()
			t.Setenv(admin.BaseURLEnv, server.URL)
			initial := h.config(`
resource "aireserve_provider_key" "k" {
  workspace_id   = "` + testCredentialScope + `"
  model_provider = "openai"
  key_wo = "fixture-1234"
  allowed_models = ["gpt-5.4"]
}`)
			const addr = "aireserve_provider_key.k"
			var displayName knownvalue.Check = knownvalue.StringExact("OpenAI")
			if shape == "legacy" {
				displayName = knownvalue.Null() // Only the next refresh returns this field.
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: initial, Check: func(*terraform.State) error {
						// Check runs immediately after apply, before the harness
						// refreshes for its convergence plan. Only preflight may read.
						h.fake.mu.Lock()
						defer h.fake.mu.Unlock()
						if !slices.Equal(h.fake.calls, []string{"get_provider_key", "confirm:set_provider_key", "set_provider_key"}) {
							return fmt.Errorf("expected preflight then create with no readback, got %v", h.fake.calls)
						}
						return nil
					}, ConfigStateChecks: []statecheck.StateCheck{
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("id"), knownvalue.StringExact(testCredentialScope+"/openai")),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("key_suffix"), knownvalue.StringExact("1234")),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("provider_name"), displayName),
						statecheck.ExpectKnownValue(addr, tfjsonpath.New("key_wo"), knownvalue.Null()),
						expectSet(addr, "allowed_models", "gpt-5.4"),
					}},
					{Config: initial, PreConfig: func() { refuseRead.Store(true) }, ExpectError: regexpMust(`get_provider_key failed[\s\S]*503`)},
					{Config: initial, PreConfig: func() { refuseRead.Store(false) },
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
				},
			})
			if h.fake.callCount("set_provider_key") != 1 || h.fake.callCount("remove_provider_key") != 1 {
				t.Error("the created key was replaced or orphaned")
			}
		})
	}
}

func TestProviderKeyTooShortIsTheServersRefusal(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_provider_key" "k" {
  model_provider = "anthropic"
  key_wo         = "short"
}`),
			ExpectError: regexpMust(`set_provider_key failed[\s\S]*at least 8 character`),
		}},
	})
}
