data "aireserve_member" "ana" {
  id = "01234567-0000-4000-8000-000000000000"
}

output "ana_team_id" {
  value = data.aireserve_member.ana.team_id
}
