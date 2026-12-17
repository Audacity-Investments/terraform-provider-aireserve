resource "aireserve_team_data_rules" "platform" {
  team_id             = aireserve_team.platform.id
  zero_retention_only = "on"
  prc_models_blocked  = "on"
  # training_models_blocked and unverified_retention_models_blocked stay "inherit".
}
