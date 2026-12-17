resource "aireserve_user_model_policy" "ana" {
  user_id        = aireserve_member.ana.id
  allowed_models = ["claude-opus-4", "gpt-5"]
}
