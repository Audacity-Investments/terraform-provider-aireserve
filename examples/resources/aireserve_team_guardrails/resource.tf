# A team that handles card data: personal data is refused for the team, its
# sub-teams and everyone in them. Secrets and prompt injection stay as the
# organization has them.
resource "aireserve_team_guardrails" "payments" {
  team_id = aireserve_team.payments.id
  pii     = "block"
}

# The modes that hold, and where each comes from.
output "payments_guardrails" {
  value = {
    holds = aireserve_team_guardrails.payments.effective
    from  = aireserve_team_guardrails.payments.effective_from
  }
}
