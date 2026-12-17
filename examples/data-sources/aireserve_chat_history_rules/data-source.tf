data "aireserve_chat_history_rules" "all" {}

output "teams_with_chat_off" {
  value = [for r in data.aireserve_chat_history_rules.all.rules : r.name if r.kind == "team" && !r.applies.chat_history]
}
