data "aireserve_user_spend_caps" "all" {}

output "capped_users" {
  value = { for c in data.aireserve_user_spend_caps.all.caps : c.user_id => c.cap_usd }
}
