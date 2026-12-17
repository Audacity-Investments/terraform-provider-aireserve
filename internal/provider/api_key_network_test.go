package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func expectSet(address, field string, values ...string) statecheck.StateCheck {
	checks := make([]knownvalue.Check, 0, len(values))
	for _, value := range values {
		checks = append(checks, knownvalue.StringExact(value))
	}
	return statecheck.ExpectKnownValue(address, tfjsonpath.New(field), knownvalue.SetExact(checks))
}

func TestAPIKeyNetworkRules(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_api_key.ci"
	cfg := func(extra string) string {
		return h.config(`
resource "aireserve_api_key" "ci" {
  name = "CI"
  ` + extra + `
}
data "aireserve_api_key" "ci" {
  id = aireserve_api_key.ci.id
  depends_on = [aireserve_api_key.ci]
}`)
	}
	managed := cfg(`
  ip_allowlist = ["203.0.113.4/24", "203.0.113.2/24", "2001:db8::1"]
  allowed_countries = ["ca", "US"]`)
	var writes []map[string]any
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "create_client_api_key" && (in["ipAllowlist"] == nil || in["allowedCountries"] == nil) {
			t.Error("key minted without its network rules")
		}
		if op == "set_api_key_network_rules" {
			writes = append(writes, in)
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: managed, ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "ip_allowlist", "203.0.113.4/24", "203.0.113.2/24", "2001:db8::1"),
				expectSet("data."+addr, "ip_allowlist", "203.0.113.0/24", "2001:db8::1/128"),
				expectSet("data."+addr, "allowed_countries", "CA", "US"),
			}},
			{Config: managed, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			// Removing declarations preserves both lists, even when a
			// non-network field changes.
			{Config: cfg("paused = true"), ConfigStateChecks: []statecheck.StateCheck{
				expectSet("data."+addr, "ip_allowlist", "203.0.113.0/24", "2001:db8::1/128"),
				expectSet("data."+addr, "allowed_countries", "CA", "US"),
			}},
			{Config: cfg(`category = "v2"`), ExpectError: regexpMust("Replacement would drop a network restriction")},
			{Config: cfg(`allowed_countries = ["CA"]`), ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
			}},
			// Repair drift on the managed list and leave the other as it is.
			{PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				for _, k := range h.fake.keys {
					k.IPAllowlist, k.AllowedCountries = []string{"192.0.2.0/24"}, nil
				}
			}, Config: cfg(`allowed_countries = ["CA"]`), ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "allowed_countries", "CA"),
				expectSet(addr, "ip_allowlist", "192.0.2.0/24"),
			}},
			{Config: cfg("ip_allowlist = []"), ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "ip_allowlist"),
				expectSet(addr, "allowed_countries", "CA"),
			}},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key"}},
		},
	})
	if len(writes) != 3 || len(writes[0]) != 2 || len(writes[1]) != 2 || len(writes[2]) != 2 {
		t.Fatalf("expected two country-only updates and one explicit IP clear, got %v", writes)
	}
	if entries, ok := strs(writes[2], "ipAllowlist"); !ok || len(entries) != 0 {
		t.Fatalf("explicit clear did not send []: %v", writes[2])
	}
}

func TestAPIKeyNetworkClearRequiresAcknowledgement(t *testing.T) {
	for _, tc := range []struct {
		name, countries, omit string
		wantResumes           int
	}{
		{"missing IP list", "[]", "ipAllowlist", 0},
		{"missing country list", "[]", "allowedCountries", 0},
		{"explicit null and empty array", "[]", "", 1},
		{"unrequested country list", `["CA"]`, "allowedCountries", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/admin/set_api_key_network_rules" {
					h.fake.handle(w, r)
					return
				}
				// Apply the write normally, changing only the acknowledgement.
				rr := httptest.NewRecorder()
				h.fake.handle(rr, r)
				var out map[string]any
				if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
					t.Error(err)
					return
				}
				if data, ok := out["data"].(map[string]any); ok {
					if data["allowedCountries"] == nil {
						data["allowedCountries"] = []string{}
					}
					delete(data, tc.omit)
				}
				w.WriteHeader(rr.Code)
				_ = json.NewEncoder(w).Encode(out)
			}))
			defer server.Close()
			t.Setenv(admin.BaseURLEnv, server.URL)
			clear := resource.TestStep{Config: h.config(`resource "aireserve_api_key" "ci" {
  name = "CI"
  paused = false
  ip_allowlist = []
  allowed_countries = ` + tc.countries + `
}`)}
			if tc.wantResumes == 0 {
				clear.ExpectError = regexpMust("Network rules did not take effect")
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: h.config(`resource "aireserve_api_key" "ci" {
  name = "CI"
  paused = true
  ip_allowlist = ["192.0.2.1"]
  allowed_countries = ["CA"]
}`)},
					clear,
				},
			})
			if h.fake.callCount("set_api_key_network_rules") != 1 || h.fake.callCount("set_api_key_paused") != tc.wantResumes {
				t.Fatalf("expected one network write and %d resumes", tc.wantResumes)
			}
		})
	}
}

func TestAPIKeyForcedReplacementRequiresNetworkDeclarations(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_api_key.ci"
	cfg := func(rules string) string {
		return h.config(`resource "aireserve_api_key" "ci" {
  name = "CI"
  ` + rules + `
}`)
	}
	const ip = `ip_allowlist = ["192.0.2.0/24"]`
	const countries = `allowed_countries = ["CA"]`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("")},
			// Both restrictions were applied outside Terraform. No mint-only
			// attribute changes, so RequiresReplaceIf will not be called.
			{PreConfig: func() {
				t.Setenv("TF_CLI_ARGS_plan", "-replace="+addr)
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				for _, k := range h.fake.keys {
					k.IPAllowlist = []string{"192.0.2.0/24"}
					k.AllowedCountries = []string{"CA"}
				}
			}, Config: cfg(""), ExpectError: regexpMust("Replacement would drop a network restriction")},
			{Config: cfg(ip), ExpectError: regexpMust("Declare `allowed_countries`")},
			{Config: cfg(countries), ExpectError: regexpMust("Declare `ip_allowlist`")},
			{Config: cfg(ip+`
  allowed_countries = terraform_data.omit.output ? null : ["CA"]`) + `
resource "terraform_data" "omit" { input = true }`, ExpectError: regexpMust("Unknown replacement network restriction")},
			{PreConfig: func() {
				if h.fake.callCount("confirm:revoke_client_api_key") != 0 || h.fake.callCount("create_client_api_key") != 1 {
					t.Fatal("an incomplete forced replacement attempted to revoke or mint a key")
				}
			}, Config: cfg(ip + "\n  allowed_countries = []"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
				}},
				Check: func(*terraform.State) error {
					t.Setenv("TF_CLI_ARGS_plan", "") // Do not force the post-apply convergence plan.
					return nil
				},
				ConfigStateChecks: []statecheck.StateCheck{
					expectSet(addr, "ip_allowlist", "192.0.2.0/24"),
					expectSet(addr, "allowed_countries"),
				}},
			// Only the IP restriction remains after the explicit clear.
			{PreConfig: func() { t.Setenv("TF_CLI_ARGS_plan", "-replace="+addr) },
				Config: cfg(""), PlanOnly: true, ExpectError: regexpMust("Declare `ip_allowlist`")},
			{Config: cfg(ip), PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})
	if h.fake.callCount("create_client_api_key") != 2 || h.fake.callCount("set_api_key_network_rules") != 0 {
		t.Fatal("expected just the initial mint and the explicitly restricted replacement")
	}
}

func TestAPIKeyReplacementRequiresKnownNetworkEntries(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_api_key.ci"
	cfg := func(name, revision, ips, countries string) string {
		return h.config(`
resource "terraform_data" "rules" {
  input = { ip = "192.0.2.1", country = "CA" }
  triggers_replace = "` + revision + `"
}
resource "aireserve_api_key" "ci" {
  name = "` + name + `"
  ip_allowlist = ` + ips + `
  allowed_countries = ` + countries + `
}`)
	}
	const ips = `["192.0.2.2", terraform_data.rules.output.ip]`
	const countries = `["US", terraform_data.rules.output.country]`
	unknownIP := regexpMust("Resolve `ip_allowlist`")
	unknownCountry := regexpMust("Resolve `allowed_countries`")
	force := func() { t.Setenv("TF_CLI_ARGS_plan", "-replace="+addr) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// A first mint can wait for individual entries to resolve.
			{Config: cfg("CI", "1", ips, countries), ConfigStateChecks: []statecheck.StateCheck{
				expectSet(addr, "ip_allowlist", "192.0.2.1", "192.0.2.2"),
				expectSet(addr, "allowed_countries", "CA", "US"),
			}},
			// Each set has a known entry and one that is unknown again.
			{Config: cfg("Renamed", "2", ips, "[]"), PlanOnly: true, ExpectError: unknownIP},
			{Config: cfg("Renamed", "2", "[]", countries), PlanOnly: true, ExpectError: unknownCountry},
			{PreConfig: force, Config: cfg("CI", "2", ips, "[]"), PlanOnly: true, ExpectError: unknownIP},
			{Config: cfg("CI", "2", "[]", countries), PlanOnly: true, ExpectError: unknownCountry},
			{PreConfig: func() { t.Setenv("TF_CLI_ARGS_plan", "") },
				Config: cfg("Renamed", "2", "[]", "[]"), ConfigStateChecks: []statecheck.StateCheck{
					expectSet(addr, "ip_allowlist"), expectSet(addr, "allowed_countries"),
				}},
			// An unresolved entry can also fail the mint when the old key
			// has no network restrictions to preserve.
			{Config: cfg("CI", "3", ips, "[]"), PlanOnly: true, ExpectError: unknownIP},
			{Config: cfg("CI", "3", `terraform_data.rules.output.ip == "" ? [] : ["192.0.2.1"]`, "[]"), PlanOnly: true, ExpectError: unknownIP},
			{PreConfig: force, Config: cfg("Renamed", "3", "[]", countries), PlanOnly: true, ExpectError: unknownCountry},
			{Config: cfg("Renamed", "3", "[]", `terraform_data.rules.output.country == "" ? [] : ["CA"]`), PlanOnly: true, ExpectError: unknownCountry},
		},
	})
	if h.fake.callCount("confirm:create_client_api_key") != 2 || h.fake.callCount("confirm:revoke_client_api_key") != 2 {
		t.Fatal("expected only the initial mint, the explicit clear replacement and the final destroy")
	}
}

func TestAPIKeyNetworkImport(t *testing.T) {
	h := newHarness(t)
	const id = "01234567-0000-4000-8000-000000000000"
	h.fake.keys[id] = &fakeKey{ID: id, Name: "CI", Paused: true, ComputeAccess: "read", IPAllowlist: []string{"192.0.2.0/24"}, AllowedCountries: []string{"GB"}}
	cfg := h.config(`
resource "aireserve_api_key" "ci" {
  name = "CI"
  compaction_enabled = true
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg + `
import {
  to = aireserve_api_key.ci
  id = "` + id + `"
}`, ConfigStateChecks: []statecheck.StateCheck{
				expectSet("aireserve_api_key.ci", "ip_allowlist", "192.0.2.0/24"),
				expectSet("aireserve_api_key.ci", "allowed_countries", "GB"),
				statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("paused"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("key"), knownvalue.Null()),
			}},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
	if h.fake.callCount("set_api_key_network_rules") != 0 || h.fake.callCount("create_client_api_key") != 0 || h.fake.callCount("set_api_key_paused") != 0 {
		t.Fatal("import rewrote network rules, resumed or replaced the restricted key")
	}
}

func TestAPIKeyNetworkRefusals(t *testing.T) {
	h := newHarness(t)
	key := func(extra string) string {
		return h.config("resource \"aireserve_api_key\" \"ci\" {\nname = \"CI\"\n" + extra + "\n}")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: key(`ip_allowlist = ["::ffff:192.0.2.1/128"]`), ExpectError: regexpMust("Invalid ip_allowlist entry")},
			{Config: key(`allowed_countries = ["USA"]`), ExpectError: regexpMust("Invalid allowed_countries entry")},
			// The server checks membership of the country catalog.
			{Config: key(`allowed_countries = ["ZZ"]`), ExpectError: regexpMust("create_client_api_key failed")},
		},
	})
	if h.fake.callCount("create_client_api_key") != 1 || h.fake.callCount("revoke_client_api_key") != 0 || len(h.fake.keys) != 0 {
		t.Fatal("a rejected network restriction should never mint or revoke a key")
	}
}
