# OTLP collector. `secret` is write-only (Terraform 1.11+): it is sent when
# `secret_version` changes and never stored in plan or state.
resource "aireserve_trace_export_destination" "honeycomb" {
  kind           = "otlp"
  name           = "Honeycomb"
  endpoint       = "https://api.honeycomb.io"
  auth_header    = "x-honeycomb-team"
  secret         = var.honeycomb_key
  secret_version = "1"
}

# Signed webhook.
resource "aireserve_trace_export_destination" "audit" {
  kind           = "webhook"
  name           = "Audit sink"
  url            = "https://hooks.example.com/aireserve"
  secret         = var.webhook_signing_secret
  secret_version = "1"
}

# Datadog, disabled until the tags are agreed.
resource "aireserve_trace_export_destination" "datadog" {
  kind           = "datadog"
  name           = "Datadog"
  site           = "datadoghq.com"
  service        = "ai-gateway"
  tags           = ["env:prod"]
  secret         = var.datadog_api_key
  secret_version = "1"
  enabled        = false
}
