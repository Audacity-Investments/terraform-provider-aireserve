variable "bedrock_secret_access_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "azure_foundry_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

# AWS: an IAM access key pair for Amazon Bedrock.
resource "aireserve_cloud_account" "aws" {
  platform          = "bedrock"
  auth_kind         = "access-key"
  region            = "us-east-1"
  access_key_id     = "AKIAEXAMPLE"
  secret_wo         = var.bedrock_secret_access_key
  secret_wo_version = "1"
}

# Adopt an existing connection in a different credential workspace.
# No secret or version is needed until reconnection.
resource "aireserve_cloud_account" "reports" {
  workspace_id = "abc12345-0000-4000-8000-000000000001"
  platform     = "bedrock"
  auth_kind    = "api-key"
}

import {
  to = aireserve_cloud_account.reports
  id = "abc12345-0000-4000-8000-000000000001/bedrock"
}

# Google Cloud: the whole downloaded service-account JSON key file.
resource "aireserve_cloud_account" "gcp" {
  platform  = "vertex"
  auth_kind = "service-account"
  location  = "us-central1"
  secret_wo = file("${path.module}/vertex-key.json")
}

# Azure AI Foundry: the resource key.
resource "aireserve_cloud_account" "azure" {
  platform  = "azure-foundry"
  auth_kind = "api-key"
  host      = "https://acme.openai.azure.com"
  secret_wo = var.azure_foundry_key
}
