#!/usr/bin/env bash
# Runs the three demo cases one after another against a running stack and prints a summary with
# an explorer link for every transaction. It sets up what the cases need on its own: a funded
# sender key, the TRAP asset, and the contract's admin key (found by asking the contract).
#
#   scripts/demo-all.sh                       # the stack scripts/seed-demo.sh started (localhost)
#   MANIVARD_URL=... SHOP_URL=... scripts/demo-all.sh   # any other stack, for example the hosted pair
#
# Takes about five minutes on testnet. Exit status 0 only if all three cases pass.
set -uo pipefail
cd "$(dirname "$0")/.."
"$(dirname "$0")/doctor.sh" quick || exit 1
echo

fail=0
out=$(mktemp); trap 'rm -f "$out"' EXIT
for c in success quarantine-refund webhook-recovery; do
  printf '\n######## demo-%s ########\n' "$c"
  if "scripts/demo-$c.sh" 2>&1 | tee "$out"; then :; fi
  if grep -q "passed" "$out"; then results+=("PASS  $(grep -a 'Case [0-9] passed' "$out" | sed 's/\x1b\[[0-9;]*m//g')"); else results+=("FAIL  demo-$c (see the output above)"); fail=1; fi
done

printf '\n\n== Summary ==\n'
printf '%s\n' "${results[@]}"
[ "$fail" = 0 ] && echo "All three cases passed." || echo "At least one case failed."
exit "$fail"
