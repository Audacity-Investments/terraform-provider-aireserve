# Have Okta or Entra push the group first. Ignore any retired namesake.
data "aireserve_scim_groups" "engineering" {
  display_name = "Engineering"
  lifecycle {
    postcondition {
      condition     = length([for g in self.groups : g.id if g.active]) == 1
      error_message = "Sync exactly one active Engineering group."
    }
  }
}

locals {
  engineering_group_id = one([for g in data.aireserve_scim_groups.engineering.groups : g.id if g.active])
}

# Both teams' workspace grants apply. Of these two mappings, Platform
# has the lower precedence number, so it wins for billing and reporting.
resource "aireserve_scim_group_mapping" "engineering" {
  scim_group_id = local.engineering_group_id
  team_id       = aireserve_team.platform.id
  precedence    = 10

  # On removal, move to Unassigned if no other mapping selects a home.
  # Even the default (true) would not preserve access via this mapping.
  keep_members = false
}

resource "aireserve_scim_group_mapping" "engineering_research" {
  scim_group_id = local.engineering_group_id
  team_id       = aireserve_team.research.id
  precedence    = 100
}
