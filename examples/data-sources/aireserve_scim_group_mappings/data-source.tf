data "aireserve_scim_group_mappings" "all" {}

# One group can map to several teams, even when only one is the home team.
# Group by stable ID: names can be reused, and deleted groups stay listed.
output "team_ids_by_group" {
  value = {
    for m in data.aireserve_scim_group_mappings.all.mappings :
    m.scim_group_id => m.team_id... if m.group_active
  }
}
