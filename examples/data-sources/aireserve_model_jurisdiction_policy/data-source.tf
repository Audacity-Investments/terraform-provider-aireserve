data "aireserve_model_jurisdiction_policy" "current" {}

output "processing_regions" {
  value = data.aireserve_model_jurisdiction_policy.current.allowed_processing_regions
}
