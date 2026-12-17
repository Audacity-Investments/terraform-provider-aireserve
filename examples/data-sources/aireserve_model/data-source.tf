# One model by id. A retired or misspelled id fails the plan here, before it
# reaches a policy.
data "aireserve_model" "opus" {
  id = "claude-opus-4"
}

# Terraform omits this output when the catalog has no price.
output "opus_output_price_per_1m" {
  value = data.aireserve_model.opus.pricing == null ? null : data.aireserve_model.opus.pricing.output_per_1m_tokens
}

# Where else the same weights are served, for a provider preference.
data "aireserve_model" "flash" {
  id = "deepseek-v4-flash"
}

output "flash_providers" {
  value = data.aireserve_model.flash.serving_options == null ? [] : [for p in data.aireserve_model.flash.serving_options.providers : p.provider]
}
