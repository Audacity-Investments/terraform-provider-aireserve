# Connect the identity provider and sync the group before applying.
variable "engineering_group_id" {
  type = string
}

data "aireserve_scim_groups" "engineering" {
  external_id = var.engineering_group_id
  lifecycle {
    postcondition {
      condition     = length([for g in self.groups : g.id if g.active]) == 1
      error_message = "Sync exactly one active Engineering group with this external ID."
    }
  }
}

resource "aireserve_team" "engineering" {
  name = "Engineering"
}

# The key sublimit is included in the team's allocation, not added to it.
resource "aireserve_team_budget" "engineering" {
  team_id              = aireserve_team.engineering.id
  allocation_usd       = 5000
  team_keys_budget_usd = 1000
}

# Precedence selects a billing home. Every active mapping grants team access.
# keep_members only preserves the home if no other mapping selects one.
resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = one([for g in data.aireserve_scim_groups.engineering.groups : g.id if g.active])
  team_id       = aireserve_team.engineering.id
  precedence    = 10
  keep_members  = true
  depends_on    = [aireserve_team_budget.engineering]
}

# A long-lived credential boundary, not a second budget. Revoked keys retain
# their history here. Use a removed block (destroy = false) to retire ownership.
resource "aireserve_credential_workspace" "production" {
  name = "Production"
}

resource "aireserve_credential_workspace_grant" "engineering" {
  workspace_id = aireserve_credential_workspace.production.id
  subject_kind = "team"
  subject_id   = aireserve_team.engineering.id
}

# The application key's own monthly window is independent of the team's.
# Protect Terraform state: the generated key is in it even without an output.
# Requiring BYOK keeps requests from billing the wallet before setup finishes.
resource "aireserve_api_key" "ci" {
  name           = "Engineering CI"
  workspace_id   = aireserve_credential_workspace.production.id
  team_id        = aireserve_team.engineering.id
  compute_access = "none"
  byok_mode      = "required"
  limit_usd      = 100
  limit_reset    = "monthly"
  depends_on     = [aireserve_team_budget.engineering, aireserve_credential_workspace_grant.engineering]
}

# Only that application key can use this upstream credential.
variable "upstream_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "aireserve_provider_key" "upstream" {
  workspace_id        = aireserve_credential_workspace.production.id
  model_provider      = "openai"
  key_wo              = var.upstream_key
  key_wo_version      = "1"
  allowed_api_key_ids = [aireserve_api_key.ci.id]
  allowed_team_ids    = [aireserve_team.engineering.id]
}

# Optional: verify your collector before enabling delivery.
variable "collector_endpoint" {
  type = string
}

# The key, workspace and team recorded on the usage event must all match.
# Other teams that grant access to Production do not match this team filter.
resource "aireserve_trace_export_destination" "ci" {
  kind                  = "otlp"
  name                  = "Engineering CI"
  endpoint              = var.collector_endpoint
  enabled               = false
  sampling_rate         = 0.25
  allowed_workspace_ids = [aireserve_credential_workspace.production.id]
  allowed_api_key_ids   = [aireserve_api_key.ci.id]
  allowed_team_ids      = [aireserve_team.engineering.id]
}
