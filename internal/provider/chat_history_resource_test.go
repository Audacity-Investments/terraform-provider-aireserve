package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestTeamChatHistoryLifecycle(t *testing.T) {
	h := newHarness(t)
	setting := func(body string) string {
		return h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_chat_history" "c" {
  team_id = aireserve_team.t.id` + body + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: setting("\n  days_kept = \"7\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("chat_history"), knownvalue.StringExact("inherit")),
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("days_kept"), knownvalue.StringExact("7")),
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("applies").AtMapKey("days_kept"), knownvalue.Int64Exact(7)),
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("exceptions"), knownvalue.ListSizeExact(0)),
				},
			},
			{
				Config: setting("\n  chat_history = \"off\"\n  days_kept = \"keep\""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("applies").AtMapKey("chat_history"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("applies").AtMapKey("days_kept"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_team_chat_history.c", tfjsonpath.New("exceptions"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("daysKept")})),
				},
			},
			{ResourceName: "aireserve_team_chat_history.c", ImportState: true, ImportStateVerify: true},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for k := range h.fake.org.chatHistory {
						delete(h.fake.org.chatHistory, k)
					}
					h.fake.mu.Unlock()
				},
				Config: setting("\n  chat_history = \"off\"\n  days_kept = \"keep\""),
			},
		},
	})
	if n := h.fake.callCount("set_team_chat_history"); n != 4 {
		t.Errorf("set_team_chat_history called %d times, want 4 (create, update, re-apply, destroy)", n)
	}
}

func TestMemberChatHistoryAndList(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_member_chat_history" "ana" {
  user_id      = "` + userID + `"
  chat_history = "off"
}
data "aireserve_chat_history_rules" "all" { depends_on = [aireserve_member_chat_history.ana] }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_member_chat_history.ana", tfjsonpath.New("applies").AtMapKey("chat_history"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("data.aireserve_chat_history_rules.all", tfjsonpath.New("rules").AtSliceIndex(0).AtMapKey("kind"), knownvalue.StringExact("person")),
					statecheck.ExpectKnownValue("data.aireserve_chat_history_rules.all", tfjsonpath.New("rules").AtSliceIndex(0).AtMapKey("chat_history"), knownvalue.StringExact("off")),
					statecheck.ExpectKnownValue("data.aireserve_chat_history_rules.all", tfjsonpath.New("organization").AtMapKey("days_kept"), knownvalue.Int64Exact(30)),
				},
			},
			{ResourceName: "aireserve_member_chat_history.ana", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestChatHistoryDaysKeptValidated(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_chat_history" "c" {
  team_id   = aireserve_team.t.id
  days_kept = "forever"
}`),
			ExpectError: regexpMust(`Invalid days_kept`),
		}},
	})
}
