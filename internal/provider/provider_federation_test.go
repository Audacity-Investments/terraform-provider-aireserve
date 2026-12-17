package provider

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

const testPolicyID = "3f9c2a60-5b1e-4d7a-9c3e-1a2b3c4d5e6f"

// federatedHarness is a fake with a federation policy and no management
// token in the environment: the provider has to exchange to get in.
func federatedHarness(t *testing.T, oidcToken string) *harness {
	t.Helper()
	h := newHarness(t)
	h.fake.federation = newFakeFederation(testPolicyID)
	h.fake.federation.subject = oidcToken
	t.Setenv(admin.TokenEnv, "")
	return h
}

func TestExchangeAdviceDistinguishesLocalAndEndpointErrors(t *testing.T) {
	for _, err := range []error{
		&os.PathError{Op: "read", Path: "missing-token", Err: os.ErrNotExist},
		&admin.ExchangeError{HTTPStatus: 200, Description: "invalid token response"},
		&url.Error{Op: "Post", Err: context.Canceled},
	} {
		if got := exchangeAdvice(err); got != err.Error() {
			t.Errorf("unexpected advice for %v: %s", err, got)
		}
	}
	if got := exchangeAdvice(&url.Error{Op: "Post", Err: context.DeadlineExceeded}); !strings.Contains(got, "base_url") {
		t.Errorf("expected connectivity advice: %s", got)
	}
	if got := exchangeAdvice(&admin.ExchangeError{HTTPStatus: 503}); !strings.Contains(got, "server error") {
		t.Errorf("expected service error advice: %s", got)
	}
}

// The whole run on an exchanged token: the environment carries the policy
// and the OIDC token, the provider exchanges once at configure time and
// every operation goes out as the minted management token.
func TestProviderExchangesTheOIDCTokenFromTheEnvironment(t *testing.T) {
	h := federatedHarness(t, "eyJ.github.actions")
	t.Setenv(admin.FederationPolicyEnv, testPolicyID)
	t.Setenv(admin.OIDCTokenEnv, "eyJ.github.actions")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: `
provider "aireserve" {}
resource "aireserve_team" "t" { name = "Platform" }`,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("aireserve_team.t", tfjsonpath.New("name"), knownvalue.StringExact("Platform")),
			},
		}},
	})
	if n := h.fake.callCount("create_team"); n != 1 {
		t.Errorf("create_team called %d times, want 1", n)
	}
	if form := h.fake.federation.lastForm; form["scope"] != "management" || form["requested_token_type"] != "urn:ietf:params:oauth:token-type:access_token" {
		t.Errorf("exchange form = %v", form)
	}
	// One exchange per provider configuration; the test framework configures
	// the provider for each plan, refresh and apply, never per operation.
	if calls, exchanges := len(h.fake.calls), h.fake.callCount("exchange"); exchanges == 0 || exchanges > calls {
		t.Errorf("exchanges = %d of %d calls", exchanges, calls)
	}
}

// The token in a file, named in the provider block, is read fresh for
// every exchange; a wrong policy id is refused with the server's reason at
// configure time, before any resource is touched.
func TestProviderReadsTheOIDCTokenFileAndSurfacesRefusals(t *testing.T) {
	h := federatedHarness(t, "eyJ.gitlab.ci")
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("eyJ.gitlab.ci\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: `
provider "aireserve" {
  federation_policy_id = "` + testPolicyID + `"
  oidc_token_file      = "` + tokenFile + `"
}
resource "aireserve_team" "t" { name = "Platform" }`,
		}},
	})
	if n := h.fake.callCount("create_team"); n != 1 {
		t.Errorf("create_team called %d times, want 1", n)
	}
	// A wrong policy id never gets in: the plan fails at configure time with
	// the server's reason and the advice.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: `
provider "aireserve" {
  federation_policy_id = "00000000-0000-0000-0000-000000000000"
  oidc_token_file      = "` + tokenFile + `"
}
resource "aireserve_team" "t" { name = "Platform" }`,
			ExpectError: regexpMust(`Workload identity exchange failed[\s\S]*invalid_grant[\s\S]*no federation policy with that id[\s\S]*portal Keys page`),
		}},
	})
	if n := h.fake.callCount("create_team"); n != 1 {
		t.Errorf("create_team called %d times, want still 1 (the second configuration never got in)", n)
	}
}

// A token the door no longer accepts (revoked, or expired early) is
// exchanged again once and the operation repeated, so an apply outlives a
// token as long as the platform's OIDC token is still good.
func TestProviderRenewsAnExchangedTokenTheDoorRefuses(t *testing.T) {
	h := federatedHarness(t, "")
	t.Setenv(admin.FederationPolicyEnv, testPolicyID)
	t.Setenv(admin.OIDCTokenEnv, "eyJ.any")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: `resource "aireserve_team" "t" { name = "Platform" }`},
			{
				PreConfig: h.fake.revokeExchanged,
				Config:    `resource "aireserve_team" "t" { name = "Platform renamed" }`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team.t", tfjsonpath.New("name"), knownvalue.StringExact("Platform renamed")),
				},
			},
		},
	})
	if n := h.fake.callCount("rename_team"); n != 1 {
		t.Errorf("rename_team called %d times, want 1", n)
	}
}

// Two credentials, or half of one, are refused before anything is sent.
func TestProviderRefusesHalfOrDoubleCredentials(t *testing.T) {
	h := federatedHarness(t, "")
	cases := []struct {
		name, config, env, want string
	}{
		{"token and federation", `
provider "aireserve" {
  management_token     = "aireserve_mcp_test"
  federation_policy_id = "` + testPolicyID + `"
  oidc_token           = "eyJ.any"
}`, "", `Two credentials configured`},
		{"policy without a token", `
provider "aireserve" {
  federation_policy_id = "` + testPolicyID + `"
}`, "", `Missing OIDC token`},
		{"token without a policy", `provider "aireserve" {}`, "oidc", `Missing federation policy`},
		{"nothing at all", `provider "aireserve" {}`, "", `Missing management token[\s\S]*federation_policy_id`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env == "oidc" {
				t.Setenv(admin.OIDCTokenEnv, "eyJ.any")
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{{
					Config:      tc.config + "\n" + `resource "aireserve_team" "t" { name = "Platform" }`,
					ExpectError: regexpMust(tc.want),
				}},
			})
		})
	}
	if n := h.fake.callCount("exchange"); n != 0 {
		t.Errorf("exchanged %d times, want 0", n)
	}
}
