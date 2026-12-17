package provider

import (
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

func TestCredentialWriteSurvivesFirstRefreshFailure(t *testing.T) {
	const workspace = "aireserve_credential_workspace.prod"
	const account = "aireserve_cloud_account.prod"
	const production = `resource "aireserve_credential_workspace" "prod" { name = "Production" }`
	workspaceChecks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(workspace, tfjsonpath.New("id"), knownvalue.StringExact("00000001-0000-4000-8000-000000000000")),
		statecheck.ExpectKnownValue(workspace, tfjsonpath.New("name"), knownvalue.StringExact("Production")),
	}
	for _, tc := range []struct {
		write, get, destroy string
		initial, config     string
		checks              []statecheck.StateCheck
	}{
		{
			write: "create_credential_workspace", get: "get_credential_workspace", destroy: "delete_credential_workspace",
			config: production, checks: workspaceChecks,
		},
		{
			write: "rename_credential_workspace", get: "get_credential_workspace", destroy: "delete_credential_workspace",
			initial: `resource "aireserve_credential_workspace" "prod" { name = "Staging" }`,
			config:  production, checks: workspaceChecks,
		},
		{
			write: "connect_cloud_account", get: "get_cloud_account", destroy: "disconnect_cloud_account",
			config: `resource "aireserve_cloud_account" "prod" {
  workspace_id      = "` + testCredentialScope + `"
  platform          = "bedrock"
  auth_kind         = "api-key"
  region            = "us-east-1"
  secret_wo         = "unconfirmable-1234"
  secret_wo_version = "1"
}`,
			checks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(account, tfjsonpath.New("id"), knownvalue.StringExact(testCredentialScope+"/bedrock")),
				statecheck.ExpectKnownValue(account, tfjsonpath.New("stored_host"), knownvalue.StringExact("bedrock-runtime.us-east-1.amazonaws.com")),
				statecheck.ExpectKnownValue(account, tfjsonpath.New("verified"), knownvalue.Bool(false)),
				statecheck.ExpectKnownValue(account, tfjsonpath.New("secret_suffix"), knownvalue.StringExact("1234")),
				statecheck.ExpectKnownValue(account, tfjsonpath.New("secret_wo"), knownvalue.Null()),
				statecheck.ExpectKnownValue(account, tfjsonpath.New("secret_wo_version"), knownvalue.StringExact("1")),
			},
		},
	} {
		t.Run(tc.write, func(t *testing.T) {
			h := newHarness(t)
			var failed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/admin/"+tc.get && h.fake.callCount(tc.write) > 0 && !failed.Swap(true) {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				h.fake.handle(w, r)
			}))
			defer server.Close()
			t.Setenv(admin.BaseURLEnv, server.URL)
			cfg := h.config(tc.config)
			var steps []resource.TestStep
			if tc.initial != "" {
				steps = append(steps, resource.TestStep{Config: h.config(tc.initial)})
			}
			// The CLI must succeed at apply and fail only on its subsequent refresh.
			steps = append(steps,
				resource.TestStep{Config: cfg, ConfigStateChecks: tc.checks, ExpectError: regexpMust(`post-apply refresh plan[\s\S]*` + tc.get + ` failed[\s\S]*HTTP 503`)},
				resource.TestStep{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			)
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: h.factories, Steps: steps})
			if h.fake.callCount(tc.write) != 1 || h.fake.callCount(tc.destroy) != 1 {
				t.Errorf("expected only one %s and one final destroy", tc.write)
			}
		})
	}
}

func TestCredentialAdoptionThenRotation(t *testing.T) {
	h := newHarness(t)
	h.fake.org.providerKeys["openai"] = "existing-upstream-1234"
	region := "us-east-1"
	h.fake.org.cloudAccounts["bedrock"] = &fakeCloudAccount{
		AuthKind: "api-key", Region: &region, Host: "bedrock-runtime.us-east-1.amazonaws.com", Secret: "existing-cloud-5678",
	}
	adopt := h.config(`
import {
  to = aireserve_provider_key.existing
  id = "openai"
}
import {
  to = aireserve_cloud_account.existing
  id = "bedrock"
}
resource "aireserve_provider_key" "existing" { model_provider = "openai" }
resource "aireserve_cloud_account" "existing" {
  platform = "bedrock"
  auth_kind = "api-key"
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: adopt, ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_provider_key.existing", tfjsonpath.New("key_suffix"), knownvalue.StringExact("1234")),
				statecheck.ExpectKnownValue("aireserve_cloud_account.existing", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("5678")),
			}},
			{Config: adopt, PlanOnly: true},
			{Config: h.config(`
resource "aireserve_provider_key" "existing" {
  model_provider = "openai"
  key_wo = "replacement-key-abcd"
  key_wo_version = "1"
}
resource "aireserve_cloud_account" "existing" {
  platform = "bedrock"
  auth_kind = "access-key"
  access_key_id = "AKIAEXAMPLE"
  region = "eu-west-1"
  secret_wo = "replacement-secret-efgh"
  secret_wo_version = "1"
}`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_provider_key.existing", tfjsonpath.New("key_suffix"), knownvalue.StringExact("abcd")),
				statecheck.ExpectKnownValue("aireserve_cloud_account.existing", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("efgh")),
			}},
		},
	})
	for _, op := range []string{"set_provider_key", "connect_cloud_account", "disconnect_cloud_account", "remove_provider_key"} {
		if n := h.fake.callCount(op); n != 1 {
			t.Errorf("%s called %d times, want one rotation and one final removal per credential", op, n)
		}
	}
}

func TestCredentialCreateRefusesExistingSingleton(t *testing.T) {
	h := newHarness(t)
	h.fake.org.providerKeys["openai"] = "existing-upstream-1234"
	h.fake.org.cloudAccounts["bedrock"] = &fakeCloudAccount{AuthKind: "api-key", Secret: "existing-cloud-5678"}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_provider_key" "x" {
  model_provider = "openai"
  key_wo = "replacement-key-abcd"
}`), ExpectError: regexpMust("Provider key already exists")},
			{Config: h.config(`resource "aireserve_cloud_account" "x" {
  platform = "bedrock"
  auth_kind = "api-key"
  region = "eu-west-1"
  secret_wo = "replacement-secret-efgh"
}`), ExpectError: regexpMust("Cloud account already exists")},
		},
	})
	for _, op := range []string{"set_provider_key", "connect_cloud_account", "disconnect_cloud_account", "remove_provider_key"} {
		if n := h.fake.callCount(op); n != 0 {
			t.Errorf("unexpected credential write: %s called %d times", op, n)
		}
	}
}
