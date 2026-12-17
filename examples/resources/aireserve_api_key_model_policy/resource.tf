resource "aireserve_api_key_model_policy" "ci" {
  api_key_id     = aireserve_api_key.ci.id
  blocked_models = ["gpt-5-pro"]
}
