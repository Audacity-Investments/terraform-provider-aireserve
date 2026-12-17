data "aireserve_teams" "all" {}

output "team_allocations" {
  value = { for t in data.aireserve_teams.all.teams : t.name => t.allocation_usd }
}
