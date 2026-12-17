package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestChatHistoryRejectsNoncanonicalDays(t *testing.T) {
	h := newHarness(t)
	userID := h.fake.addUser("ana@example.com", nil)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_team" "t" { name = "Platform" }
resource "aireserve_team_chat_history" "t" {
  team_id   = aireserve_team.t.id
  days_kept = "01"
}`),
				ExpectError: regexpMust(`Invalid days_kept`),
			},
			{
				Config: h.config(`
resource "terraform_data" "days" { input = "+1" }
resource "aireserve_member_chat_history" "ana" {
  user_id   = "` + userID + `"
  days_kept = terraform_data.days.output
}`),
				ExpectError: regexpMust(`Invalid days_kept`),
			},
		},
	})
	for _, op := range []string{"set_team_chat_history", "set_member_chat_history"} {
		if h.fake.callCount("confirm:"+op) != 0 {
			t.Errorf("noncanonical days reached %s", op)
		}
	}
}
