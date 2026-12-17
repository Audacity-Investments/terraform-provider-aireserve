# The first apply adopts the whole organization policy. Omitted lists clear
# existing rules and selection_locked defaults to false. Import as
# "organization" to review changes before applying.
resource "aireserve_model_governance" "org" {
  selection_locked = true

  allowed_makers    = ["Anthropic", "OpenAI"] # as the catalog spells them
  blocked_models    = ["gpt-5-pro"]
  allowed_providers = ["anthropic", "openai", "bedrock"]
  # Any provider slug. A pooled one (same_weights_pool on aireserve_providers,
  # such as deepinfra) is stored with the exclusions aireserve_routing writes:
  # declare each provider in one of the two resources.
  blocked_providers = ["deepinfra", "vertex"]
}

# Destroy leaves the policy in place. To lift all restrictions, first apply
# this resource with selection_locked = false and all lists omitted.
