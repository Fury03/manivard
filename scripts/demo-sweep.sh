#!/usr/bin/env bash
# Sweep: the contract moves its XLM to the treasury with the admin key, and the operator
# records the sweep in Manivard (journal entry treasury/custody and a treasury.swept event).
# Customers are still owed what they paid; nothing held or quarantined is touched. Run it
# after a case that left XLM in the contract (for example scripts/demo-success.sh).
. "$(dirname "$0")/demo-lib.sh"
check_stack
find_admin
DEMO_TREASURY="${DEMO_TREASURY:-mv-treasury}"
ensure_key "$DEMO_TREASURY"
SAC=$(sac_of native)
TREASURY=$(stellar keys address "$DEMO_TREASURY")

say "1. Sweep XLM from the contract to $TREASURY"
OUT=$(stellar contract invoke --network "$DEMO_NETWORK" --source "$DEMO_ADMIN" --id "$CONTRACT" -- \
      sweep --assets "[\"$SAC\"]" --treasury "$TREASURY" 2>&1) || { echo "$OUT" >&2; die "the sweep failed"; }
TX=$(echo "$OUT" | grep -oE 'tx/[0-9a-f]{64}' | head -1 | cut -d/ -f2)
AMOUNT=$(echo "$OUT" | grep -oE '\{"Swept":"[0-9]+"\}' | grep -oE '[0-9]+' | tail -1)
[ -n "${AMOUNT:-}" ] && [ "$AMOUNT" != 0 ] || die "the contract held no XLM to sweep"
note "sweep tx: $EXPLORER/$TX, amount $AMOUNT stroops"

say "2. Record it in Manivard"
curl -fsS -X POST "$MANIVARD_URL/v1/treasury/sweeps" ${MANIVARD_OPERATOR_TOKEN:+-H "Authorization: Bearer $MANIVARD_OPERATOR_TOKEN"} -H 'Content-Type: application/json' \
  -d "{\"operator\":\"demo-script\",\"asset\":\"native\",\"amount\":\"$AMOUNT\",\"sweep_tx\":\"$TX\"}" | jq -c .
say "Sweep recorded: $AMOUNT stroops of XLM in tx $TX"
