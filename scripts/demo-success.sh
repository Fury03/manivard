#!/usr/bin/env bash
# Case 1, success: an order gets its own W... address, a payment arrives, Umbra verifies it,
# the journal credits it once, and the signed webhook marks the order paid.
. "$(dirname "$0")/demo-lib.sh"
check_stack

say "1. Place an order for a mug (2 XLM)"
ORDER=$(place_order mug)
J=$(order_json "$ORDER")
ADDR=$(jq -r .address <<<"$J"); INTENT=$(jq -r .intent_id <<<"$J"); AMT=$(jq -r .amount <<<"$J")
note "order $ORDER, intent $INTENT"
note "deposit address (CAP-84 muxed contract address): $ADDR"

say "2. Pay it from $DEMO_SENDER"
SAC=$(sac_of native)
TX=$(pay "$SAC" "$ADDR" "$(to_stroops "${AMT%% *}")")
note "payment tx: $EXPLORER/$TX"

say "3. Wait for Manivard to credit it and the shop to hear about it"
wait_order "$ORDER" paid 120
D=$(deposit_by_intent "$INTENT")
note "deposit: $(jq -c '{id,state,amount,tx_hash}' <<<"$D")"
note "Manivard says: $(order_json "$ORDER" 1 | jq -c '{manivard_status,manivard_received}')"
say "Case 1 passed: order $ORDER paid by tx $TX"
