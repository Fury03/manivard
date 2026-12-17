#!/usr/bin/env bash
# Shared helpers for the three demo cases. Source this file; do not run it.
#
# Needs: a running manivardd (MANIVARD_URL), the Kettle & Kiln shop (SHOP_URL, started with
# SHOP_ASSET=native), the stellar CLI, curl and jq. Keys come from the `stellar keys` store,
# never from this repo: DEMO_SENDER pays, DEMO_ADMIN signs refunds.
set -euo pipefail

MANIVARD_URL="${MANIVARD_URL:-http://127.0.0.1:8080}"
SHOP_URL="${SHOP_URL:-http://127.0.0.1:8081}"
DEMO_NETWORK="${DEMO_NETWORK:-testnet}"
DEMO_SENDER="${DEMO_SENDER:-mv-sender}"
DEMO_ADMIN="${DEMO_ADMIN:-mv-admin}"
EXPLORER="${EXPLORER:-https://stellar.expert/explorer/testnet/tx}"

say()  { printf '\n\033[1m== %s\033[0m\n' "$*"; }
note() { printf '   %s\n' "$*"; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null || die "$1 is not installed"; }
need curl; need jq; need stellar

check_stack() {
  curl -fsS "$MANIVARD_URL/api/config" >/dev/null || die "Manivard is not answering at $MANIVARD_URL. Start manivardd first (see README)."
  curl -fsS "$SHOP_URL/demo/state" >/dev/null || die "the shop is not answering at $SHOP_URL. Start it with: SHOP_ASSET=native go run ./examples/marketplace"
  CONTRACT=$(curl -fsS "$MANIVARD_URL/api/config" | jq -r '.contract // .contract_id')
  note "Manivard $MANIVARD_URL, contract $CONTRACT"
}

# sac_of <id or code>: the asset contract id from Manivard's allow-list.
sac_of() { curl -fsS "$MANIVARD_URL/api/config" | jq -r --arg a "$1" '[.allow[] | select(.id==$a or .code==$a)][0].sac // .allow[0].sac'; }

# place_order <product>: creates an order in the shop, prints its id.
place_order() {
  local loc
  loc=$(curl -fsS -o /dev/null -w '%{redirect_url}' -d "product=$1" -d "customer=demo-script" "$SHOP_URL/checkout")
  [ -n "$loc" ] || die "the shop did not create an order"
  basename "$loc"
}

order_json() { curl -fsS "$SHOP_URL/orders/$1/status${2:+?check=1}"; }
order_status() { order_json "$1" | jq -r .status; }

# wait_order <order> <status> [seconds]
wait_order() {
  local i=0 max="${3:-90}" s
  while [ "$i" -lt "$max" ]; do
    s=$(order_status "$1")
    [ "$s" = "$2" ] && { note "order $1 is now: $s"; return 0; }
    sleep 2; i=$((i + 2))
  done
  die "order $1 did not reach \"$2\" within ${max}s (last: $s)"
}

# to_stroops <decimal amount>
to_stroops() { awk -v a="$1" 'BEGIN{printf "%d", a*10000000+0.5}'; }

# pay <sac> <address> <stroops>: sends a SAC transfer from the sender, prints the tx hash.
pay() {
  local out
  out=$(stellar contract invoke --network "$DEMO_NETWORK" --source "$DEMO_SENDER" --id "$1" -- \
        transfer --from "$DEMO_SENDER" --to "$2" --amount "$3" 2>&1) || { echo "$out" >&2; die "the transfer failed"; }
  echo "$out" | grep -oE 'tx/[0-9a-f]{64}' | head -1 | cut -d/ -f2
}

# deposit_by_intent <intent id>: the deposit JSON Manivard recorded for an intent, once it exists.
deposit_by_intent() {
  local i=0 d
  while [ "$i" -lt 90 ]; do
    d=$(curl -fsS "$MANIVARD_URL/api/deposits?state=all" | jq -c --arg p "$1" '[.[] | select(.intent_id==$p)][0] // empty')
    [ -n "$d" ] && { echo "$d"; return 0; }
    sleep 2; i=$((i + 2))
  done
  die "Manivard saw no deposit for $1 within 90s"
}
