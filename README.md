# Manivard

Manivard gives every user of an exchange or on-ramp their own Stellar deposit address (a CAP-84 muxed contract
address, `W...`), so deposits need no memo. A Go watcher credits each deposit, and **Umbra** decides whether to
credit, hold, quarantine or refund it based on Assay's asset safety verdict.

*Manivard watches every deposit. Umbra casts out the bad ones.*

Status: early. Working on testnet: `W...` deposit addresses, and a deposit contract whose `sweep` moves clean assets
to a treasury and refuses the rest, and whose `refund` returns a deposit once. Not built yet: the watcher that credits
deposits, Umbra's verdicts, webhooks and the UI. The contract is not audited; see [docs/security.md](docs/security.md).

## On testnet

Everything here was made by Manivard on Dec 16 2026 and can be checked on the explorer. Assay's registry is listed
only as a dependency the contract calls; its deploys are not Manivard's.

**Deposit contract (M2):**
[`CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K`](https://stellar.expert/explorer/testnet/contract/CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K),
deployed with `scripts/deploy-testnet.sh` (registry `CBK4FBIH…XQ73`, `max_severity` 1, `max_age_secs` 86400).

| Step | Tx |
|---|---|
| Upload wasm | [`efe2c2ef…`](https://stellar.expert/explorer/testnet/tx/efe2c2ef54b7c488e8849b73b4c66784e9f334a11b92c52e5c3126f2df2c7358) |
| Deploy | [`c00c77dd…`](https://stellar.expert/explorer/testnet/tx/c00c77dd2d3299289d59dd3dbbe69bd576b3a9193fbe40d83f534011663821d4) |
| Allow-list native XLM | [`d18f643d…`](https://stellar.expert/explorer/testnet/tx/d18f643d3f949b33925e2124464c3f912d043d4e9301bce64afe3c856eb7645a) |
| Allow-list Circle testnet USDC | [`cdee173a…`](https://stellar.expert/explorer/testnet/tx/cdee173a7dc0d7a12a87f25f614cb59bcab3a389e6b4f45f1d7d04a34b668221) |
| 100 `TRAP` (issuer has clawback and revocable auth) to user 2001's `W...` address | [`2fdc08d6…`](https://stellar.expert/explorer/testnet/tx/2fdc08d6f0dee203716b6f1e43ee080eea5df8f48f284b53dbe238e13f1c4047) |
| 2 USDC to user 2002's `W...` address | [`3c1fc8a9…`](https://stellar.expert/explorer/testnet/tx/3c1fc8a900103ded3c85471b445a3e11ca7e972ff03fd4db5b0bf0b498dc7863) |
| One `sweep` of USDC and `TRAP`: USDC swept to the treasury, `TRAP` refused (reason 2, not attested) and left in the contract | [`7936eca0…`](https://stellar.expert/explorer/testnet/tx/7936eca099e4cc88101f3f180590315f15fbb64011a4a04e73d1a8fa28eceeb7) |
| `refund` of the `TRAP` deposit to its sender | [`5007665b…`](https://stellar.expert/explorer/testnet/tx/5007665bc6e16c465e853d6e17972342ccf375b9a11f7101c5c3df692d3f30b4) |

A second refund with the same `deposit_ref` fails in simulation with `AlreadyRefunded` (error 3), so it never
reaches the network. `deposit_ref` is `sha256(tx hash || event index as 4 big-endian bytes)` of the deposit's
`transfer` event: `e3c66fa8…cf1f` for the `TRAP` deposit above.

Accounts: admin `GB46T7SM…74RJ`, treasury `GAG5TPMU…LXZP`, `TRAP` issuer `GBG7MG3C…6K6K`.

**M1 spike** (a minimal admin-and-balance contract): `CAFZ5R2R…RFNU`, XLM and USDC deposits to two `W...`
addresses. Details and hashes in [docs/m1-spike.md](docs/m1-spike.md).

## Naming

Both names describe what the parts do.

- **Manivard** joins Máni, the moon in Norse myth, with vörðr, a guardian or watcher: "moon guardian". I chose it
  for the part that keeps watch. It watches every deposit sent to a `W...` address and records whose it is.
- **Umbra** is the darkest part of a shadow. I chose it for the part that holds back bad deposits: a quarantined
  asset is kept out of the user's balance and is never swept to the treasury.

## How I use Assay and Plumbline

I built both before this hackathon. Manivard depends on them and copies none of their code. Plumbline runs in CI,
and the deposit contract calls Assay's on-chain registry. The daemon's HTTP check is not built yet.

**[Assay](https://github.com/use-assay/Assay)** answers one question about a Stellar asset: can its issuer take or
freeze the tokens after you hold them? Umbra needs that answer for every deposit, and Manivard asks it twice:

- **Before crediting (not built yet, M4):** the daemon calls a self-run `assay serve` over its HTTP API. An error or
  an unknown asset means `hold`, never `credit`.
- **Before sweeping (built):** the deposit contract calls Assay's on-chain `get_safety(asset)` and refuses to move an
  asset with no attestation, a stale one, high severity, or an issuer that can freeze or claw back, even if the
  daemon got it wrong. Assets the admin allow-lists, such as Circle's USDC, whose issuer keeps a freeze power,
  skip that check. The contract declares only this one call (`contracts/deposit/src/registry.rs`), because Assay's
  `assay-gate` crate builds on soroban-sdk 29 and the contract on 30.

Assay's own deploys and transaction hashes belong to Assay. They are not evidence for Manivard.

**[Plumbline](https://github.com/use-plumbline/plumbline)** is a linter for Soroban contracts. It runs in
[CI](.github/workflows/ci.yml) on `contracts/`, pinned at `v0.1.0`. It passes on the deposit contract. That tag has three
rules: `missing-auth`, `panic-in-contract` and `unchecked-arithmetic`. It is a linter, not an audit.
`.plumbline.toml` excludes one test-only file, `src/model.rs`, which never ships in the wasm.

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

`cargo test` includes the property test (256 random operation sequences). The same model runs under `cargo-fuzz`,
which needs nightly Rust and `cargo install --locked cargo-fuzz`:

```bash
cd contracts/deposit && cargo +nightly fuzz run sweep_refund -- -max_total_time=600
```
