data "aireserve_data_rules" "all" {}

output "organization_data_rules" {
  value = data.aireserve_data_rules.all.organization
}
