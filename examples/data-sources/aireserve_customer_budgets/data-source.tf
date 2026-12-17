data "aireserve_customer_budgets" "all" {}

output "customers_near_limit" {
  value = [for b in data.aireserve_customer_budgets.all.budgets : b.end_customer_id if b.percent_used >= 80]
}
