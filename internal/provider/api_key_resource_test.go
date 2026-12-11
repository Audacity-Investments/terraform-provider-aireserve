package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAPIKeyLifecycle(t *testing.T) {
	h := newHarness(t)
	key := func(extra string) string {
		return h.config(`
resource "aireserve_api_key" "ci" {
  name     = "CI pipeline"
  category = "ci"
` + extra + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: key(""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("scope"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("compute_access"), knownvalue.StringExact("manage")),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("paused"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("compaction_enabled"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("key"), knownvalue.StringRegexp(regexpMust(`^aireserve_api_.*secretsecret`))),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("masked_key"), knownvalue.StringRegexp(regexpMust(`^aireserve_api_[0-9a-f]{4}…`))),
					statecheck.ExpectSensitiveValue("aireserve_api_key.ci", tfjsonpath.New("key")),
				},
			},
			// Pause and compact in place: two toggles, no new secret.
			{
				Config: key("  paused = true\n  compaction_enabled = true"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("paused"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("compaction_enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("key"), knownvalue.StringRegexp(regexpMust(`secretsecret`))),
				},
			},
			// Changing the name is a replacement: a new key is minted, the old one revoked.
			{
				Config: h.config(`
resource "aireserve_api_key" "ci" {
  name     = "CI pipeline v2"
  category = "ci"
}`),
			},
			// An imported key has no secret in state; everything else verifies.
			{
				ResourceName:            "aireserve_api_key.ci",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"key"},
			},
		},
	})
	if n := h.fake.callCount("create_client_api_key"); n != 2 {
		t.Errorf("create_client_api_key called %d times, want 2 (name change replaces)", n)
	}
	if n := h.fake.callCount("set_api_key_paused"); n != 1 {
		t.Errorf("set_api_key_paused called %d times, want 1", n)
	}
	if n := h.fake.callCount("revoke_client_api_key"); n != 2 {
		t.Errorf("revoke_client_api_key called %d times, want 2 (replace + destroy)", n)
	}
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	for _, k := range h.fake.keys {
		if !k.Revoked {
			t.Errorf("key %s (%s) left live after destroy", k.ID, k.Name)
		}
	}
}

func TestAPIKeyTeamKeyIsCappedAtRead(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "t" { name = "Data" }
resource "aireserve_api_key" "team" {
  name           = "Data team"
  team_id        = aireserve_team.t.id
  compute_access = "read"
}`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_api_key.team", tfjsonpath.New("scope"), knownvalue.StringExact("team")),
				statecheck.ExpectKnownValue("aireserve_api_key.team", tfjsonpath.New("compute_access"), knownvalue.StringExact("read")),
			},
		}},
	})
	if n := h.fake.callCount("create_team_api_key"); n != 1 {
		t.Errorf("create_team_api_key called %d times, want 1", n)
	}
}

// Left out, compute_access is the most the key's shape allows: read for a
// team key (and a second plan is empty, so the default is stable), the
// server's grant for a member-bound key, and manage for a team key is refused
// before anything is minted.
func TestAPIKeyComputeAccessDefaultsByShape(t *testing.T) {
	h := newHarness(t)
	teamCfg := h.config(`
resource "aireserve_team" "t" { name = "Data" }
resource "aireserve_api_key" "team" {
  name    = "Data team"
  team_id = aireserve_team.t.id
}
resource "aireserve_api_key" "member" {
  name    = "Anna's key"
  user_id = "00000000-0000-4000-8000-000000000001"
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: teamCfg,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.team", tfjsonpath.New("compute_access"), knownvalue.StringExact("read")),
					// The fake grants a bound member read, as the server does for a plain member.
					statecheck.ExpectKnownValue("aireserve_api_key.member", tfjsonpath.New("compute_access"), knownvalue.StringExact("read")),
				},
			},
			{Config: teamCfg, PlanOnly: true},
		},
	})
	if n := h.fake.callCount("create_team_api_key"); n != 1 {
		t.Errorf("create_team_api_key called %d times, want 1", n)
	}
}

func TestAPIKeyTeamKeyRefusesManageAtPlan(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "t" { name = "Data" }
resource "aireserve_api_key" "team" {
  name           = "Data team"
  team_id        = aireserve_team.t.id
  compute_access = "manage"
}`),
			ExpectError: regexp.MustCompile(`A team key cannot hold manage`),
		}},
	})
	if n := h.fake.callCount("create_team_api_key"); n != 0 {
		t.Errorf("create_team_api_key called %d times, want 0", n)
	}
}

func TestAPIKeyRevokedOutsideTerraformIsRecreated(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_api_key" "k" { name = "Legacy" }`)},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for _, k := range h.fake.keys {
						k.Revoked = true
					}
					h.fake.mu.Unlock()
				},
				Config:             h.config(`resource "aireserve_api_key" "k" { name = "Legacy" }`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAPIKeyAlreadyPausedConverges(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`resource "aireserve_api_key" "k" { name = "Batch" }`)},
			{
				// Paused in the portal first; the apply of paused = true must
				// converge on the server's idempotent answer, not fail.
				PreConfig: func() {
					h.fake.mu.Lock()
					for _, k := range h.fake.keys {
						k.Paused = true
					}
					h.fake.mu.Unlock()
				},
				Config: h.config(`resource "aireserve_api_key" "k" {
  name   = "Batch"
  paused = true
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.k", tfjsonpath.New("paused"), knownvalue.Bool(true)),
				},
			},
		},
	})
}

func TestAPIKeyDataSourceNeverCarriesTheSecret(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_api_key" "k" { name = "Reports" }
data "aireserve_api_key" "k" { id = aireserve_api_key.k.id }`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_api_key.k", tfjsonpath.New("name"), knownvalue.StringExact("Reports")),
				statecheck.ExpectKnownValue("data.aireserve_api_key.k", tfjsonpath.New("active"), knownvalue.Bool(true)),
			},
			Check: func(s *terraform.State) error {
				ds := s.RootModule().Resources["data.aireserve_api_key.k"]
				for attr, value := range ds.Primary.Attributes {
					if strings.Contains(value, "secretsecret") {
						t.Errorf("data source attribute %s carries the secret", attr)
					}
				}
				return nil
			},
		}},
	})
}
