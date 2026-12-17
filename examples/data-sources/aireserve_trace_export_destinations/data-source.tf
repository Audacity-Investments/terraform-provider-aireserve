data "aireserve_trace_export_destinations" "all" {}

output "enabled_destinations" {
  value = [for d in data.aireserve_trace_export_destinations.all.destinations : d.name if d.enabled]
}
