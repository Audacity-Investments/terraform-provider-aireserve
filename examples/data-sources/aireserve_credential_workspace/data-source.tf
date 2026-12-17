data "aireserve_credential_workspace" "analytics" {
  id = "aed81370-f79d-4dd0-8020-d580b7a41737"
}

# Direct grants only; team membership is not expanded into this set.
output "direct_user_ids" {
  value = data.aireserve_credential_workspace.analytics.user_ids
}
