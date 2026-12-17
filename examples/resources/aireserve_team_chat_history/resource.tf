resource "aireserve_team_chat_history" "platform" {
  team_id   = aireserve_team.platform.id
  days_kept = "30"
}

# Stop storing chat for a team entirely.
resource "aireserve_team_chat_history" "legal" {
  team_id      = aireserve_team.legal.id
  chat_history = "off"
}
