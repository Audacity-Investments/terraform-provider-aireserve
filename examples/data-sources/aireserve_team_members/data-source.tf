data "aireserve_team_members" "platform" {
  team_id = aireserve_team.platform.id
}

output "platform_member_ids" {
  value = [for member in data.aireserve_team_members.platform.members : member.id if member.is_active]
}
