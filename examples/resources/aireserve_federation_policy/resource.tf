# Bootstrap with an independent admin credential. Configure the runner with
# this policy's id after applying, and request the exact audience below.
resource "aireserve_federation_policy" "plan" {
  name              = "Infra plan"
  issuer            = "https://token.actions.githubusercontent.com"
  audience          = "https://api.aireserve.com"
  subject_pattern   = "repo:acme/infra:ref:refs/heads/main"
  scopes            = ["mcp:read"]
  max_token_minutes = 15
}
