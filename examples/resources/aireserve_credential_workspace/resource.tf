# Plan to keep this workspace: even revoked API keys leave history that
# prevents deletion. Renaming the workspace keeps its ID and credentials.
resource "aireserve_credential_workspace" "analytics" {
  name = "Analytics"
}
