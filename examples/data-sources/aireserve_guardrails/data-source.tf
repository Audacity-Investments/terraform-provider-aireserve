data "aireserve_guardrails" "organization" {}

data "aireserve_guardrails" "ci" {
  api_key_id = aireserve_api_key.ci.id
}

output "ci_secret_policy" {
  value = {
    mode   = data.aireserve_guardrails.ci.effective.secrets
    source = data.aireserve_guardrails.ci.effective_from.secrets
  }
}
