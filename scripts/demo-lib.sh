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
DEMO_ADMIN="${DEMO_ADMIN:-}"   # empty: found by asking the contract who its admin is (see find_admin)
EXPLORER="${EXPLORER:-https://stellar.expert/explorer/testnet/tx}"

say()  { printf '\n\033[1m== %s\033[0m\n' "$*"; }
note() { printf '   %s\n' "$*"; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null || die "$1 is not installed"; }
need curl; need jq; need stellar

# ensure_key <name>: creates and funds a testnet key in the stellar key store if it is not there yet.
ensure_key() {
  stellar keys address "$1" >/dev/null 2>&1 && return 0
  note "creating and funding testnet key $1 (friendbot)"
  stellar keys generate "$1" --network "$DEMO_NETWORK" --fund >/dev/null 2>&1 || die "could not create and fund the key $1; is friendbot reachable?"
}

# find_admin: sets DEMO_ADMIN to the key in the store that is the contract's admin, so a run against a
# contract that scripts/seed-demo.sh deployed (admin manivard-demo-admin) or any other works with no setting.
find_admin() {
  [ -n "$DEMO_ADMIN" ] && return 0
  local want k
  want=$(stellar contract invoke --network "$DEMO_NETWORK" --source "$DEMO_SENDER" --id "$CONTRACT" -- admin 2>/dev/null | tr -d '"') || true
  for k in $(stellar keys ls 2>/dev/null); do
    [ "$(stellar keys address "$k" 2>/dev/null)" = "$want" ] && { DEMO_ADMIN=$k; return 0; }
  done
  die "the contract's admin is ${want:-unknown}, and no key in the stellar key store matches it. Refunds need the admin key: add it with 'stellar keys add <name> --secret-key', or set DEMO_ADMIN=<name>."
}

check_stack() {
  curl -fsS "$MANIVARD_URL/api/config" >/dev/null || die "Manivard is not answering at $MANIVARD_URL. Start manivardd first (see README)."
  curl -fsS "$SHOP_URL/demo/state" >/dev/null || die "the shop is not answering at $SHOP_URL. Start it with: SHOP_DEMO=1 SHOP_SEED=1 SHOP_ASSET=native DATABASE_URL=... go run ./examples/marketplace"
  CONTRACT=$(curl -fsS "$MANIVARD_URL/api/config" | jq -r '.contract // .contract_id')
  note "Manivard $MANIVARD_URL, contract $CONTRACT"
  ensure_key "$DEMO_SENDER"
}

# sac_of <id or code>: the asset contract id from Manivard's allow-list.
sac_of() { curl -fsS "$MANIVARD_URL/api/config" | jq -r --arg a "$1" '[.allow[] | select(.id==$a or .code==$a)][0].sac // .allow[0].sac'; }

SHOP_PASSWORD="${SHOP_DEMO_PASSWORD:-kettle-demo}"
JAR="$(mktemp)"; trap 'rm -f "$JAR"' EXIT

# shop_login: signs in as the shop's demo buyer (the shop must run with SHOP_DEMO=1).
shop_login() {
  curl -fsS -c "$JAR" -b "$JAR" -o /dev/null -d "email=buyer@kettle-and-kiln.example" --data-urlencode "password=$SHOP_PASSWORD" "$SHOP_URL/login" \
    || die "could not sign in to the shop as the demo buyer (is SHOP_DEMO=1 set?)"
}

# place_order <product slug>: puts the product in the cart, checks out and prints the order id.
place_order() {
  local vid loc
  shop_login
  vid=$(curl -fsS "$SHOP_URL/p/$1" | grep -oE 'name="variant_id" value="[0-9]+"' | head -1 | grep -oE '[0-9]+')
  [ -n "$vid" ] || die "no product $1 in the shop"
  curl -fsS -c "$JAR" -b "$JAR" -o /dev/null -d "variant_id=$vid" -d qty=1 "$SHOP_URL/cart/add"
  loc=$(curl -fsS -c "$JAR" -b "$JAR" -o /dev/null -w '%{redirect_url}' -d "name=Demo Buyer" -d "email=buyer@kettle-and-kiln.example" \
        -d "line1=1 Demo Street" -d "city=Lagos" -d "postcode=100001" -d "country=Nigeria" -d delivery=standard "$SHOP_URL/checkout")
  [ -n "$loc" ] || die "the shop did not create an order"
  basename "$loc"
}

# order_json <order>: the order's payment status, with the address and intent Manivard made for it.
order_json() { curl -fsS -b "$JAR" "$SHOP_URL/pay/$1/status"; }

# order_status <order>: paid, under review, refunded, or the shop's own status word.
order_status() {
  order_json "$1" | jq -r 'if .status=="paid" then "paid"
    elif .flag=="payment_review" then "under review"
    elif .flag=="deposit_returned" then "refunded"
    else .status end'
}

# wait_order <order> <status> [seconds]
wait_order() {
  local i=0 max="${3:-90}" s=""
  while [ "$i" -lt "$max" ]; do
    s=$(order_status "$1")
    [ "$s" = "$2" ] && { note "order $1 is now: $s"; return 0; }
    sleep 2; i=$((i + 2))
  done
  die "order $1 did not reach \"$2\" within ${max}s (last: $s)"
}

# manivard_view <intent>: what Manivard itself says about the intent.
manivard_view() { curl -fsS "$MANIVARD_URL/v1/payment-intents/$1" | jq -c '{status,received}'; }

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
