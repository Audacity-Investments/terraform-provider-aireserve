data "aireserve_api_key" "ci" {
  id = "5ac12345-0000-4000-8000-000000000001"
}

output "ci_key_workspace" {
  value = data.aireserve_api_key.ci.workspace_id # null for default
}

output "ci_key_paused" {
  value = data.aireserve_api_key.ci.paused
}
