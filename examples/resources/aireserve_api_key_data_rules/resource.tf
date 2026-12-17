resource "aireserve_api_key_data_rules" "ci" {
  api_key_id                          = aireserve_api_key.ci.id
  unverified_retention_models_blocked = "on"
}
