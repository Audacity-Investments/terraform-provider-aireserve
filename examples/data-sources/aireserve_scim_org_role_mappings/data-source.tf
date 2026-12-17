data "aireserve_scim_org_role_mappings" "all" {}

output "admin_groups" {
  value = [for m in data.aireserve_scim_org_role_mappings.all.mappings : m.group_display_name if m.role == "enterprise_admin"]
}
