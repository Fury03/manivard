#!/usr/bin/env bash
# Issues the two testnet assets the demo needs, so Umbra has a real trap and a real
# look-alike to catch:
#
#   TRAP  issuer sets AUTH_REVOCABLE and AUTH_CLAWBACK_ENABLED, so it can freeze or
#         take back tokens after they are credited.
#   USDC  issued by our own account, not by Circle: same code, wrong issuer.
#
#   scripts/trap-asset.sh
#
# Creates and funds the issuer keys on first run (in the `stellar keys` store, never in
# the repo), sets the flags, wraps each asset in its Stellar Asset Contract, and prints
# both assets and their SAC ids. Safe to run again.
#
# Settings, all optional:
#   TRAP_ISSUER       key name of the TRAP issuer          (default: mv-trap-issuer)
#   FAKE_USDC_ISSUER  key name of the look-alike issuer    (default: mv-fake-usdc-issuer)
#   STELLAR_NETWORK   network name for the CLI             (default: testnet)
set -euo pipefail

TRAP_ISSUER=${TRAP_ISSUER:-mv-trap-issuer}
FAKE_ISSUER=${FAKE_USDC_ISSUER:-mv-fake-usdc-issuer}
NETWORK=${STELLAR_NETWORK:-testnet}

ensure_key() {
  if ! stellar keys address "$1" >/dev/null 2>&1; then
    echo "Creating and funding testnet key $1" >&2
    stellar keys generate "$1" --network "$NETWORK" --fund >&2
  fi
}

# wrap deploys the SAC for an asset unless it exists, and prints its id.
wrap() {
  local id
  id=$(stellar contract id asset --network "$NETWORK" --asset "$1")
  if ! stellar contract info interface --network "$NETWORK" --id "$id" >/dev/null 2>&1; then
    stellar contract asset deploy --network "$NETWORK" --source "$2" --asset "$1" >&2
  fi
  echo "$id"
}

ensure_key "$TRAP_ISSUER"
ensure_key "$FAKE_ISSUER"

# Clawback must be set before any trustline exists for it to apply to that trustline.
# Setting a flag that is already set is a no-op on the ledger.
stellar tx new set-options --network "$NETWORK" --source "$TRAP_ISSUER" \
  --set-revocable --set-clawback-enabled >&2

trap_asset=TRAP:$(stellar keys address "$TRAP_ISSUER")
fake_asset=USDC:$(stellar keys address "$FAKE_ISSUER")
trap_sac=$(wrap "$trap_asset" "$TRAP_ISSUER")
fake_sac=$(wrap "$fake_asset" "$FAKE_ISSUER")

printf '%s\t%s\n' "$trap_asset" "$trap_sac" "$fake_asset" "$fake_sac"
