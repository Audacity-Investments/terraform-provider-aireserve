# The default workspace and a separate custom workspace.
data "aireserve_provider_keys" "all" {}

data "aireserve_provider_keys" "reports" {
  workspace_id = "abc12345-0000-4000-8000-000000000001"
}

output "byok_providers" {
  value = [for k in data.aireserve_provider_keys.all.keys : k.provider_name]
}
