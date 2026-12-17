# Default workspace: declare just platform and the current auth_kind.
# Set the full connection, secret_wo and a new secret_wo_version only to reconnect.
terraform import aireserve_cloud_account.aws bedrock

# Custom workspace: also declare the matching workspace_id.
terraform import aireserve_cloud_account.reports abc12345-0000-4000-8000-000000000001/bedrock
