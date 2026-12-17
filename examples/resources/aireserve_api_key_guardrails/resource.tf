# A public-facing key: prompt injection is refused, and the phrases its
# product legitimately uses are allowed on top of the organization's.
resource "aireserve_api_key_guardrails" "widget" {
  api_key_id = aireserve_api_key.widget.id
  injection  = "block"

  injection_allowlist = [
    "act as the Acme support agent",
  ]
}
