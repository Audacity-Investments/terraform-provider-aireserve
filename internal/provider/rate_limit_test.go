package provider

import (
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// recordInputs captures every input an op was executed with, for tests
// that assert what the provider sent.
func recordInputs(h *harness, op string) func() []map[string]any {
	var mu sync.Mutex
	var inputs []map[string]any
	h.fake.onCall = func(name string, in map[string]any) {
		if name != op {
			return
		}
		mu.Lock()
		inputs = append(inputs, in)
		mu.Unlock()
	}
	return func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), inputs...)
	}
}

func TestAPIKeyRateLimit(t *testing.T) {
	h := newHarness(t)
	sent := recordInputs(h, "set_api_key_rate_limit")
	key := func(block string) string {
		return h.config(`
resource "aireserve_api_key" "ci" {
  name = "CI"` + block + `
}
data "aireserve_api_key" "ci" { id = aireserve_api_key.ci.id }`)
	}
	rateLimit := func(field string) tfjsonpath.Path { return tfjsonpath.New("rate_limit").AtMapKey(field) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// The windows ride on the create op: no set_api_key_rate_limit yet.
			{
				Config: key(`
  rate_limit = {
    requests_per_minute = 60
    tokens_per_minute   = 200000
  }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("requests_per_minute"), knownvalue.Int64Exact(60)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("requests_per_day"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("tokens_per_minute"), knownvalue.Int64Exact(200000)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("tokens_per_day"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_api_key.ci", rateLimit("tokens_per_minute"), knownvalue.Int64Exact(200000)),
				},
			},
			// A changed block is one set_api_key_rate_limit with all four
			// windows, the undeclared ones null, so the declaration is what
			// is stored.
			{
				Config: key(`
  rate_limit = {
    requests_per_day = 1000
  }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("requests_per_minute"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("requests_per_day"), knownvalue.Int64Exact(1000)),
					statecheck.ExpectKnownValue("aireserve_api_key.ci", rateLimit("tokens_per_minute"), knownvalue.Null()),
				},
			},
			{ResourceName: "aireserve_api_key.ci", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key"}},
			// Leaving the block out clears every window.
			{
				Config: key(""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_api_key.ci", tfjsonpath.New("rate_limit"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_api_key.ci", tfjsonpath.New("rate_limit"), knownvalue.Null()),
				},
			},
		},
	})
	inputs := sent()
	if len(inputs) != 2 {
		t.Fatalf("set_api_key_rate_limit executed %d times, want 2 (update, clear): %v", len(inputs), inputs)
	}
	if got := inputs[0]; got["requestsPerMinute"] != nil || got["requestsPerDay"] != float64(1000) || got["tokensPerMinute"] != nil || got["tokensPerDay"] != nil {
		t.Errorf("update sent %v, want requestsPerDay 1000 and the other three null", got)
	}
	for _, field := range rateLimitFields {
		if v, present := inputs[1][field.param]; !present || v != nil {
			t.Errorf("clear sent %v, want %s: null", inputs[1], field.param)
		}
	}
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	for _, k := range h.fake.keys {
		if k.RateLimits != (fakeRateLimits{}) {
			t.Errorf("key %s still has rate limits after the clear: %+v", k.Name, k.RateLimits)
		}
	}
}

func TestAPIKeyRateLimitValidation(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ name, block, want string }{
		{"empty block", "rate_limit = {}", `Declare at least one of requests_per_minute`},
		{"negative", "rate_limit = { requests_per_minute = -1 }", `value must be between 0 and\s+1000000000`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{{
					Config:      h.config("resource \"aireserve_api_key\" \"ci\" {\n  name = \"CI\"\n  " + tc.block + "\n}"),
					ExpectError: regexpMust(tc.want),
				}},
			})
		})
	}
}

func TestTeamBudgetRateLimit(t *testing.T) {
	h := newHarness(t)
	sent := recordInputs(h, "set_team_cap")
	budget := func(block string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_budget" "t" {
  team_id        = aireserve_team.t.id
  allocation_usd = 2500` + block + `
}
data "aireserve_team" "t" {
  id         = aireserve_team.t.id
  depends_on = [aireserve_team_budget.t]
}`)
	}
	rateLimit := func(field string) tfjsonpath.Path { return tfjsonpath.New("rate_limit").AtMapKey(field) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// Without a block nothing about rate limits is sent: a server
			// without them never sees the fields.
			{
				Config: budget(""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_budget.t", tfjsonpath.New("rate_limit"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_team.t", tfjsonpath.New("rate_limit"), knownvalue.Null()),
				},
			},
			{
				Config: budget(`
  rate_limit = {
    requests_per_minute = 60
    tokens_per_day      = 5000000
  }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_budget.t", rateLimit("requests_per_minute"), knownvalue.Int64Exact(60)),
					statecheck.ExpectKnownValue("aireserve_team_budget.t", rateLimit("tokens_per_day"), knownvalue.Int64Exact(5000000)),
					statecheck.ExpectKnownValue("aireserve_team_budget.t", rateLimit("requests_per_day"), knownvalue.Null()),
					statecheck.ExpectKnownValue("data.aireserve_team.t", rateLimit("requests_per_minute"), knownvalue.Int64Exact(60)),
				},
			},
			{ResourceName: "aireserve_team_budget.t", ImportState: true, ImportStateVerify: true},
			// Dropping the block clears the windows (all four null) and
			// keeps the allocation.
			{
				Config: budget(""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_budget.t", tfjsonpath.New("rate_limit"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team_budget.t", tfjsonpath.New("allocation_usd"), knownvalue.Float64Exact(2500)),
				},
			},
		},
	})
	inputs := sent()
	if len(inputs) != 3 {
		t.Fatalf("set_team_cap executed %d times, want 3: %v", len(inputs), inputs)
	}
	if _, present := inputs[0]["requestsPerMinute"]; present {
		t.Errorf("the first apply sent rate limit fields without a block: %v", inputs[0])
	}
	if got := inputs[1]; got["requestsPerMinute"] != float64(60) || got["tokensPerDay"] != float64(5000000) || got["requestsPerDay"] != nil {
		t.Errorf("the second apply sent %v", got)
	}
	for _, field := range rateLimitFields {
		if v, present := inputs[2][field.param]; !present || v != nil {
			t.Errorf("the clear sent %v, want %s: null", inputs[2], field.param)
		}
	}
}

// A member's request windows have two spellings: the 0.2.0 top-level
// arguments and `rate_limit`. Either plans nothing while it matches what is
// stored, the two cannot name the same window, and an import reads
// everything into `rate_limit`.
func TestUserSpendCapRateLimitSpellings(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("carol@example.com", nil)
	cap := func(body string) string {
		return h.config(`
resource "aireserve_user_spend_cap" "carol" {
  user_id = "` + userID + `"
  cap_usd = 100` + body + `
}`)
	}
	rateLimit := func(field string) tfjsonpath.Path { return tfjsonpath.New("rate_limit").AtMapKey(field) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// The shape the OpenRouter converter writes: the request window
			// where 0.2.0 had it, the token window in the block.
			{
				Config: cap(`
  requests_per_minute = 60
  rate_limit = {
    tokens_per_minute = 200000
  }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.carol", tfjsonpath.New("requests_per_minute"), knownvalue.Int64Exact(60)),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.carol", rateLimit("requests_per_minute"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.carol", rateLimit("tokens_per_minute"), knownvalue.Int64Exact(200000)),
				},
			},
			// Moving the request window into the block is an in-place update
			// with nothing stored differently.
			{
				Config: cap(`
  rate_limit = {
    requests_per_minute = 60
    tokens_per_minute   = 200000
  }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.carol", tfjsonpath.New("requests_per_minute"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.carol", rateLimit("requests_per_minute"), knownvalue.Int64Exact(60)),
				},
			},
			// An import knows no spelling: everything lands in the block.
			{ResourceName: "aireserve_user_spend_cap.carol", ImportState: true, ImportStateVerify: true},
		},
	})
	h.fake.mu.Lock()
	c := h.fake.org.userCaps[userID]
	h.fake.mu.Unlock()
	if c != nil {
		t.Errorf("the cap is still stored after the destroy: %+v", c)
	}
	// The two spellings cannot name the same window.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: cap(`
  requests_per_minute = 60
  rate_limit = {
    requests_per_minute = 60
  }`),
			ExpectError: regexpMust(`Attribute "rate_limit.requests_per_minute" cannot be specified when\s+"requests_per_minute" is specified`),
		}},
	})
}

func TestUserSpendCapsListCarriesTokenWindows(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("dave@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_user_spend_cap" "dave" {
  user_id = "` + userID + `"
  cap_usd = 50
  rate_limit = {
    tokens_per_day = 1000000
  }
}
data "aireserve_user_spend_caps" "all" { depends_on = [aireserve_user_spend_cap.dave] }`),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.aireserve_user_spend_caps.all", tfjsonpath.New("caps").AtSliceIndex(0).AtMapKey("tokens_per_day"), knownvalue.Int64Exact(1000000)),
				statecheck.ExpectKnownValue("data.aireserve_user_spend_caps.all", tfjsonpath.New("caps").AtSliceIndex(0).AtMapKey("requests_per_minute"), knownvalue.Null()),
			},
		}},
	})
}
