package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestCloudAccountLifecycle(t *testing.T) {
	h := newHarness(t)
	account := func(region, secret, version string) string {
		return h.config(`
resource "aireserve_cloud_account" "aws" {
  platform          = "bedrock"
  auth_kind         = "access-key"
  region            = "` + region + `"
  access_key_id     = "AKIAEXAMPLE"
  secret_wo         = "` + secret + `"
  secret_wo_version = "` + version + `"
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: account("us-east-1", "aws-secret-aaaa", "1"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("id"), knownvalue.StringExact("bedrock")),
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("stored_host"), knownvalue.StringExact("bedrock-runtime.us-east-1.amazonaws.com")),
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("aaaa")),
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("verified"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("secret_wo"), knownvalue.Null()),
				},
			},
			{Config: account("us-east-1", "aws-secret-bbbb", "1"), PlanOnly: true},
			// An identifier alone must not silently resend a write-only credential.
			{Config: account("eu-west-1", "aws-secret-bbbb", "1"), ExpectError: regexpMust("New credential version required")},
			{
				Config: account("eu-west-1", "aws-secret-bbbb", "2"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("stored_host"), knownvalue.StringExact("bedrock-runtime.eu-west-1.amazonaws.com")),
					statecheck.ExpectKnownValue("aireserve_cloud_account.aws", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("bbbb")),
				},
			},
			{
				ResourceName: "aireserve_cloud_account.aws", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"secret_wo_version", "region", "access_key_id"},
			},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					delete(h.fake.org.cloudAccounts, "bedrock")
					h.fake.mu.Unlock()
				},
				Config: account("eu-west-1", "aws-secret-bbbb", "2"),
			},
		},
	})
	if n := h.fake.callCount("connect_cloud_account"); n != 3 {
		t.Errorf("connect_cloud_account called %d times, want 3 (create, region change, recreate)", n)
	}
	if n := h.fake.callCount("disconnect_cloud_account"); n != 1 {
		t.Errorf("disconnect_cloud_account called %d times, want 1", n)
	}
}

func TestCloudAccountForcedReplacementRequiresCreateOnly(t *testing.T) {
	h := newHarness(t)
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/admin/ops" {
			_, _ = w.Write([]byte(`{"ops":[
				{"id":"connect_cloud_account","inputSchema":{"properties":{"platform":{},"authKind":{},"secret":{},"region":{}}}}
			]}`))
			return
		}
		h.fake.handle(w, r)
	}))
	defer legacy.Close()
	cfg := h.config(`resource "aireserve_cloud_account" "aws" {
  platform  = "bedrock"
  auth_kind = "api-key"
  region    = "us-east-1"
  secret_wo = "test-value-1234"
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{Config: cfg, PreConfig: func() {
				t.Setenv(admin.BaseURLEnv, legacy.URL)
				t.Setenv("TF_CLI_ARGS_plan", "-replace=aireserve_cloud_account.aws")
			}, ExpectError: regexpMust(`pre-apply plan[\s\S]*connect_cloud_account\.createOnly`)},
			// A plain destroy does not need permission to reconnect.
			{Config: cfg, Destroy: true, PreConfig: func() {
				t.Setenv("TF_CLI_ARGS_plan", "")
				if h.fake.callCount("confirm:disconnect_cloud_account") != 0 || h.fake.callCount("disconnect_cloud_account") != 0 {
					t.Fatal("attempted to disconnect the account before verifying replacement support")
				}
			}},
		},
	})
	if h.fake.callCount("connect_cloud_account") != 1 || h.fake.callCount("disconnect_cloud_account") != 1 {
		t.Fatal("expected only the initial connection and explicit destroy")
	}
}

func TestCloudAccountPlatformsRequireSeparateAddresses(t *testing.T) {
	h := newHarness(t)
	const vertex = `
resource "aireserve_cloud_account" "gcp" {
  platform  = "vertex"
  auth_kind = "service-account"
  location  = "us-central1"
  secret_wo = "unconfirmable-json-key-file"
}`
	azure := func(name string) string {
		return `
resource "aireserve_cloud_account" "` + name + `" {
  platform  = "azure-foundry"
  auth_kind = "api-key"
  host      = "https://acme.openai.azure.com/"
  secret_wo = "azure-key-9876"
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(vertex + `
data "aireserve_cloud_accounts" "all" { depends_on = [aireserve_cloud_account.gcp] }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_cloud_account.gcp", tfjsonpath.New("verified"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_cloud_account.gcp", tfjsonpath.New("project_id"), knownvalue.StringExact("proj-1")),
					statecheck.ExpectKnownValue("data.aireserve_cloud_accounts.all", tfjsonpath.New("accounts").AtSliceIndex(0).AtMapKey("platform"), knownvalue.StringExact("vertex")),
				},
			},
			{
				Config: h.config(vertex + azure("azure")),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_cloud_account.gcp", tfjsonpath.New("id"), knownvalue.StringExact("vertex")),
					statecheck.ExpectKnownValue("aireserve_cloud_account.azure", tfjsonpath.New("stored_host"), knownvalue.StringExact("acme.openai.azure.com")),
				},
			},
			// A replacement would disconnect Vertex before finding the occupied Azure slot.
			{Config: h.config(azure("gcp") + azure("azure")), PlanOnly: true,
				ExpectError: regexpMust(`Immutable credential type[\s\S]*separate resource address`)},
			{Config: h.config(vertex + azure("azure")), PlanOnly: true},
		},
	})
	if h.fake.callCount("connect_cloud_account") != 2 || h.fake.callCount("disconnect_cloud_account") != 2 {
		t.Error("expected only the two creations and final destroys")
	}
}

func TestCloudAccountMissingFieldIsTheServersRefusal(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_cloud_account" "aws" {
  platform  = "bedrock"
  auth_kind = "api-key"
  secret_wo = "bedrock-api-key"
}`),
			ExpectError: regexpMust(`connect_cloud_account failed[\s\S]*needs region[\s\S]*invalid_input`),
		}},
	})
}
