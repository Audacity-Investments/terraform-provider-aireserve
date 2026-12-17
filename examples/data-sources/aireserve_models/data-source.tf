# Every model the organization's catalog lists, blocked ones included.
data "aireserve_models" "all" {}

# Models from one maker allowed by the organization, before team and user rules.
data "aireserve_models" "anthropic" {
  maker           = "Anthropic"
  include_blocked = false
}

# This replaces the whole team policy. An empty list would restore inheritance.
resource "aireserve_team_model_policy" "platform" {
  team_id        = aireserve_team.platform.id
  allowed_models = [for m in data.aireserve_models.anthropic.models : m.id]

  lifecycle {
    precondition {
      condition     = length(data.aireserve_models.anthropic.models) > 0
      error_message = "No unblocked Anthropic models found. Refusing to clear the team policy."
    }
  }
}

output "blocked_models" {
  value = [for m in data.aireserve_models.all.models : m.id if m.blocked]
}
