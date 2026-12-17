package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestMemberAndTeamMembershipDataSources(t *testing.T) {
	h := newHarness(t)
	team, other, idp := "team-a", "team-b", "okta"
	h.fake.teams[team] = &fakeTeam{ID: team, Name: "Platform"}
	h.fake.teams[other] = &fakeTeam{ID: other, Name: "Platform"}
	for i := range 25 {
		h.fake.addUser(fmt.Sprintf("other-%d@example.org", i), &other)
	}
	id := h.fake.addUser("member@example.org", &team)
	h.fake.org.users[id].ManagedBy = &idp
	h.fake.org.users[id].Active = false
	deleted := h.fake.addUser("deleted@example.org", &team)
	h.fake.org.users[deleted].Deleted = true
	h.fake.addUser("unassigned@example.org", nil)
	const teamData = "data.aireserve_team_members.platform"
	const member = "data.aireserve_member.one"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
data "aireserve_team_members" "platform" { team_id = "` + team + `" }
data "aireserve_member" "one" { id = data.aireserve_team_members.platform.members[0].id }
data "aireserve_org_users" "all" {}`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(teamData, tfjsonpath.New("total_count"), knownvalue.Int64Exact(1)),
				statecheck.ExpectKnownValue(teamData, tfjsonpath.New("members").AtSliceIndex(0).AtMapKey("id"), knownvalue.StringExact(id)),
				statecheck.ExpectKnownValue(teamData, tfjsonpath.New("members").AtSliceIndex(0).AtMapKey("managed_by"), knownvalue.StringExact("okta")),
				statecheck.ExpectKnownValue(member, tfjsonpath.New("is_active"), knownvalue.Bool(false)),
				statecheck.ExpectKnownValue(member, tfjsonpath.New("name"), knownvalue.Null()),
				statecheck.ExpectKnownValue(member, tfjsonpath.New("email"), knownvalue.StringExact("member@example.org")),
				statecheck.ExpectKnownValue(member, tfjsonpath.New("team_id"), knownvalue.StringExact(team)),
				statecheck.ExpectKnownValue(member, tfjsonpath.New("created_at"), knownvalue.StringExact(fakeNow)),
				statecheck.ExpectKnownValue("data.aireserve_org_users.all", tfjsonpath.New("total_count"), knownvalue.Int64Exact(28)),
				statecheck.ExpectKnownValue("data.aireserve_org_users.all", tfjsonpath.New("users").AtSliceIndex(25).AtMapKey("team_id"), knownvalue.StringExact(team)),
			}},
			{Config: h.config(`data "aireserve_member" "one" { id = "unknown" }`), ExpectError: regexpMust("get_org_user failed")},
		},
	})
}

func TestStoredCredentialDataSources(t *testing.T) {
	h := newHarness(t)
	h.fake.org.providerKeys["openai"] = "synthetic-value-1234"
	h.fake.org.keyPolicies["openai"] = map[string]any{"enabled": false, "allowedModels": []string{"gpt-5.4"}}
	region := "us-west-2"
	h.fake.org.cloudAccounts["bedrock"] = &fakeCloudAccount{AuthKind: "api-key", Secret: "synthetic-value-5678", Region: &region, Verified: true}
	const providerKey = "data.aireserve_provider_key.key"
	const account = "data.aireserve_cloud_account.account"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
data "aireserve_provider_key" "key" { model_provider = "openai" }
data "aireserve_provider_keys" "all" {}
data "aireserve_cloud_account" "account" { platform = "bedrock" }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(providerKey, tfjsonpath.New("provider_name"), knownvalue.StringExact("OpenAI")),
					statecheck.ExpectKnownValue(providerKey, tfjsonpath.New("key_suffix"), knownvalue.StringExact("1234")),
					statecheck.ExpectKnownValue(providerKey, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
					expectSet(providerKey, "allowed_models", "gpt-5.4"),
					statecheck.ExpectKnownValue("data.aireserve_provider_keys.all", tfjsonpath.New("keys").AtSliceIndex(0).AtMapKey("enabled"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(account, tfjsonpath.New("auth_kind"), knownvalue.StringExact("api-key")),
					statecheck.ExpectKnownValue(account, tfjsonpath.New("project_id"), knownvalue.Null()),
					statecheck.ExpectKnownValue(account, tfjsonpath.New("region"), knownvalue.StringExact(region)),
					statecheck.ExpectKnownValue(account, tfjsonpath.New("secret_suffix"), knownvalue.StringExact("5678")),
					statecheck.ExpectKnownValue(account, tfjsonpath.New("verified"), knownvalue.Bool(true)),
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(providerKey, "key_wo"),
					resource.TestCheckNoResourceAttr(account, "secret_wo"),
				)},
			{Config: h.config(`data "aireserve_provider_key" "key" { model_provider = "anthropic" }`), ExpectError: regexpMust("get_provider_key failed")},
			{Config: h.config(`data "aireserve_cloud_account" "account" { platform = "vertex" }`), ExpectError: regexpMust("get_cloud_account failed")},
		},
	})
}

func TestAPIKeyUsageDataSource(t *testing.T) {
	h := newHarness(t)
	h.fake.org.keyUsage = []map[string]any{{
		"keyId": "ci", "name": "CI", "requests": 42, "totalTokens": 12345, "costUsd": 5.25,
	}}
	for i := range 25 {
		h.fake.org.keyUsage = append(h.fake.org.keyUsage, map[string]any{
			"keyId": fmt.Sprint(i), "name": nil, "requests": 1, "totalTokens": nil, "costUsd": nil,
		})
	}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "get_client_api_key_usage" && (len(in) != 2 || str(in, "startDate") != "2026-12-01" || str(in, "endDate") != "2026-12-10") {
			t.Errorf("unexpected date filters: %v", in)
		}
	}
	const addr = "data.aireserve_api_key_usage.recent"
	first := tfjsonpath.New("keys").AtSliceIndex(0)
	second := tfjsonpath.New("keys").AtSliceIndex(1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
data "aireserve_api_key_usage" "recent" {
  start_date = "2026-12-01"
  end_date   = "2026-12-10"
}`), ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("total_count"), knownvalue.Int64Exact(26)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("truncated"), knownvalue.Bool(true)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("keys"), knownvalue.ListSizeExact(25)),
				statecheck.ExpectKnownValue(addr, first.AtMapKey("requests"), knownvalue.Int64Exact(42)),
				statecheck.ExpectKnownValue(addr, first.AtMapKey("total_tokens"), knownvalue.Int64Exact(12345)),
				statecheck.ExpectKnownValue(addr, first.AtMapKey("cost_usd"), knownvalue.Float64Exact(5.25)),
				statecheck.ExpectKnownValue(addr, second.AtMapKey("name"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, second.AtMapKey("total_tokens"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, second.AtMapKey("cost_usd"), knownvalue.Null()),
			}},
			{Config: h.config(`data "aireserve_api_key_usage" "recent" { start_date = "2026-02-30" }`), ExpectError: regexpMust("Invalid usage date")},
			{Config: h.config(`
data "aireserve_api_key_usage" "recent" {
  start_date = "2026-12-10"
  end_date   = "2026-12-01"
}`), ExpectError: regexpMust("Invalid usage range")},
		},
	})
}
