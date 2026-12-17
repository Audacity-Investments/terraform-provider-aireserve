# For adoption omit key_wo and key_wo_version until rotation.
# Default workspace: declare just model_provider.
terraform import aireserve_provider_key.openai openai

# Custom workspace: also declare the matching workspace_id.
terraform import aireserve_provider_key.reports abc12345-0000-4000-8000-000000000001/openai
