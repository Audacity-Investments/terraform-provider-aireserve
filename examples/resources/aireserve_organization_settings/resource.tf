# Only what is declared is managed: a setting left out keeps whatever the
# portal set and never shows as a change.
resource "aireserve_organization_settings" "org" {
  context         = "Acme builds payment software for European banks."
  context_enabled = true

  instructions         = "Answer in English. Never quote customer account numbers."
  instructions_enabled = true

  # Store prompts and responses, and delete them after 30 days.
  content_logging_enabled = true
  content_retention_days  = 30 # 0 keeps content until it is purged by hand

  # Organization-wide data rules; teams, people and keys may only tighten them.
  zero_retention_only                 = false
  prc_models_blocked                  = true
  training_models_blocked             = true
  unverified_retention_models_blocked = true
}
