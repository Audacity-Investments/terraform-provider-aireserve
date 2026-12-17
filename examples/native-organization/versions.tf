terraform {
  required_version = ">= 1.11.1"
  required_providers {
    aireserve = {
      source  = "Audacity-Investments/aireserve"
      version = "= 0.6.0"
    }
  }
}

provider "aireserve" {} # Set AIRESERVE_MCP_TOKEN outside Terraform.
