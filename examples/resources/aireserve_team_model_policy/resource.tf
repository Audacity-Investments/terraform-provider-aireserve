resource "aireserve_team_model_policy" "platform" {
  team_id           = aireserve_team.platform.id
  allowed_makers    = ["Anthropic", "OpenAI"]
  blocked_providers = ["deepinfra"]
}
