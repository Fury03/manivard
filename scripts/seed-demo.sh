#!/usr/bin/env bash
# One command from a clone to a running demo on Stellar testnet.
#
#   scripts/seed-demo.sh
#
# 1. Deploys a deposit contract of your own (a fresh contract id), so your deposit addresses and ids do not
#    collide with the hosted demo or with anyone else running this. Its id goes in .env (git-ignored).
# 2. Starts Manivard, Assay, Postgres and the shop with docker compose.
# 3. Creates a demo account and prints its W... deposit address.
#
# Needs: docker compose, the Stellar CLI 30.0.1 with a Rust toolchain that can build the contract
# (`stellar contract build`), curl and jq. The admin key is created in the `stellar keys` store and funded by
# friendbot; no key is written to this repository. Settings, all optional:
#   MANIVARD_DEMO_ADMIN   key name for the admin     (default: manivard-demo-admin)
#   NO_COMPOSE=1          deploy and write .env only, do not start compose
set -euo pipefail
cd "$(dirname "$0")/.."
MANIVARD_URL="${MANIVARD_URL:-http://127.0.0.1:8080}"
SHOP_URL="${SHOP_URL:-http://127.0.0.1:8081}"
need() { command -v "$1" >/dev/null || { echo "error: $1 is required" >&2; exit 1; }; }
need curl; need jq
scripts/doctor.sh $([ "${NO_COMPOSE:-}" = 1 ] && echo quick) >&2 || { echo "error: fix the lines marked FIX above, then run this again" >&2; exit 1; }

if ! grep -q '^MANIVARD_CONTRACT=C' .env 2>/dev/null; then
  need stellar
  echo "Deploying a deposit contract to testnet (builds the wasm, takes a minute or two)..." >&2
  id=$(MANIVARD_ADMIN="${MANIVARD_DEMO_ADMIN:-manivard-demo-admin}" scripts/deploy-testnet.sh)
  [[ "$id" =~ ^C[A-Z2-7]{55}$ ]] || { echo "error: the deploy did not print a contract id: $id" >&2; exit 1; }
  { grep -v '^MANIVARD_CONTRACT=' .env 2>/dev/null || true; echo "MANIVARD_CONTRACT=$id"; } > .env.new && mv .env.new .env
  echo "Contract $id written to .env" >&2
else
  echo "Using the contract already in .env ($(grep '^MANIVARD_CONTRACT=' .env | cut -d= -f2)). Delete that line to deploy a new one." >&2
fi
[ "${NO_COMPOSE:-}" = 1 ] && exit 0

need docker
docker compose up -d --build

wait_for() { # url name
  for _ in $(seq 1 90); do curl -fsS "$1" >/dev/null 2>&1 && return 0; sleep 2; done
  echo "error: $2 is not answering at $1. Check: docker compose ps, docker compose logs" >&2; exit 1
}
wait_for "$MANIVARD_URL/api/config" Manivard
wait_for "$SHOP_URL/healthz" "the shop"

acct=$(curl -fsS -X POST "$MANIVARD_URL/api/users")
echo
echo "Manivard   $MANIVARD_URL   (testnet, contract $(curl -fsS "$MANIVARD_URL/api/config" | jq -r '.contract // .contract_id'))"
echo "Shop       $SHOP_URL       sign in as buyer@kettle-and-kiln.example / kettle-demo"
echo
echo "Demo account $(jq -r .id <<<"$acct") has this deposit address (send testnet XLM or USDC to it):"
echo "  $(jq -r .address <<<"$acct")"
echo
echo "Next: scripts/demo-all.sh runs the three demo cases (or run demo-success.sh, demo-quarantine-refund.sh and"
echo "demo-webhook-recovery.sh one at a time); see README, \"The three demo cases\"."
