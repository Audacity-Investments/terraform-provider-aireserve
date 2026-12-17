# Live keys in the default workspace, revoked and expired ones left out.
data "aireserve_api_keys" "all" {}

data "aireserve_api_keys" "reports" {
  workspace_id = "abc12345-0000-4000-8000-000000000001"
}

output "paused_keys" {
  value = [for k in data.aireserve_api_keys.all.keys : k.name if k.paused]
}

# One team's keys; or filter by a tag, `team` for any value, `team:billing` exact.
data "aireserve_api_keys" "platform" {
  team_id = aireserve_team.platform.id
}

data "aireserve_api_keys" "billing" {
  tag = "team:billing"
}

output "billing_keys_near_their_limit" {
  value = [
    for k in data.aireserve_api_keys.billing.keys : k.name
    if(
      k.limit_usd != null && k.limit_remaining_usd != null
      ? k.limit_remaining_usd < 0.1 * k.limit_usd
      : false
    )
  ]
}
