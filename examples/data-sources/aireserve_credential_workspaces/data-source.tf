data "aireserve_credential_workspaces" "all" {}

output "default_workspace_id" {
  value = one([for w in data.aireserve_credential_workspaces.all.workspaces : w.id if w.is_default])
}
