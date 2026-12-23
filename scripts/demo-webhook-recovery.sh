#!/usr/bin/env bash
# Case 3, webhook failure and recovery: the shop's webhook endpoint is switched off while a
# payment arrives. The credit stands (a webhook failure never reverses it), the delivery gives
# up and opens a task, then the endpoint comes back, the reconciler re-drives the delivery,
# the order turns paid and the task closes.
#
# Start manivardd with fast retries so this takes about a minute, not hours:
#   MANIVARD_WEBHOOK_MAX_ATTEMPTS=3 MANIVARD_WEBHOOK_BACKOFF=2s MANIVARD_REDRIVE_AFTER=5s
. "$(dirname "$0")/demo-lib.sh"
check_stack
trap 'curl -fsS -X POST -d state=up "$SHOP_URL/demo/endpoint" >/dev/null 2>&1 || true' EXIT

say "1. Switch the shop's webhook endpoint off (it will answer 503)"
curl -fsS -X POST -d state=down "$SHOP_URL/demo/endpoint" >/dev/null
note "endpoint: $(curl -fsS "$SHOP_URL/demo/state" | jq -r .endpoint)"

say "2. Place an order and pay it"
ORDER=$(place_order matchbox-set)
J=$(order_json "$ORDER")
ADDR=$(jq -r .address <<<"$J"); INTENT=$(jq -r .intent_id <<<"$J"); AMT=$(jq -r .amount <<<"$J")
TX=$(pay "$(sac_of native)" "$ADDR" "$(to_stroops "${AMT%% *}")")
note "order $ORDER, payment tx: $EXPLORER/$TX"

say "3. The credit stands, the order does not know"
D=$(deposit_by_intent "$INTENT"); ID=$(jq -r .id <<<"$D")
i=0; while [ "$(curl -fsS "$MANIVARD_URL/api/deposits/$ID" 2>/dev/null | jq -r .state 2>/dev/null || true)" != credited ] && [ $i -lt 60 ]; do
  D=$(curl -fsS "$MANIVARD_URL/api/deposits?state=all" | jq -c --argjson id "$ID" '.[]|select(.id==$id)')
  [ "$(jq -r .state <<<"$D")" = credited ] && break; sleep 2; i=$((i+2)); done
note "deposit $ID: $(jq -r .state <<<"$D") (Manivard: $(manivard_view "$INTENT" | jq -r .status))"
note "shop order: $(order_status "$ORDER")"

say "4. The delivery gives up and Manivard opens a task"
i=0; while [ $i -lt 90 ]; do
  T=$(curl -fsS "$MANIVARD_URL/v1/reconciliation-tasks?status=open" | jq -c '[.tasks[]? | select(.type=="webhook_delivery_failed" and .deposit_id=='"$ID"')]')
  [ "$(jq length <<<"$T")" -gt 0 ] && break; sleep 2; i=$((i+2)); done
[ "$(jq length <<<"$T")" -gt 0 ] || die "no webhook_delivery_failed task appeared within 90s"
note "task: $(jq -c '.[0]|{id,type,status,detail}' <<<"$T")"
[ "$(order_status "$ORDER")" != paid ] || die "the order is paid although the endpoint was down"

say "5. Bring the endpoint back and let the reconciler re-drive"
curl -fsS -X POST -d state=up "$SHOP_URL/demo/endpoint" >/dev/null
curl -fsS -X POST "$MANIVARD_URL/v1/reconciliation/run" | jq -c .
wait_order "$ORDER" paid 120

say "6. The tasks close"
i=0; while [ $i -lt 60 ]; do
  curl -fsS -X POST "$MANIVARD_URL/v1/reconciliation/run" >/dev/null
  OPEN=$(curl -fsS "$MANIVARD_URL/v1/reconciliation-tasks?status=open" | jq "[.tasks[]? | select(.deposit_id==$ID)] | length")
  [ "$OPEN" = 0 ] && break; sleep 3; i=$((i+3)); done
[ "$OPEN" = 0 ] || die "$OPEN task(s) for deposit $ID are still open"
note "no open task for deposit $ID; the deposit is still: $(curl -fsS "$MANIVARD_URL/api/deposits?state=all" | jq -r --argjson id "$ID" '.[]|select(.id==$id)|.state')"
say "Case 3 passed: order $ORDER paid after recovery, payment tx $TX"
