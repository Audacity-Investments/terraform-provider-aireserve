resource "aireserve_team_budget" "platform" {
  team_id        = aireserve_team.platform.id
  allocation_usd = 5000

  # Optional: what the team's own API keys may spend of the allocation.
  team_keys_budget_usd = 2000
}
