data "aireserve_api_key_usage" "month" {
  start_date = "2026-11-01"
  end_date   = "2026-11-30"
}

output "top_key_costs_usd" {
  value = { for k in data.aireserve_api_key_usage.month.keys : k.key_id => k.cost_usd }
}
