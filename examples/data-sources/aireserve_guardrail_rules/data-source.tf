data "aireserve_guardrail_rules" "all" {}

output "team_pii_modes" {
  value = { for r in data.aireserve_guardrail_rules.all.rules : r.id => r.effective.pii if r.kind == "team" }
}
