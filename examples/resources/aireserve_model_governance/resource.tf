# The first apply adopts the whole organization policy. Omitted lists clear
# existing rules and selection_locked defaults to false. Import as
# "organization" to review changes before applying.
resource "aireserve_model_governance" "org" {
  selection_locked = true

  allowed_makers    = ["Anthropic", "OpenAI"] # as the catalog spells them
  blocked_models    = ["gpt-5-pro"]
  allowed_providers = ["anthropic", "openai", "bedrock"]
  blocked_providers = ["deepinfra"]
}

# Destroy leaves the policy in place. To lift all restrictions, first apply
# this resource with selection_locked = false and all lists omitted.
