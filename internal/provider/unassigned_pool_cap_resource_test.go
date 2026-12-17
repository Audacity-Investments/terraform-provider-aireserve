package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestUnassignedPoolCapLifecycle(t *testing.T) {
	h := newHarness(t)
	cap := func(amount string) string {
		return h.config(`resource "aireserve_unassigned_pool_cap" "pool" { cap_usd = ` + amount + ` }`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cap("500"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_unassigned_pool_cap.pool", tfjsonpath.New("id"), knownvalue.StringExact("unassigned")),
					statecheck.ExpectKnownValue("aireserve_unassigned_pool_cap.pool", tfjsonpath.New("cap_usd"), knownvalue.Float64Exact(500)),
					statecheck.ExpectKnownValue("aireserve_unassigned_pool_cap.pool", tfjsonpath.New("member_count"), knownvalue.Int64Exact(2)),
				},
			},
			{Config: cap("750")},
			{ResourceName: "aireserve_unassigned_pool_cap.pool", ImportState: true, ImportStateId: "unassigned", ImportStateVerify: true},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.unassignedCap = nil
					h.fake.mu.Unlock()
				},
				Config: cap("750"),
			},
		},
	})
	if n := h.fake.callCount("set_unassigned_pool_cap"); n != 3 {
		t.Errorf("set_unassigned_pool_cap called %d times, want 3", n)
	}
	if n := h.fake.callCount("remove_unassigned_pool_cap"); n != 1 {
		t.Errorf("remove_unassigned_pool_cap called %d times, want 1", n)
	}
}

func TestUnassignedPoolCapRemoveRefusedWhileMemberCapped(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("solo@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: h.config(`
resource "aireserve_unassigned_pool_cap" "pool" { cap_usd = 100 }
resource "aireserve_user_spend_cap" "solo" {
  user_id    = "` + userID + `"
  cap_usd    = 10
  depends_on = [aireserve_unassigned_pool_cap.pool]
}`)},
			{
				Config: h.config(`
resource "aireserve_user_spend_cap" "solo" {
  user_id = "` + userID + `"
  cap_usd = 10
}`),
				ExpectError: regexpMust(`remove_unassigned_pool_cap failed[\s\S]*personal spend cap`),
			},
			// Lift the member's cap first; the pool cap can then go, and so can the final destroy.
			{Config: h.config(`resource "aireserve_unassigned_pool_cap" "pool" { cap_usd = 100 }`)},
		},
	})
}
