data "aireserve_scim_group_mapping" "engineering" {
  id = "3f7c…"
}

output "engineering_team" {
  value = data.aireserve_scim_group_mapping.engineering.team_name
}
