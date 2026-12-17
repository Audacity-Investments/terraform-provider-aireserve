data "aireserve_federation_policies" "current" {}

output "runner_policies" {
  value = { for p in data.aireserve_federation_policies.current.policies : p.name => p.id }
}
