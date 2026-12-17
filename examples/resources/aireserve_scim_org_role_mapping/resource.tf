# Everyone in the identity provider's admin group runs the organization.
# Role mappings apply while the directory's roles-from-groups switch is on
# (data.aireserve_scim_directory.this.role_mapping_enabled).
# Retired groups can still appear under the same name.
data "aireserve_scim_groups" "admins" {
  display_name = "AI Reserve Admins"
  lifecycle {
    postcondition {
      condition     = length([for g in self.groups : g.id if g.active]) == 1
      error_message = "Sync exactly one active AI Reserve Admins group."
    }
  }
}

resource "aireserve_scim_org_role_mapping" "admins" {
  scim_group_id = one([for g in data.aireserve_scim_groups.admins.groups : g.id if g.active])
  role          = "enterprise_admin"
  precedence    = 1

  # The server refuses to remove the last enterprise_admin mapping while
  # roles follow groups: when the admin group changes, the new mapping has
  # to exist before the old one goes.
  lifecycle {
    create_before_destroy = true
  }
}

data "aireserve_scim_groups" "analysts" {
  display_name = "Analysts"
  lifecycle {
    postcondition {
      condition     = length([for g in self.groups : g.id if g.active]) == 1
      error_message = "Sync exactly one active Analysts group."
    }
  }
}

resource "aireserve_scim_org_role_mapping" "analysts" {
  scim_group_id = one([for g in data.aireserve_scim_groups.analysts.groups : g.id if g.active])
  role          = "viewer"
}
