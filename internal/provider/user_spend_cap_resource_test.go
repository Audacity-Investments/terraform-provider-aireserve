package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestUserSpendCapLifecycle(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	cap := func(amount, limits string) string {
		return h.config(`
resource "aireserve_user_spend_cap" "ana" {
  user_id = "` + userID + `"
  cap_usd = ` + amount + limits + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cap("250", "\n  requests_per_minute = 60"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("id"), knownvalue.StringExact(userID)),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("cap_usd"), knownvalue.Float64Exact(250)),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("requests_per_minute"), knownvalue.Int64Exact(60)),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("requests_per_day"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("spend_usd"), knownvalue.Float64Exact(3.25)),
				},
			},
			// Drop the rate limit: set_user_spend_cap with requestsPerMinute: null.
			{
				Config: cap("300", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("cap_usd"), knownvalue.Float64Exact(300)),
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("requests_per_minute"), knownvalue.Null()),
				},
			},
			{ResourceName: "aireserve_user_spend_cap.ana", ImportState: true, ImportStateVerify: true},
		},
	})
	if n := h.fake.callCount("set_user_spend_cap"); n != 2 {
		t.Errorf("set_user_spend_cap called %d times, want 2", n)
	}
	if n := h.fake.callCount("remove_user_spend_cap"); n != 1 {
		t.Errorf("remove_user_spend_cap called %d times, want 1 (destroy)", n)
	}
}

func TestUserSpendCapDriftRecreates(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	config := h.config(`
resource "aireserve_user_spend_cap" "ana" {
  user_id = "` + userID + `"
  cap_usd = 100
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					delete(h.fake.org.userCaps, userID)
					h.fake.mu.Unlock()
				},
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_user_spend_cap.ana", tfjsonpath.New("cap_usd"), knownvalue.Float64Exact(100)),
				},
			},
		},
	})
	if n := h.fake.callCount("set_user_spend_cap"); n != 2 {
		t.Errorf("set_user_spend_cap called %d times, want 2 (create, recreate after drift)", n)
	}
}

func TestUserSpendCapUnknownUserIsTheServersRefusal(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_user_spend_cap" "x" {
  user_id = "00000000-0000-4000-8000-000000000000"
  cap_usd = 10
}`),
			ExpectError: regexpMust(`set_user_spend_cap failed[\s\S]*No member with that id[\s\S]*invalid_input`),
		}},
	})
}
