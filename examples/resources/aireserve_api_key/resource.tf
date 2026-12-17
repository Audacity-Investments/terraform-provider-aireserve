# A team key: billed to the team's allocation.
resource "aireserve_api_key" "ci" {
  name              = "CI pipeline"
  team_id           = aireserve_team.platform.id
  compute_access    = "none"
  byok_mode         = "preferred" # use a matching provider key when available
  ip_allowlist      = ["203.0.113.0/24", "2001:db8::1"]
  allowed_countries = ["US", "CA"]
}

# Omitting either network rule preserves its stored value on an existing
# key. To clear one restriction, set just that argument to [] and apply.

# A service key in a custom credential workspace. Compute access defaults
# to none here. Omit workspace_id to mint a key in the default workspace.
resource "aireserve_api_key" "reports" {
  name         = "Reports"
  workspace_id = "abc12345-0000-4000-8000-000000000001"
}

# A paused key refuses traffic until `paused` is set back to false.
resource "aireserve_api_key" "staging" {
  name   = "Staging"
  paused = true
}

# The secret is minted once and kept in state as a sensitive value.
output "ci_key" {
  value     = aireserve_api_key.ci.key
  sensitive = true
}

# A key with its own ceiling, an end date and labels.
resource "aireserve_api_key" "contractor" {
  name        = "Contractor laptop"
  user_id     = aireserve_member.ana.id
  limit_usd   = 100       # refused past this, counted over the window
  limit_reset = "monthly" # UTC calendar month; omit to count all time
  expires_at  = "2027-03-31T23:59:59Z"
  tags = [
    { key = "team", value = "platform" },
    { key = "env", value = "dev" },
  ]
}

# An organization key whose traffic reports under one of your end customers.
resource "aireserve_api_key" "acme" {
  name            = "Acme portal"
  end_customer_id = "acme-corp"
}

# A key with its own rate limits: requests and tokens per
# calendar minute and per UTC day; a request past a window is refused with a
# 429 and a Retry-After.
resource "aireserve_api_key" "widget" {
  name = "Acme widget"
  rate_limit = {
    requests_per_minute = 600
    tokens_per_day      = 20000000
  }
}
