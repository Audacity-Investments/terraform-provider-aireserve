data "aireserve_org_users" "all" {}

# Look a member up by email to attach a cap or a policy to them.
locals {
  ana = one([for u in data.aireserve_org_users.all.users : u if u.email == "ana@example.com"])
}

resource "aireserve_user_spend_cap" "ana" {
  user_id = local.ana.id
  cap_usd = 100
}
