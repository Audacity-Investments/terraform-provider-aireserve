data "aireserve_api_key" "ci" {
  id = "key_…"
}

output "ci_key_paused" {
  value = data.aireserve_api_key.ci.paused
}
