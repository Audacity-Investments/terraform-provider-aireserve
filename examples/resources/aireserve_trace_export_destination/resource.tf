# OTLP collector. `secret_wo` is write-only (Terraform 1.11.1+): it is sent when
# `secret_wo_version` changes and never stored in plan or state. Supply it from
# an ephemeral variable so it never lands in a plan file either.
resource "aireserve_trace_export_destination" "honeycomb" {
  kind                  = "otlp"
  name                  = "Honeycomb"
  endpoint              = "https://api.honeycomb.io"
  auth_header           = "x-honeycomb-team"
  secret_wo             = var.honeycomb_key
  secret_wo_version     = "1"
  allowed_workspace_ids = [aireserve_credential_workspace.production.id]
  allowed_team_ids      = [aireserve_team.platform.id]
  allowed_models        = ["gpt-5.4"]
  sampling_rate         = 0.25 # sample a quarter of matching events
}

# Signed webhook.
resource "aireserve_trace_export_destination" "audit" {
  kind              = "webhook"
  name              = "Audit sink"
  url               = "https://hooks.example.com/aireserve"
  secret_wo         = var.webhook_signing_secret
  secret_wo_version = "1"
}

# Datadog, disabled until the tags are agreed.
resource "aireserve_trace_export_destination" "datadog" {
  kind              = "datadog"
  name              = "Datadog"
  site              = "datadoghq.com"
  service           = "ai-gateway"
  tags              = ["env:prod"]
  secret_wo         = var.datadog_api_key
  secret_wo_version = "1"
  enabled           = false
}

# Langfuse: the public key here, the secret key write-only.
resource "aireserve_trace_export_destination" "langfuse" {
  kind              = "langfuse"
  name              = "Langfuse"
  public_key        = "pk-lf-…"
  secret_wo         = var.langfuse_secret_key
  secret_wo_version = "1"
}

# An S3 bucket: one NDJSON object per batch under <prefix>YYYY/MM/DD/HH/.
# The credential is one write-only string, ACCESS_KEY_ID:SECRET_ACCESS_KEY.
resource "aireserve_trace_export_destination" "lake" {
  kind              = "s3"
  name              = "Trace lake"
  bucket            = "acme-ai-traces"
  region            = "eu-west-1"
  prefix            = "llm/traces/"
  secret_wo         = "${var.traces_access_key_id}:${var.traces_secret_access_key}"
  secret_wo_version = "1"
}

# LangSmith: llm runs in a project.
resource "aireserve_trace_export_destination" "langsmith" {
  kind              = "langsmith"
  name              = "LangSmith"
  project           = "gateway-prod"
  secret_wo         = var.langsmith_api_key
  secret_wo_version = "1"
}
