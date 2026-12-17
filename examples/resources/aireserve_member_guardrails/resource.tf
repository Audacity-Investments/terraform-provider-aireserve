# A contractor's account: every category at its strictest for their chat and
# their personal API keys. A mode looser than what reaches them from the
# organization or their team is kept as declared and ignored.
resource "aireserve_member_guardrails" "contractor" {
  user_id   = aireserve_member.contractor.id
  secrets   = "block"
  pii       = "block"
  injection = "block"
}
