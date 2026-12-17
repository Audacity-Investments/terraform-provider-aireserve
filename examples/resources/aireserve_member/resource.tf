resource "aireserve_member" "ana" {
  email   = "ana@example.com"
  name    = "Ana"
  role    = "user"
  team_id = aireserve_team.platform.id
}

# Invite without the onboarding email (send it later with send_onboarding_email).
resource "aireserve_member" "svc" {
  email                 = "svc-bot@example.com"
  send_onboarding_email = false
}
