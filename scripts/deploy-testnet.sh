#!/usr/bin/env bash
# Builds the deposit contract, deploys it to testnet and prints its id.
#
#   scripts/deploy-testnet.sh
#
# Needs Stellar CLI 30.0.1. Keys live in the `stellar keys` store, never in the repo:
# the admin key is created and funded with friendbot on first run.
#
# Settings, all optional:
#   MANIVARD_ADMIN     key name of the admin            (default: manivard-admin)
#   ASSAY_REGISTRY     Assay's safety registry on testnet
#   MAX_SEVERITY       highest Assay severity a sweep accepts (default: 1, auth_required)
#   MAX_AGE_SECS       oldest attestation a sweep accepts     (default: 86400, one day)
set -euo pipefail

ADMIN=${MANIVARD_ADMIN:-manivard-admin}
REGISTRY=${ASSAY_REGISTRY:-CBK4FBIHMDTXCUPE4E3ZDVSFJSCY5FJETTKNIQPN4LFJIKKIBLKIXQ73}
MAX_SEVERITY=${MAX_SEVERITY:-1}
MAX_AGE_SECS=${MAX_AGE_SECS:-86400}
NETWORK=${STELLAR_NETWORK:-testnet}

# Assets the contract may sweep without an Assay attestation: native XLM, and Circle's
# testnet USDC (issuer home domain centre.io), whose issuer keeps a freeze power for
# compliance. Both SAC ids are derived, not typed in.
USDC_ISSUER=GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5

root=$(cd "$(dirname "$0")/.." && pwd)

if ! stellar keys address "$ADMIN" >/dev/null 2>&1; then
  echo "Creating and funding testnet key $ADMIN" >&2
  stellar keys generate "$ADMIN" --network "$NETWORK" --fund >&2
fi

(cd "$root/contracts/deposit" && stellar contract build --locked >&2)
wasm=$root/contracts/deposit/target/wasm32v1-none/release/manivard_deposit.wasm

id=$(stellar contract deploy --network "$NETWORK" --source "$ADMIN" --wasm "$wasm" -- \
  --admin "$ADMIN" --registry "$REGISTRY" \
  --max_severity "$MAX_SEVERITY" --max_age_secs "$MAX_AGE_SECS")

for asset in native "USDC:$USDC_ISSUER"; do
  sac=$(stellar contract id asset --network "$NETWORK" --asset "$asset")
  stellar contract invoke --network "$NETWORK" --source "$ADMIN" --id "$id" -- allow --asset "$sac" >&2
done

echo "$id"
