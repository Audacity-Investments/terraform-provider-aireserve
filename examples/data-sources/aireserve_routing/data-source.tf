data "aireserve_routing" "r" {}

output "provider_preset" {
  value = data.aireserve_routing.r.provider_preference.preset
}
