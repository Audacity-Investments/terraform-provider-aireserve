resource "aireserve_customer_model_policy" "acme" {
  end_customer_id   = "acme-corp"
  allowed_providers = ["baseten", "together"]
}
