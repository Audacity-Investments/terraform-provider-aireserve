# The default workspace and a separate custom workspace.
data "aireserve_cloud_accounts" "all" {}

data "aireserve_cloud_accounts" "reports" {
  workspace_id = "abc12345-0000-4000-8000-000000000001"
}

output "unverified_cloud_accounts" {
  value = [for a in data.aireserve_cloud_accounts.all.accounts : a.platform if !a.verified]
}
