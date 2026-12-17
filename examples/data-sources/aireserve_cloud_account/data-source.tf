data "aireserve_cloud_account" "bedrock" {
  platform     = "bedrock"
  workspace_id = "abc12345-0000-4000-8000-000000000001"
}

output "account_verified" {
  value = data.aireserve_cloud_account.bedrock.verified
}
