#!/usr/bin/env bash
# Waits for a running stack (docker compose up) and prints what to open and try. It creates one demo
# account on Manivard so there is a W... address to send to straight away. It needs only curl and jq.
# The shop seeds its own catalogue and demo logins on start (SHOP_SEED=1 in docker-compose.yml).
set -euo pipefail
MANIVARD_URL="${MANIVARD_URL:-http://127.0.0.1:8080}"
SHOP_URL="${SHOP_URL:-http://127.0.0.1:8081}"
command -v curl >/dev/null && command -v jq >/dev/null || { echo "error: curl and jq are required" >&2; exit 1; }

wait_for() { # url name
  for _ in $(seq 1 60); do curl -fsS "$1" >/dev/null 2>&1 && return 0; sleep 2; done
  echo "error: $2 is not answering at $1. Check: docker compose ps, docker compose logs" >&2; exit 1
}
wait_for "$MANIVARD_URL/api/config" Manivard
wait_for "$SHOP_URL/healthz" "the shop"

acct=$(curl -fsS -X POST "$MANIVARD_URL/api/users")
echo "Manivard   $MANIVARD_URL   (testnet, contract $(curl -fsS "$MANIVARD_URL/api/config" | jq -r '.contract // .contract_id'))"
echo "Shop       $SHOP_URL       sign in as buyer@kettle-and-kiln.example / kettle-demo"
echo
echo "Demo account $(jq -r .id <<<"$acct") has this deposit address (send testnet XLM or USDC to it):"
echo "  $(jq -r .address <<<"$acct")"
echo
echo "Next: the three demo cases (scripts/demo-success.sh, demo-quarantine-refund.sh, demo-webhook-recovery.sh)"
echo "need the Stellar CLI and funded testnet keys; see README, \"The three demo cases\"."
