resource "aireserve_user_spend_cap" "ana" {
  user_id = aireserve_member.ana.id
  cap_usd = 250

  # Optional rate limits: requests and tokens per calendar minute and per UTC
  # day. Do not repeat a request limit at the top level.
  rate_limit = {
    requests_per_minute = 60
    requests_per_day    = 5000
    tokens_per_minute   = 200000
  }
}
