variable "openai_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "platform_team_id" {
  type = string
}

# Limit this OpenAI credential to one team and one direct model from creation.
resource "aireserve_provider_key" "openai" {
  model_provider   = "openai"
  key_wo           = var.openai_api_key # write-only: never in plan or state
  key_wo_version   = "2026-12"          # change together with the key to rotate
  allowed_team_ids = [var.platform_team_id]
  allowed_models   = ["gpt-5.4"]
}

# Adopt a separate OpenAI key in a custom workspace without rotating it
# or changing its eligibility policy.
resource "aireserve_provider_key" "reports" {
  workspace_id   = "abc12345-0000-4000-8000-000000000001"
  model_provider = "openai"
}

import {
  to = aireserve_provider_key.reports
  id = "abc12345-0000-4000-8000-000000000001/openai"
}
