data "aireserve_trace_export_destination" "honeycomb" {
  id = "dest_…"
}

output "honeycomb_enabled" {
  value = data.aireserve_trace_export_destination.honeycomb.enabled
}
