resource "aireserve_team" "platform" {
  name = "Platform"
}

resource "aireserve_team" "data" {
  name           = "Data"
  parent_team_id = aireserve_team.platform.id
}
