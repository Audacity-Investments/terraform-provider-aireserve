data "aireserve_wallet" "w" {}

output "wallet_balance_usd" {
  value = data.aireserve_wallet.w.balance_usd
}
