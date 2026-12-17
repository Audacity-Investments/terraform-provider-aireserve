resource "aireserve_routing" "org" {
  default_model_id = "auto"

  provider_preference = {
    # excluded_providers takes pooled providers only. One blocked through
    # aireserve_model_governance stays blocked and is not listed here.
    preset                        = "cheapest"
    excluded_providers            = ["novita"]
    keep_conversation_on_provider = true
  }

  tier_switching = {
    enabled            = true
    efficient_model_id = "deepseek-v4-flash"
    sensitivity        = "balanced"
    reasoning_effort   = "low"
  }

  # Omit the whole router object to leave it unmanaged. If you declare it,
  # Terraform clears any lists or instructions you leave out.
  router = {
    enrolled_catalog_ids = ["openai/gpt-5", "anthropic/claude-opus-4"]
    blocked_catalog_ids  = []
    tuning               = { smarter = 50, cheaper = 30, faster = 20 }
    instructions         = "Prefer Anthropic for code. Never pick a model slower than 2s to first token for chat."
  }

  # Optional: route every Auto-mode choice through your own endpoint.
  byo_endpoint = {
    endpoint_url = "https://router.example.com/route"
    method       = "POST"
    tune_with    = "standard"
  }
}
