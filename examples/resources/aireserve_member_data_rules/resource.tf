resource "aireserve_member_data_rules" "ana" {
  user_id                 = aireserve_member.ana.id
  training_models_blocked = "on"
}
