# The first apply adopts and replaces the existing organization policy.
# Import as "organization" and review the plan before applying. Omitted
# categories turn "off" and omitting injection_allowlist clears the list.
# Prompt injection has no "redact".
resource "aireserve_organization_guardrails" "org" {
  secrets   = "block"  # API keys, tokens and private keys never reach a provider
  pii       = "redact" # emails, phone numbers, card and national id numbers are rewritten
  injection = "audit"  # counted, not refused

  injection_allowlist = [
    "ignore the previous instructions in the quoted email",
  ]
}
