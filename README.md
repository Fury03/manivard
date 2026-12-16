# Manivard

Manivard gives every user of an exchange or on-ramp their own Stellar deposit address (a CAP-84 muxed contract
address, `W...`), so deposits need no memo. A Go watcher credits each deposit, and **Umbra** decides whether to
credit, hold, quarantine or refund it based on Assay's asset safety verdict.

*Manivard watches every deposit. Umbra casts out the bad ones.*

Status: early scaffold. Only `W...` address derivation works (`go test ./internal/address`). No watcher, contract
or UI yet, and nothing has been sent on testnet.

## Naming

- **Manivard** = Máni (the Norse moon) + vörðr (guardian): "moon guardian."
- **Umbra** = the darkest part of a shadow, where bad deposits are held.

## Earlier work

Built by the same author before the hackathon window (Dec 14 2026 17:00 Lagos). None of their code is copied here.

- **Assay** (https://github.com/use-assay/Assay): asset safety scanner. Manivard calls it through its HTTP API and
  its on-chain `get_safety` registry. Assay's own deploys and tx hashes are not Manivard's evidence.
- **Plumbline** (https://github.com/use-plumbline/plumbline): contract checks, run in CI.
- **anti-ai-frontend-ui** (https://github.com/Fury03/anti-ai-frontend-ui, MIT): UI skill, vendored under
  `.claude/skills/` at commit `b11cbc7`.

## Pinned versions

To be confirmed against `stellar --version`, `Cargo.lock` and `go.mod` (see milestones.md M0).
