data "aireserve_provider_key" "openai" {
  model_provider = "openai"
  workspace_id   = "abc12345-0000-4000-8000-000000000001"
}

output "key_last_updated" {
  value = data.aireserve_provider_key.openai.updated_at
}
