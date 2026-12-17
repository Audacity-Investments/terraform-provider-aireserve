data "aireserve_providers" "all" {}

# The slugs allowed_providers / blocked_providers and excluded_providers take.
output "provider_slugs" {
  value = [for p in data.aireserve_providers.all.providers : p.slug]
}

# Providers outside same-weights routing pools can still host other makers' models.
output "non_pool_provider_slugs" {
  value = [for p in data.aireserve_providers.all.providers : p.slug if !p.same_weights_pool]
}
