data "aireserve_organization_settings" "org" {}

output "content_logging_enabled" {
  value = data.aireserve_organization_settings.org.content_logging_enabled
}

# 0 means stored content is kept until it is purged by hand.
output "content_retention_days" {
  value = data.aireserve_organization_settings.org.content_retention_days
}
