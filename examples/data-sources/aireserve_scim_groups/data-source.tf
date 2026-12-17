# Every group the identity provider pushed.
data "aireserve_scim_groups" "all" {}

# Find the active group by name. A previous group can still be listed.
data "aireserve_scim_groups" "engineering" {
  display_name = "Engineering"
}

# Or by the identity provider's own id (an Entra object id).
data "aireserve_scim_groups" "finance" {
  external_id = "11111111-2222-3333-4444-555555555555"
}

output "engineering_group_id" {
  value = one([for g in data.aireserve_scim_groups.engineering.groups : g.id if g.active])
}
