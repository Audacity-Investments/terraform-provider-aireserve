data "aireserve_model_governance" "org" {}

# Null when the organization has no allow list.
output "allowed_providers" {
  value = data.aireserve_model_governance.org.allowed_providers
}
