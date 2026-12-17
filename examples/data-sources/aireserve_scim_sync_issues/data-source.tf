# A blocked home-team move can leave access and billing on different teams.
data "aireserve_scim_sync_issues" "open" {}

output "blocked_home_team_moves" {
  value = [for i in data.aireserve_scim_sync_issues.open.issues : i.user_id if i.kind == "team_move_refused"]
}
