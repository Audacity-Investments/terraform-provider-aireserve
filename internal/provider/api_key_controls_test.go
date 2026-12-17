package provider

import (
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAPIKeyCustomerBindingRequiresOrganizationKey(t *testing.T) {
	h := newHarness(t)
	cfg := func(owner string) string {
		return h.config(`resource "aireserve_api_key" "k" {
  name = "Reports"
  end_customer_id = "acme"
  ` + owner + `
}`)
	}
	const id = `"00000000-0000-4000-8000-000000000001"`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("user_id = " + id), PlanOnly: true, ExpectError: regexpMust(`user_id[\s\S]*cannot be specified[\s\S]*end_customer_id`)},
			{Config: cfg("team_id = " + id), PlanOnly: true, ExpectError: regexpMust(`team_id[\s\S]*cannot be specified[\s\S]*end_customer_id`)},
			{Config: cfg("user_id = terraform_data.owner.output") + `
resource "terraform_data" "owner" { input = ` + id + ` }`, ExpectError: regexpMust(`user_id[\s\S]*cannot be specified[\s\S]*end_customer_id`)},
		},
	})
	if h.fake.callCount("confirm:create_client_api_key") != 0 || h.fake.callCount("confirm:create_team_api_key") != 0 {
		t.Fatal("an invalid end-customer binding reached the mint operation")
	}
}

func TestAPIKeyLimitRequiresWholeCents(t *testing.T) {
	h := newHarness(t)
	cfg := func(amount string) string {
		return h.config(`resource "aireserve_api_key" "k" {
  name = "Reports"
  limit_usd = ` + amount + `
}`)
	}
	invalid := regexpMust("API key limit must use whole cents")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("12.345"), PlanOnly: true, ExpectError: invalid},
			{Config: cfg("0.29")},
			{Config: cfg("12.345"), PlanOnly: true, ExpectError: invalid},
			{Config: cfg("terraform_data.limit.output") + `
resource "terraform_data" "limit" { input = 12.345 }`, ExpectError: invalid},
			{Config: cfg("12.34"), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_api_key.k", tfjsonpath.New("limit_usd"), knownvalue.Float64Exact(12.34)),
			}},
		},
	})
	if h.fake.callCount("create_client_api_key") != 1 || h.fake.callCount("set_api_key_limit") != 1 {
		t.Fatal("only the whole-cent limits should reach the server")
	}
}

func TestAPIKeyExpiryRequiresMillisecondPrecision(t *testing.T) {
	h := newHarness(t)
	date := time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-02")
	cfg := func(expr string) string {
		return h.config(`resource "aireserve_api_key" "k" {
  name = "Reports"
  expires_at = ` + expr + `
}`)
	}
	invalid := regexpMust(`API key expiry.*millisecond`)
	valid := date + "T03:00:00.123000+03:00"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(`"` + date + `T00:00:00.123456Z"`), ExpectError: invalid},
			{Config: cfg(`"` + valid + `"`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_api_key.k", tfjsonpath.New("expires_at"), knownvalue.StringExact(valid)),
			}},
			{Config: cfg(`"` + date + `T00:00:00.123Z"`)},
			// A tenth fractional digit can be lost even by Go's nanosecond parser.
			{Config: cfg(`"` + date + `T00:00:00.1230000001Z"`), ExpectError: invalid},
			{Config: cfg("terraform_data.expiry.output") + `
resource "terraform_data" "expiry" { input = "` + date + `T04:00:00.000010-04:00" }`, ExpectError: invalid},
			{Config: cfg(`"` + date + `T00:00:00.2500Z"`)},
		},
	})
	if h.fake.callCount("confirm:create_client_api_key") != 1 || h.fake.callCount("confirm:set_api_key_expiry") != 1 {
		t.Fatal("only the initial mint and a representable change should reach the server")
	}
}

func TestAPIKeyExpirySpellingDoesNotWrite(t *testing.T) {
	h := newHarness(t)
	const id = "00000000-0000-4000-8000-000000000001"
	const addr = "aireserve_api_key.k"
	stored := "2020-01-01T00:00:00.000Z"
	h.fake.keys[id] = &fakeKey{ID: id, Name: "Reports", ComputeAccess: "none", ExpiresAt: &stored}
	cfg := func(expiry string) string {
		return h.config(`resource "aireserve_api_key" "k" {
  name = "Reports"
  expires_at = "` + expiry + `"
}`)
	}
	const equivalent = "2020-01-01T02:00:00+02:00"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(stored) + `
import {
  to = aireserve_api_key.k
  id = "` + id + `"
}`},
			// Rewriting this same instant would fail: it has already passed.
			{Config: cfg(equivalent), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("expires_at"), knownvalue.StringExact(equivalent)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("expired"), knownvalue.Bool(true)),
			}},
			{Config: cfg(time.Now().UTC().AddDate(1, 0, 0).Format(time.RFC3339))},
			{Config: h.config(`resource "aireserve_api_key" "k" { name = "Reports" }`)},
		},
	})
	if h.fake.callCount("set_api_key_expiry") != 2 {
		t.Fatal("only changing the instant and clearing it should write the expiry")
	}
}

func TestAPIKeyReplacementRequiresFutureExpiry(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_api_key.k"
	cfg := func(name, expiry string) string {
		return h.config(`resource "aireserve_api_key" "k" {
  name = "` + name + `"
  expires_at = "` + expiry + `"
}`)
	}
	future := time.Now().UTC().AddDate(1, 0, 0).Format(time.RFC3339)
	past := "2020-01-01T00:00:00.000Z"
	const equivalent = "2020-01-01T02:00:00+02:00"
	invalid := regexpMust("Replacement API key expiry must be in the future")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("Reports", future)},
			{Config: cfg("Renamed", past), PlanOnly: true, ExpectError: invalid},
			// Let the existing key expire. An equivalent timestamp can still
			// update its spelling in state, but cannot mint a replacement.
			{PreConfig: func() {
				h.fake.mu.Lock()
				defer h.fake.mu.Unlock()
				for _, k := range h.fake.keys {
					k.ExpiresAt = &past
				}
			}, Config: cfg("Reports", equivalent), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("expired"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("expires_at"), knownvalue.StringExact(equivalent)),
			}},
			{Config: cfg("Renamed", equivalent), PlanOnly: true, ExpectError: invalid},
			{PreConfig: func() { t.Setenv("TF_CLI_ARGS_plan", "-replace="+addr) },
				Config: cfg("Reports", equivalent), PlanOnly: true, ExpectError: invalid},
			{PreConfig: func() {
				t.Setenv("TF_CLI_ARGS_plan", "")
				if h.fake.callCount("confirm:revoke_client_api_key") != 0 || h.fake.callCount("confirm:create_client_api_key") != 1 || h.fake.callCount("confirm:set_api_key_expiry") != 0 {
					t.Fatal("an expired replacement or equivalent expiry attempted a write")
				}
			}, Config: cfg("Renamed", future), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
			}}},
		},
	})
}

func TestAPIKeyReplacementRequiresKnownExpiry(t *testing.T) {
	h := newHarness(t)
	const addr = "aireserve_api_key.k"
	cfg := func(name, expiry string) string {
		return h.config(`
resource "terraform_data" "expiry" { input = "` + expiry + `" }
resource "aireserve_api_key" "k" {
  name = "` + name + `"
  expires_at = terraform_data.expiry.output
}`)
	}
	future := time.Now().UTC().AddDate(1, 0, 0)
	past := "2020-01-01T00:00:00Z"
	unknown := regexpMust("Replacement API key expiry must be known")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// First mint and an in-place update can wait for an upstream output.
			{Config: cfg("Reports", future.Format(time.RFC3339))},
			{Config: cfg("Reports", future.Add(time.Hour).Format(time.RFC3339))},
			// A replacement could destroy the old key before learning the new expiry.
			{Config: cfg("Renamed", past), PlanOnly: true, ExpectError: unknown},
			{PreConfig: func() { t.Setenv("TF_CLI_ARGS_plan", "-replace="+addr) },
				Config: cfg("Reports", past), PlanOnly: true, ExpectError: unknown},
			{PreConfig: func() {
				t.Setenv("TF_CLI_ARGS_plan", "")
				if h.fake.callCount("confirm:revoke_client_api_key") != 0 || h.fake.callCount("confirm:create_client_api_key") != 1 || h.fake.callCount("set_api_key_expiry") != 1 {
					t.Fatal("expected only the initial mint and one expiry edit")
				}
			}, Config: h.config(`resource "aireserve_api_key" "k" { name = "Renamed" }`), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
			}}},
		},
	})
}

// The per-key controls (AIR-1876): a spend limit with its window, an expiry
// and tags ride on the create op, update in place through their own ops,
// read back, and survive an import.
func TestAPIKeyLimitExpiryAndTags(t *testing.T) {
	h := newHarness(t)
	nextYear := time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-02")
	cfg := func(limit, reset, expiry, tags string) string {
		return h.config(`
resource "aireserve_team" "platform" { name = "Platform" }

resource "aireserve_api_key" "ci" {
  name    = "CI pipeline"
  team_id = aireserve_team.platform.id` + limit + reset + expiry + tags + `
}

resource "aireserve_api_key" "acme" {
  name            = "Acme portal"
  end_customer_id = "acme-corp"
}`)
	}
	limit := "\n  limit_usd   = 250"
	reset := "\n  limit_reset = \"monthly\""
	expiry := "\n  expires_at  = \"" + nextYear + "T23:59:59+02:00\""
	tags := `
  tags = [
    { key = "team", value = "platform" },
    { key = "env", value = "ci" },
  ]`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(limit, reset, expiry, tags),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_usd"), knownvalue.Float64Exact(250)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_reset"), knownvalue.StringExact("monthly")),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_remaining_usd"), knownvalue.Float64Exact(250)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("window_started_at"), knownvalue.NotNull()),
					// The declared spelling is kept: the server stores the instant in UTC with milliseconds.
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("expires_at"), knownvalue.StringExact(nextYear+"T23:59:59+02:00")),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("expired"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("tags").AtSliceIndex(1).AtMapKey("value"), knownvalue.StringExact("ci")),
					// No controls declared: nothing read back as a diff.
					statecheck.ExpectKnownValue("aireserve_api_key.acme", tfjsonpath.New("limit_usd"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.acme", tfjsonpath.New("tags"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.acme", tfjsonpath.New("end_customer_id"), knownvalue.StringExact("acme-corp")),
					statecheck.ExpectKnownValue("aireserve_api_key.acme", tfjsonpath.New("window_usage_usd"), knownvalue.Float64Exact(0)),
				},
			},
			{
				Config:           cfg(limit, reset, expiry, tags),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			// A null reset turns a monthly limit into a lifetime limit.
			{
				Config: cfg(limit, "", expiry, tags),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_usd"), knownvalue.Float64Exact(250)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_reset"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("window_started_at"), knownvalue.Null()),
				},
			},
			// Three in-place changes, three ops, no replacement: the limit
			// lifted, the expiry dropped, the tags narrowed.
			{
				Config: cfg("", "", "", `
  tags = [{ key = "team", value = "platform" }]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_api_key.ci", plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_usd"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("limit_remaining_usd"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("expires_at"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("tags"), knownvalue.ListSizeExact(1)),
				},
			},
			// Drift: a limit set in the portal is planned away.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for _, k := range h.fake.keys {
						if k.Name == "CI pipeline" {
							limit := 10.0
							k.LimitUsd = &limit
						}
					}
					h.fake.mu.Unlock()
				},
				Config: cfg("", "", "", `
  tags = [{ key = "team", value = "platform" }]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_api_key.ci", plancheck.ResourceActionUpdate)},
				},
			},
			{
				ResourceName:            "aireserve_api_key.ci",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"key"},
			},
		},
	})
	if n := h.fake.callCount("create_team_api_key"); n != 1 {
		t.Errorf("create_team_api_key called %d times, want 1 (the controls ride on the create)", n)
	}
	if n := h.fake.callCount("set_api_key_limit"); n != 3 {
		t.Errorf("set_api_key_limit called %d times, want 3 (lifetime, lifted, drift repair)", n)
	}
	if n := h.fake.callCount("set_api_key_expiry"); n != 1 {
		t.Errorf("set_api_key_expiry called %d times, want 1", n)
	}
	if n := h.fake.callCount("set_api_key_tags"); n != 1 {
		t.Errorf("set_api_key_tags called %d times, want 1", n)
	}
}

// The list data source's filters and the server's refusals.
func TestAPIKeysFiltersAndControlRefusals(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_team" "platform" { name = "Platform" }

resource "aireserve_api_key" "ci" {
  name    = "CI pipeline"
  team_id = aireserve_team.platform.id
  tags    = [{ key = "team", value = "Billing" }]
}

resource "aireserve_api_key" "reports" {
  name = "Reports"
  tags = [{ key = "team", value = "data" }, { key = "temporary" }]
}

data "aireserve_api_keys" "all" {
  depends_on = [aireserve_api_key.ci, aireserve_api_key.reports]
}

data "aireserve_api_keys" "platform" {
  team_id    = aireserve_team.platform.id
  depends_on = [aireserve_api_key.ci, aireserve_api_key.reports]
}

data "aireserve_api_keys" "billing" {
  tag        = "team:billing"
  depends_on = [aireserve_api_key.ci, aireserve_api_key.reports]
}

data "aireserve_api_keys" "temporary" {
  tag        = "temporary"
  depends_on = [aireserve_api_key.ci, aireserve_api_key.reports]
}

data "aireserve_api_key" "ci" {
  id = aireserve_api_key.ci.id
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.aireserve_api_keys.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(2)),
					statecheck.ExpectKnownValue("data.aireserve_api_keys.platform", tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue("data.aireserve_api_keys.billing", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("name"), knownvalue.StringExact("CI pipeline")),
					statecheck.ExpectKnownValue("data.aireserve_api_keys.temporary", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("name"), knownvalue.StringExact("Reports")),
					statecheck.ExpectKnownValue("data.aireserve_api_keys.temporary", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("tags").AtSliceIndex(1).AtMapKey("value"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_api_key.ci", tfjsonpath.New("tags").AtSliceIndex(0).AtMapKey("key"), knownvalue.StringExact("team")),
					statecheck.ExpectKnownValue("data.aireserve_api_key.ci", tfjsonpath.New("expired"), knownvalue.Bool(false)),
				},
			},
			{
				Config: h.config(`
resource "aireserve_api_key" "k" {
  name       = "Past"
  expires_at = "2020-01-01T00:00:00Z"
}`),
				ExpectError: regexpMust(`create_client_api_key failed[\s\S]*expiresAt must be in the future`),
			},
			{
				Config: h.config(`
resource "aireserve_api_key" "k" {
  name        = "Reset without a limit"
  limit_reset = "daily"
}`),
				ExpectError: regexpMust(`limit_reset[\s\S]*limit_usd`),
			},
			{
				Config: h.config(`
resource "aireserve_api_key" "k" {
  name = "Six tags"
  tags = [{ key = "a" }, { key = "b" }, { key = "c" }, { key = "d" }, { key = "e" }, { key = "f" }]
}`),
				ExpectError: regexpMust(`tags[\s\S]*at most 5`),
			},
		},
	})
}
