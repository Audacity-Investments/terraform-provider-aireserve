terraform {
  required_providers {
    aireserve = {
      source  = "Audacity-Investments/aireserve"
      version = "~> 0.1"
    }
  }
}

# The token is read from AIRESERVE_MCP_TOKEN when the argument is omitted.
provider "aireserve" {
  management_token = var.aireserve_management_token
}
