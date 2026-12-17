# A monthly budget that only alerts.
resource "aireserve_customer_budget" "acme" {
  end_customer_id  = "acme-corp"
  amount_usd       = 5000
  period           = "monthly"
  hard_stop        = false # Omitting this keeps any existing hard stop.
  alert_thresholds = [50, 80, 100]
}

# A project budget that refuses the customer's requests once it is used up.
resource "aireserve_customer_budget" "pilot" {
  end_customer_id = "pilot-2026"
  amount_usd      = 1200
  period          = "total"
  hard_stop       = true
  starts_at       = "2026-12-01"
}
