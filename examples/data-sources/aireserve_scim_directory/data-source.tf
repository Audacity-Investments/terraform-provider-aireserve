data "aireserve_scim_directory" "this" {}

output "scim_base_url" {
  value = data.aireserve_scim_directory.this.base_url
}

# Role mappings only apply while this is true.
output "roles_follow_groups" {
  value = data.aireserve_scim_directory.this.role_mapping_enabled
}
