# Verify your access in this populated group before enabling the switch.
resource "aireserve_scim_role_mapping_enabled" "org" {
  enabled    = true
  depends_on = [aireserve_scim_org_role_mapping.admins]
}

# To stop applying role mappings, apply enabled = false before removing
# the last enterprise_admin mapping. Destroying this switch changes nothing.
