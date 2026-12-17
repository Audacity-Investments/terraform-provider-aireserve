package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestAPIKeyMintWithNetworkAndPause(t *testing.T) {
	h := newHarness(t)
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "create_client_api_key" || op == "create_team_api_key" {
			if in["paused"] != true || in["ipAllowlist"] == nil || in["allowedCountries"] == nil {
				t.Errorf("%s did not include all three controls", op)
			}
		}
	}
	const controls = `
  paused            = true
  ip_allowlist      = ["192.0.2.1"]
  allowed_countries = ["CA"]`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "data" { name = "Data" }
resource "aireserve_api_key" "team" {
  name    = "Data CI"
  team_id = aireserve_team.data.id` + controls + `
}
resource "aireserve_api_key" "org" {
  name = "Org CI"` + controls + `
}`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_api_key.team", tfjsonpath.New("paused"), knownvalue.Bool(true)),
				expectSet("aireserve_api_key.team", "ip_allowlist", "192.0.2.1"),
				expectSet("aireserve_api_key.team", "allowed_countries", "CA"),
				statecheck.ExpectKnownValue("aireserve_api_key.org", tfjsonpath.New("paused"), knownvalue.Bool(true)),
				expectSet("aireserve_api_key.org", "ip_allowlist", "192.0.2.1"),
				expectSet("aireserve_api_key.org", "allowed_countries", "CA"),
			},
		}},
	})
	if h.fake.callCount("set_api_key_paused") != 0 || h.fake.callCount("set_api_key_network_rules") != 0 {
		t.Fatal("mint must not depend on follow-up writes to restrict a key")
	}
}

func TestAPIKeyMintRequiresDeployedControls(t *testing.T) {
	var gets, writes atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/admin/ops" {
			gets.Add(1)
			if r.Header.Get("Authorization") != "Bearer example" {
				t.Error("catalog must use the configured principal")
			}
			_, _ = w.Write([]byte(`{"ops":[
				{"id":"create_client_api_key","inputSchema":{"properties":{"name":{}}}},
				{"id":"create_team_api_key","inputSchema":{"properties":{"name":{},"teamId":{}}}}
			]}`))
			return
		}
		writes.Add(1)
		_, _ = w.Write([]byte(`{"status":"executed","ok":true}`))
	}))
	defer api.Close()
	client := admin.New(api.URL, "example")
	ctx := context.Background()
	var diags diag.Diagnostics
	if _, ok := call(ctx, client, "create_client_api_key", map[string]any{"name": "plain"}, nil, &diags); !ok || gets.Load() != 0 {
		t.Fatalf("a plain mint should not need the catalog: %v", diags)
	}
	for _, op := range []string{"create_client_api_key", "create_team_api_key"} {
		for field, value := range map[string]any{"paused": true, "ipAllowlist": []string{}, "allowedCountries": []string{"CA"}, "byokMode": "required"} {
			var diags diag.Diagnostics
			if _, ok := call(ctx, client, op, map[string]any{field: value}, nil, &diags); ok || !diags.HasError() || !strings.Contains(diags[0].Detail(), op+"."+field) {
				t.Errorf("expected refusal for %s.%s, got %v", op, field, diags)
			}
		}
	}
	if gets.Load() != 1 || writes.Load() != 1 {
		t.Fatalf("expected one catalog read and only the plain mint, got %d reads and %d writes", gets.Load(), writes.Load())
	}
}

func TestAPIKeyReplacementRequiresMintSupport(t *testing.T) {
	h := newHarness(t)
	h.fake.workspaces[testCredentialScope] = &fakeCredentialWorkspace{Name: "Production"}
	// An older deployment can still update an existing key, but advertises
	// different mint capabilities for client and team keys.
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/admin/ops" {
			_, _ = w.Write([]byte(`{"ops":[
				{"id":"create_client_api_key","inputSchema":{"properties":{"name":{},"allowedCountries":{}}}},
				{"id":"create_team_api_key","inputSchema":{"properties":{"name":{},"teamId":{},"paused":{}}}}
			]}`))
			return
		}
		h.fake.handle(w, r)
	}))
	defer legacy.Close()
	cfg := func(name, controls, scopedName string) string {
		return h.config(`
resource "aireserve_team" "data" { name = "Data" }
resource "aireserve_api_key" "ci" {
  name = "` + name + `"
  ` + controls + `
}
resource "aireserve_api_key" "scoped" {
  name = "` + scopedName + `"
  workspace_id = "` + testCredentialScope + `"
}`)
	}
	const refs = `
resource "terraform_data" "team" { input = aireserve_team.data.id }
resource "terraform_data" "countries" { input = ["CA"] }
resource "terraform_data" "pause" { input = true }`
	paused := cfg("CI", "paused = true", "Service")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("CI", "", "Service")},
			{PreConfig: func() { t.Setenv(admin.BaseURLEnv, legacy.URL) },
				Config: cfg("CI v2", "paused = true", "Service"), ExpectError: regexpMust(`create_client_api_key\.paused`)},
			{Config: cfg("CI v2", `ip_allowlist = []`, "Service"), PlanOnly: true, ExpectError: regexpMust(`create_client_api_key\.ipAllowlist`)},
			{Config: cfg("CI v2", `byok_mode = "required"`, "Service"), PlanOnly: true, ExpectError: regexpMust(`create_client_api_key\.byokMode`)},
			{Config: cfg("CI", "", "Service v2"), PlanOnly: true, ExpectError: regexpMust(`create_client_api_key\.workspaceId`)},
			{Config: cfg("CI", `team_id = aireserve_team.data.id
  allowed_countries = ["CA"]`, "Service"), PlanOnly: true, ExpectError: regexpMust(`create_team_api_key\.allowedCountries`)},
			// A replacement cannot wait for network values to become known.
			{Config: cfg("CI", `team_id = terraform_data.team.output
  allowed_countries = terraform_data.countries.output`, "Service") + refs, PlanOnly: true, ExpectError: regexpMust("Unknown replacement network restriction")},
			// An unresolved team ID could still be null. Check both mint
			// operations, including for a first mint with unresolved countries.
			{Config: cfg("CI", `team_id = terraform_data.team.output
  allowed_countries = ["CA"]`, "Service") + refs, PlanOnly: true, ExpectError: regexpMust(`create_team_api_key\.allowedCountries`)},
			{Config: cfg("CI", "", "Service") + refs + `
resource "aireserve_api_key" "first" {
  name = "First"
  team_id = terraform_data.team.output
  allowed_countries = terraform_data.countries.output
}`, PlanOnly: true, ExpectError: regexpMust(`create_team_api_key\.allowedCountries`)},
			{Config: cfg("CI", `team_id = terraform_data.team.output
  paused = terraform_data.pause.output`, "Service") + refs, PlanOnly: true, ExpectError: regexpMust(`create_client_api_key\.paused`)},
			// The pause setter still works; even a forced re-mint must not
			// depend on the setter to pause the replacement.
			{Config: paused},
			{PreConfig: func() { t.Setenv("TF_CLI_ARGS_plan", "-replace=aireserve_api_key.ci") },
				Config: paused, PlanOnly: true, ExpectError: regexpMust(`create_client_api_key\.paused`)},
			{PreConfig: func() {
				t.Setenv("TF_CLI_ARGS_plan", "")
				if h.fake.callCount("confirm:revoke_client_api_key") != 0 || h.fake.callCount("revoke_client_api_key") != 0 {
					t.Fatal("attempted to revoke a key before verifying its replacement")
				}
			}, Config: paused, PlanOnly: true},
		},
	})
	if h.fake.callCount("create_client_api_key") != 2 || h.fake.callCount("create_team_api_key") != 0 || h.fake.callCount("set_api_key_paused") != 1 {
		t.Fatal("expected only the two initial keys and the in-place pause")
	}
}
