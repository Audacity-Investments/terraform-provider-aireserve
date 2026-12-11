data "aireserve_team" "platform" {
  id = "team_…"
}

output "platform_allocation_usd" {
  value = data.aireserve_team.platform.allocation_usd
}
