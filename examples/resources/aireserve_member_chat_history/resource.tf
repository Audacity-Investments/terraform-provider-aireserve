resource "aireserve_member_chat_history" "ana" {
  user_id   = aireserve_member.ana.id
  days_kept = "7"
}
