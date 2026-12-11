# A team key: billed to the team's allocation.
resource "aireserve_api_key" "ci" {
  name           = "CI pipeline"
  team_id        = aireserve_team.platform.id
  compute_access = "none"
}

# A paused key refuses traffic until `paused` is set back to false.
resource "aireserve_api_key" "staging" {
  name   = "Staging"
  paused = true
}

# The secret is minted once and kept in state as a sensitive value.
output "ci_key" {
  value     = aireserve_api_key.ci.key
  sensitive = true
}
