# Manage access to an existing custom workspace. For a workspace created in
# the same configuration, use aireserve_credential_workspace.analytics.id.
data "aireserve_credential_workspace" "analytics" {
  id = "aed81370-f79d-4dd0-8020-d580b7a41737"
}

resource "aireserve_credential_workspace_grant" "research" {
  workspace_id = data.aireserve_credential_workspace.analytics.id
  subject_kind = "team"
  subject_id   = "7b271faf-0d50-4c09-b809-d8f41f8074ef"
}

resource "aireserve_credential_workspace_grant" "analyst" {
  workspace_id = data.aireserve_credential_workspace.analytics.id
  subject_kind = "user"
  subject_id   = "af1c62df-f340-4dc7-abb0-7aec8ee68b87"
}
