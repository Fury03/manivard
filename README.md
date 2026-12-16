# Manivard

Manivard gives every user of an exchange or on-ramp their own Stellar deposit address (a CAP-84 muxed contract
address, `W...`), so deposits need no memo. A Go watcher credits each deposit, and **Umbra** decides whether to
credit, hold, quarantine or refund it based on Assay's asset safety verdict.

*Manivard watches every deposit. Umbra casts out the bad ones.*

Status: early. `W...` address derivation works (`go test ./internal/address`), and XLM and USDC sent to two `W...`
addresses on testnet landed with the right user id in each event (`docs/m1-spike.md`). No watcher, sweep, refund
or UI yet.

## Naming

Both names describe what the parts do.

- **Manivard** joins Máni, the moon in Norse myth, with vörðr, a guardian or watcher: "moon guardian". I chose it
  for the part that keeps watch. It watches every deposit sent to a `W...` address and records whose it is.
- **Umbra** is the darkest part of a shadow. I chose it for the part that holds back bad deposits: a quarantined
  asset is kept out of the user's balance and is never swept to the treasury.

## How I use Assay and Plumbline

I built both before this hackathon. Manivard depends on them and copies none of their code. Plumbline already runs
in CI. **Assay is not wired in yet**; what follows about it is the design.

**[Assay](https://github.com/use-assay/Assay)** answers one question about a Stellar asset: can its issuer take or
freeze the tokens after you hold them? Umbra needs that answer for every deposit, and Manivard will ask it twice:

- **Before crediting:** the daemon calls a self-run `assay serve` over its HTTP API. An error or an unknown asset
  means `hold`, never `credit`.
- **Before sweeping:** the deposit contract calls Assay's on-chain `get_safety(asset)` registry and refuses to move
  a flagged asset, even if the daemon got it wrong.

Assay's own deploys and transaction hashes belong to Assay. They are not evidence for Manivard.

**[Plumbline](https://github.com/use-plumbline/plumbline)** is a linter for Soroban contracts. It runs in
[CI](.github/workflows/ci.yml) on `contracts/`, pinned at `v0.1.0`. The contract so far is the M1 spike (an admin and a
`balance` view), so a passing run says little about the safety of the sweep and refund code to come. That tag has three rules: `missing-auth`, `panic-in-contract` and
`unchecked-arithmetic`. It is a linter, not an audit.

## Earlier work

Built by the same author before the hackathon window (Dec 14 2026 17:00 Lagos).

- **Assay** (https://github.com/use-assay/Assay): asset safety scanner, used as a dependency as described above.
- **Plumbline** (https://github.com/use-plumbline/plumbline): Soroban contract linter.
- **anti-ai-frontend-ui** (https://github.com/Fury03/anti-ai-frontend-ui, MIT): UI skill, vendored under
  `.claude/skills/` at commit `b11cbc7`.

## Pinned versions

| Tool | Version | Where it is pinned |
|---|---|---|
| Stellar CLI | 30.0.1 | `.github/workflows/ci.yml` (release binary, SHA-256 checked); check with `stellar --version` |
| soroban-sdk | 30.0.0 | `contracts/deposit/Cargo.toml` and `Cargo.lock` |
| Go | 1.22 or newer to build (`go.mod`); CI and staticcheck use 1.26 | `go.mod`, `.github/workflows/ci.yml` |
| staticcheck | 2026.2.2 | `.github/workflows/ci.yml` |
| Plumbline | v0.1.0 | `.github/workflows/ci.yml` |

The network runs Protocol 30 on testnet (RPC `getVersionInfo`). `go-stellar-sdk` and the JS SDK are not
dependencies yet; they get pinned when the watcher and SDK land.

Install the Stellar CLI from the prebuilt release binary
(https://github.com/stellar/stellar-cli/releases/tag/v30.0.1). `cargo install` works too but compiles for a long
time. soroban-sdk 30 builds a contract only through `stellar contract build`, not plain `cargo build`.

## Checks

```bash
go vet ./... && staticcheck ./... && go test ./...
cd contracts/deposit && cargo test && cargo clippy --all-targets -- -D warnings && stellar contract build
```
