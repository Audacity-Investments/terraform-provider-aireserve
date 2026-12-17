data "aireserve_organization_branding" "b" {}

output "window_title" {
  value = data.aireserve_organization_branding.b.window_title
}
