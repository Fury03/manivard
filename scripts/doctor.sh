#!/usr/bin/env bash
# Checks that this machine can run Manivard end to end, and says how to fix what it cannot.
#
#   scripts/doctor.sh          everything the full run needs
#   scripts/doctor.sh quick    only the tools the demo scripts use (no Docker, no ports)
#
# It changes nothing. Exit status 0 means ready; 1 means at least one required check failed.
set -uo pipefail
cd "$(dirname "$0")/.."
mode="${1:-full}"
fail=0
ok()   { printf '  ok    %s\n' "$*"; }
bad()  { printf '  FIX   %s\n' "$*"; fail=1; }
warn() { printf '  note  %s\n' "$*"; }

echo "Tools"
command -v curl >/dev/null && ok "curl" || bad "curl is missing (macOS and most Linux have it; apt install curl)"
command -v jq   >/dev/null && ok "jq"   || bad "jq is missing: brew install jq   or   sudo apt install jq"

if command -v stellar >/dev/null; then
  v=$(stellar --version 2>/dev/null | head -1 | awk '{print $2}')
  if [ "$v" = "30.0.1" ]; then ok "Stellar CLI 30.0.1"
  else bad "Stellar CLI is $v, this repo is pinned to 30.0.1 (https://github.com/stellar/stellar-cli/releases/tag/v30.0.1)"; fi
else
  bad "Stellar CLI is missing. Download 30.0.1 from https://github.com/stellar/stellar-cli/releases/tag/v30.0.1 and put 'stellar' on your PATH"
fi

if command -v rustup >/dev/null; then
  ok "Rust (rustup)"
  if rustup target list --installed 2>/dev/null | grep -qx wasm32v1-none; then ok "Rust target wasm32v1-none"
  else bad "Rust target missing: rustup target add wasm32v1-none"; fi
else
  bad "Rust is missing (it builds the contract): https://rustup.rs , then: rustup target add wasm32v1-none"
fi

if [ "$mode" != quick ]; then
  echo "Docker"
  if command -v docker >/dev/null && docker info >/dev/null 2>&1; then
    ok "Docker is running"
    docker compose version >/dev/null 2>&1 && ok "docker compose" || bad "docker compose is missing (Docker Desktop includes it)"
  else
    bad "Docker is not installed or not running: https://docs.docker.com/get-docker/ , then start it"
  fi
  echo "Ports"
  for p in 8080 8081 8090; do
    if (exec 3<>/dev/tcp/127.0.0.1/"$p") 2>/dev/null; then
      exec 3>&- 3<&-
      if [ "${NO_PORT_CHECK:-}" = 1 ]; then warn "port $p is in use"; else
        warn "port $p is already in use; fine if that is an earlier run of this stack, otherwise stop what uses it"; fi
    else ok "port $p is free"; fi
  done
fi

echo "Network"
for u in https://soroban-testnet.stellar.org https://friendbot.stellar.org https://horizon-testnet.stellar.org; do
  code=$(curl -s -o /dev/null -m 10 -w '%{http_code}' "$u" 2>/dev/null || true)
  case "$code" in 000|"") bad "cannot reach $u (testnet needs internet access)";; *) ok "reach ${u#https://}";; esac
done

echo
if [ "$fail" = 0 ]; then echo "Ready. Next: scripts/seed-demo.sh"; else echo "Fix the lines marked FIX, then run this again."; fi
exit "$fail"
