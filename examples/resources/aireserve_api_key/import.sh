# The key's secret is shown once at creation and cannot be read back, so an
# imported key has a null `key` attribute.
terraform import aireserve_api_key.ci <key-id>
