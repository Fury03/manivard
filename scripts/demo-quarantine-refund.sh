#!/usr/bin/env bash
# Case 2, quarantine and refund: a clawback-enabled asset (TRAP) is sent to an order's address.
# Umbra quarantines it and the shop shows the order as under review. The operator refunds it with
# the contract's admin key, records the refund, and the order shows refunded.
# The TRAP asset is issued on the first run (scripts/trap-asset.sh); the admin key is found automatically.
. "$(dirname "$0")/demo-lib.sh"
check_stack
find_admin
if ! stellar keys address "${TRAP_ISSUER:-mv-trap-issuer}" >/dev/null 2>&1; then
  note "issuing the TRAP asset (scripts/trap-asset.sh)"
  "$(dirname "$0")/trap-asset.sh" >/dev/null || die "could not issue the TRAP asset"
fi

TRAP_ISSUER="${TRAP_ISSUER:-mv-trap-issuer}"
TRAP_CODE="${TRAP_CODE:-TRAP}"
TRAP_ASSET="$TRAP_CODE:$(stellar keys address "$TRAP_ISSUER")"
TRAP_SAC=$(stellar contract id asset --network "$DEMO_NETWORK" --asset "$TRAP_ASSET")
SENDER_ADDR=$(stellar keys address "$DEMO_SENDER")

say "0. Make sure $DEMO_SENDER holds some $TRAP_CODE"
BAL=$(stellar contract invoke --network "$DEMO_NETWORK" --source "$DEMO_SENDER" --id "$TRAP_SAC" -- balance --id "$SENDER_ADDR" 2>/dev/null | tr -d '"' || echo 0)
if [ "${BAL:-0}" -lt 20000000 ] 2>/dev/null; then
  stellar tx new change-trust --network "$DEMO_NETWORK" --source "$DEMO_SENDER" --line "$TRAP_ASSET" >/dev/null 2>&1 || true
  stellar tx new payment --network "$DEMO_NETWORK" --source "$TRAP_ISSUER" --destination "$SENDER_ADDR" \
    --asset "$TRAP_ASSET" --amount 100000000 >/dev/null
  note "issuer paid 10 $TRAP_CODE to the sender"
else
  note "sender holds $BAL stroops of $TRAP_CODE"
fi

say "1. Place an order for a matchbox set"
ORDER=$(place_order matchbox-set)
J=$(order_json "$ORDER")
ADDR=$(jq -r .address <<<"$J"); INTENT=$(jq -r .intent_id <<<"$J")
note "order $ORDER, deposit address $ADDR"

say "2. Pay with $TRAP_CODE, which the issuer can claw back"
TX=$(pay "$TRAP_SAC" "$ADDR" 20000000)
note "payment tx: $EXPLORER/$TX"

say "3. Umbra quarantines it; the shop shows the order under review"
wait_order "$ORDER" "under review" 120
D=$(deposit_by_intent "$INTENT")
ID=$(jq -r .id <<<"$D")
note "deposit $ID: $(jq -c '{state,verdict,policy,reason_codes}' <<<"$D")"
[ "$(jq -r .state <<<"$D")" = quarantined ] || die "expected quarantined"

say "4. Refund it with the contract admin key ($DEMO_ADMIN)"
FROM=$(jq -r .from <<<"$D"); ASSET_SAC=$(jq -r .asset_contract <<<"$D")
AMOUNT=$(jq -r .amount <<<"$D"); REF=$(jq -r .deposit_ref <<<"$D")
OUT=$(stellar contract invoke --network "$DEMO_NETWORK" --source "$DEMO_ADMIN" --id "$CONTRACT" -- \
      refund --asset "$ASSET_SAC" --to "$FROM" --amount "$AMOUNT" --deposit_ref "$REF" 2>&1) || { echo "$OUT" >&2; die "the refund call failed"; }
RTX=$(echo "$OUT" | grep -oE 'tx/[0-9a-f]{64}' | head -1 | cut -d/ -f2)
[ -n "$RTX" ] || die "could not read the refund transaction hash from the stellar output"
note "refund tx: $EXPLORER/$RTX"

say "5. Record the refund in Manivard"
curl -fsS -X POST "$MANIVARD_URL/v1/deposits/$ID/refund" ${MANIVARD_OPERATOR_TOKEN:+-H "Authorization: Bearer $MANIVARD_OPERATOR_TOKEN"} -H 'Content-Type: application/json' \
  -d "{\"operator\":\"demo-script\",\"refund_tx\":\"$RTX\"}" | jq -c '.deposit | {id,state}'
wait_order "$ORDER" refunded 60
say "Case 2 passed: $TRAP_CODE payment $TX quarantined, refunded by $RTX"
