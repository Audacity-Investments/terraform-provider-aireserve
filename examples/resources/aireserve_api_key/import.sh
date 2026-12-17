# The key's secret is shown once at creation and cannot be read back, so an
# imported key has a null `key` attribute. Omit ip_allowlist and
# allowed_countries to leave existing network restrictions in place.
# Import by key UUID in every workspace. For a custom workspace, declare
# its workspace_id in the resource configuration before importing.
terraform import aireserve_api_key.ci <key-id>
