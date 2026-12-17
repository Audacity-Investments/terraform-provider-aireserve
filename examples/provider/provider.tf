terraform {
  required_version = ">= 1.11.1"
  required_providers {
    aireserve = {
      source  = "Audacity-Investments/aireserve"
      version = "~> 0.6.0"
    }
  }
}

# Set AIRESERVE_MCP_TOKEN outside Terraform.
provider "aireserve" {}

# A CI pipeline stores no token: it exchanges the OIDC token its platform
# issued against a federation policy an admin created on the Keys page. The
# three arguments fall back to AIRESERVE_FEDERATION_POLICY_ID,
# AIRESERVE_OIDC_TOKEN and AIRESERVE_OIDC_TOKEN_FILE, so a provider block can
# stay empty in CI.
#
# provider "aireserve" {
#   federation_policy_id = "3f9c2a60-5b1e-4d7a-9c3e-1a2b3c4d5e6f"
#   oidc_token_file      = "/var/run/secrets/aireserve/token"
# }
