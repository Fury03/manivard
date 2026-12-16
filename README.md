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
[CI](.github/workflows/ci.yml) on `contracts/`, pinned at `v0.1.0`. The contract has no code yet, so a passing run
says nothing about its safety so far. That tag has three rules: `missing-auth`, `panic-in-contract` and
`unchecked-arithmetic`. It is a linter, not an audit.

## Earlier work

Built by the same author before the hackathon window (Dec 14 2026 17:00 Lagos).

- **Assay** (https://github.com/use-assay/Assay): asset safety scanner, used as a dependency as described above.
- **Plumbline** (https://github.com/use-plumbline/plumbline): Soroban contract linter.
- **anti-ai-frontend-ui** (https://github.com/Fury03/anti-ai-frontend-ui, MIT): UI skill, vendored under
  `.claude/skills/` at commit `b11cbc7`.

## Pinned versions

To be confirmed against `stellar --version`, `Cargo.lock` and `go.mod` (see milestones.md M0).
