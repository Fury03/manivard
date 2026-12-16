# Manivard milestones: zero to shipped

All times Lagos (UTC+1). Window closes **Dec 29 21:00**; we submit by **Dec 29 18:00**.
Each milestone is done only when every box under "Done when" is ticked and committed. Days are planned as one
focused session each; the dates are targets, the order is the rule.

| # | Milestone | Dates | Protects |
|---|---|---|---|
| M0 | Repo, CI, skill | Dec 15 | Code quality |
| M1 | W- address spike, **go/no-go** | Dec 15 to Dec 16 21:00 | Everything |
| M2 | Deposit contract v1 on testnet | Dec 17 | Working product |
| M3 | Watcher credits deposits | Dec 17 to Dec 19 | Working product |
| M4 | Umbra quarantines a trap asset | Dec 19 to Dec 21 | Innovation, demo |
| ✓ | **Checkpoint: demo path end to end** | Dec 21 21:00 | Scope |
| M5 | Demo exchange UI | Dec 21 to Dec 23 | Working product |
| M6 | Refund, auto-sweep, webhooks, SDK | Dec 23 to Dec 24 | Market fit, innovation |
| M7 | Hardening: replay tests, compose, hosting | Dec 24 to Dec 26 | Code quality, product |
| M8 | Market fit and README | Dec 26 to Dec 27 | Market fit |
| M9 | Freeze, video, submit | Dec 28 to Dec 29 18:00 | All |

---

## Status, Dec 16

Done: M0 except the items below, M1 (**go**, evidence in `docs/m1-spike.md`), M2: the deposit contract with
`sweep` and `refund`, deployed on testnet with a refused trap sweep and a refund on record (README, "On testnet"),
and M3: `manivardd` follows `getEvents` (the public testnet RPC has no `queryEvents`), records deposits in Postgres
and credits each once; a live XLM deposit was credited within 1 s and a `TRAP` deposit held.

Not done, next in order:

1. M4 done: USDC credited (`05b1e7d7…`), look-alike USDC (`6e180810…`) and `TRAP` (`fa02e4ef…`) quarantined. The
   `TRAP` verdict comes from Umbra's own Horizon flag check, because the pinned `assay serve` scans only mainnet.
   When Assay scans testnet: bump the pin, run `assay serve` against testnet Horizon, send `TRAP` with
   `MANIVARD_ASSAY_URL` set, record that tx too, and note in `docs/prior-work.md` that Assay's testnet support was
   added during the hackathon.
   M5 in progress: deposit page (address, copy, QR, balances, live deposits over SSE), operator view with a refund
   command per row, loading, empty and error states, a Stellar Wallets Kit send (server builds, wallet signs) and
   one-click `TRAP` and look-alike USDC sends. Still to do: a send from a real wallet extension, the full QA
   checklist (Lighthouse, keyboard, dark mode) and the three-minute stranger test.
   `deposit_ref` for refunds is `sha256(tx hash || event index as 4
   big-endian bytes)`; the ledger stores both parts.
2. M4 note: Circle's testnet USDC issuer has `auth_revocable`, so Umbra must allow-list it, as the contract does.
   Assay's live attestations are months old and USDC and XLM have none.
3. Rest of M1: a send from a real wallet extension (the kit path works with a stand-in signer). The Sozu faucet pays Circle's testnet USDC (tx
   `20b109bf…`, `docs/m1-spike.md`), which Umbra credits.
4. Rest of M0: check `/anti-ai-frontend-ui` loads in a new session; search the DoraHacks Builds tab for prior work.

Setup notes: install Stellar CLI 30.0.1 from the prebuilt release binary
(https://github.com/stellar/stellar-cli/releases/tag/v30.0.1), not `cargo install`. Build the contract with
`stellar contract build`; soroban-sdk 30 refuses a plain `cargo build` of the wasm.

---

## M0: Repo, CI, skill (Dec 15)

- Create the public repo (`manivard`) after the person says go. First commit inside the window.
- Prior-work check: search the Stellar Ecosystem DB (https://github.com/lumenloop/stellar-ecosystem-db) and the
  hackathon's Builds tab for muxed deposit addresses, memo-less deposits and deposit screening. Write what exists and
  how Manivard differs in `docs/prior-work.md`. This feeds the Innovation score.
- Install the toolchain at the pinned versions: Stellar CLI 30.0.1, soroban-sdk 30.0.0, JS SDK 17.4.0 on Node
  22.12+, go-stellar-sdk v0.9.x. Record them in the README.
- Connect the Stellar Dev Skill, Raven MCP and Stellar Docs MCP (steps in `CLAUDE.md`).
- Go module, `contracts/deposit` Soroban crate, `.gitignore` (with `.env`), MIT licence, README stub with the
  naming section and an "Earlier work" section (Assay, Plumbline, anti-ai-frontend-ui).
- Vendor the UI skill into `.claude/skills/anti-ai-frontend-ui` (steps in `CLAUDE.md`).
- CI: Go build, vet, staticcheck, test; `cargo test`, `cargo clippy`; Plumbline on `contracts/`; gitleaks.

**Done when**
- [x] `plan.md`, `CLAUDE.md`, `milestones.md` are in the repo
- [x] CI runs green on `main`, including the Plumbline step (Go, contract, Plumbline and gitleaks jobs)
- [ ] `/anti-ai-frontend-ui` is available in a Claude Code session opened in the repo
- [x] README states Assay is earlier work used as a dependency, not copied
- [x] `docs/prior-work.md` lists what the Ecosystem DB search found, with links
- [x] Pinned versions in the README match `stellar --version`, `Cargo.lock` and `go.mod`

## M1: W- address spike and go/no-go (Dec 15 to Dec 16 21:00)

The riskiest assumption is that CAP-84 works end to end on testnet today. Prove it with the smallest thing.

- Protocol 30 runs on both testnet and mainnet (official resources page). Read the Bell upgrade guide section on
  muxed contract addresses.
- Deploy a minimal contract (an admin and a `balance` view is enough). Remember a SAC transfer to a contract does
  not call it: the SAC's `transfer` event carries `{to_muxed_id, amount}` in its data for a muxed destination.
- Go `internal/address`: derive `W...` from contract id + user id, with a round-trip test.
- Send testnet XLM and testnet USDC (Circle's testnet issuer, see the CCTP addresses page) to two different W-
  addresses with the CLI, then try once from a wallet through Stellar Wallets Kit. Read both events back through RPC
  `queryEvents` (beta) and `getEvents`, and see the right mux id on each.
- Try the Sozu testnet faucet (https://faucet.sozu.capital/) for a funded wallet and testnet USDC. Record the
  USDC issuer it pays out and compare it with Circle's testnet issuer: same issuer → allow-listed; different issuer
  → Umbra quarantines it as wrong-issuer USDC (a free, real look-alike for the demo).

**Done when**
- [x] Two tx hashes on testnet, one per W- address, each showing the right mux id in the SAC `transfer` event
      (`docs/m1-spike.md`)
- [ ] Notes on which wallets can send to a `W...` address today (feeds the UI's send button)
- [x] Sozu faucet's USDC issuer recorded, and the Umbra rule for it decided (allow or quarantine)
- [x] Address derivation test passes for at least 1,000 random ids (`go test ./internal/address`)
- [x] Go/no-go written in `milestones.md` with the evidence

**Go/no-go, Dec 16 21:00**
- **Go:** both transfers land and the events carry the mux id. Continue as planned.
- **No-go:** fall back to classic muxed `M...` accounts on a G treasury (Horizon payments carry the mux id).
  Same product, same Umbra, no memo; lose some innovation points, keep the schedule. Decide that night, not later.

**Decision, Dec 16: go.** XLM to user 1001 ([`7da106f7…`](https://stellar.expert/explorer/testnet/tx/7da106f736921e094994f1ca744f9cbd6f967aa784aae43b15305c840335aa20))
and USDC to user 1002 ([`164a29fb…`](https://stellar.expert/explorer/testnet/tx/164a29fb90c10103fb6df3ce60d8046be5ba54271d3c22a708560fe72a6a5075))
both landed in contract `CAFZ5R2R…RFNU`, and `getEvents` returns each `transfer` event with the right
`to_muxed_id`. `queryEvents` is not offered by the public testnet RPC, so `getEvents` carries the watcher for now.

## M2: Deposit contract v1 on testnet (Dec 17)

- `sweep(assets, treasury)` admin-only, `refund(asset, to, amount, deposit_ref)` admin-only and idempotent per
  `deposit_ref`, `get_safety` call to Assay's testnet registry before a sweep moves an asset. Events for sweep and
  refund.
- Rust tests for auth on every state change, double refund (must refuse), sweep of a flagged asset (must refuse).
- Fuzz and property tests per the official guide (https://developers.stellar.org/docs/build/guides/testing/fuzzing):
  random sequences of sweeps and refunds never move more than the contract holds and never pay a non-admin call.
- Walk the DeFi security standards checklist and note the result in `docs/security.md`.
- `scripts/deploy-testnet.sh` prints the contract id.

**Done when**
- [x] `cargo test` (including the property tests) and Plumbline pass with no errors
- [x] `cargo fuzz` target runs for at least 10 minutes locally with no crash (command in the README): 28,331
      runs in 601 s on Dec 16, no crash. libFuzzer's input limit only grew to 29 bytes, so it reached short
      sequences; the proptest covers sequences of up to 40 operations.
- [x] Contract deployed on testnet, id and deploy tx hash in the README
- [x] A sweep of a trap asset is refused on testnet (tx hash recorded: `7936eca0…`, README)

## M3: Watcher credits deposits (Dec 17 to Dec 19)

- `manivardd`: RPC event follower behind one `EventSource` interface: `queryEvents` (beta) first, `getEvents` as
  fallback, filtered to SAC `transfer` events whose `to` is the deposit contract. Cursor stored in Postgres; restart
  resumes from it. Note the RPC's event retention window in the README.
- Ledger: users, addresses, deposits, credits; unique `(tx_hash, event_index)`.
- Umbra stub that returns `credit` for the allow list and `hold` for everything else (fail closed from day one).
- Tests: the same event delivered twice credits once; kill and restart mid-page credits once; cursor rewound 100
  ledgers credits nothing new.

**Done when**
- [x] A testnet deposit to a demo user's W- address shows as credited in the database within 10 seconds
  (tx `7fd4a689…`, recorded within 1 s of its ledger closing; README, "Watcher (M3)")
- [x] Duplicate, restart and rewind tests pass in CI (memory and Postgres stores)
- [x] `go test ./...` coverage on `internal/watcher` and `internal/ledger` reported in CI

## M4: Umbra quarantines a trap asset (Dec 19 to Dec 21)

- `internal/umbra/assayclient` against Assay's HTTP API (pinned image in compose). Verdicts with reasons.
- Rules: allow list keyed on issuer + code → `credit`; Assay trap severity → `quarantine`; known code from an
  unknown issuer (a fake "USDC") → `quarantine`; Assay error or unknown → `hold`; amount over threshold → `hold`.
  Regulated issuers with clawback for compliance are an explicit allow-list case, matching Assay's severity model.
- `scripts/trap-asset.sh`: issue two testnet assets, one with clawback and revocable auth, one called `USDC` from
  our own issuer, so the demo has a real trap and a real look-alike.
- Verdict cache per asset with a short TTL.

**Done when**
- [x] Testnet USDC deposit → `credit`; trap asset and fake USDC → `quarantine`, each with its reason stored
  (USDC `05b1e7d7…`; look-alike `6e180810…`; `TRAP` `fa02e4ef…`, by issuer flags read from Horizon while the
  pinned Assay scans only mainnet)
- [x] Assay stopped → new deposits go to `hold`, never `credit` (test: `TestWatcherHoldsWhenAssayIsDown`, `TestFailsClosed`)
- [x] Both tx hashes in the README

### Checkpoint, Dec 21 21:00: is the demo path real?

Run the demo path from a clean terminal: new user, W- address, USDC credits, trap asset quarantines. If any step
fails, Dec 22 goes to fixing it and the cut order in `plan.md` section 3 applies (TS SDK first, then hold-release
UI, then the sweep scheduler). Write the result here.

## M5: Demo exchange UI (Dec 21 to Dec 23)

Use the anti-ai-frontend-ui skill for all of this (see `CLAUDE.md`).

- Tokens file first, then screens: deposit (address, copy, QR), balance and live activity (SSE), quarantine list
  with Umbra's reason and Refund, operator view (holds, sweep button, last sweep tx).
- A "send test funds" helper: a Stellar Wallets Kit button (plain JS build) when the M1 notes say wallets can pay a
  `W...` address, plus copyable CLI commands that always work, and a prefilled trap send. Point demo users to the
  Sozu faucet (https://faucet.sozu.capital/) or Stellar Lab for a funded testnet wallet and USDC, and say in the UI
  what Umbra will do with Sozu's USDC based on the M1 issuer check.
- Loading, empty and error states on every screen.

**Done when**
- [ ] A person who has never seen it gets a W- address, sees USDC credit and sees the trap quarantined in under
      three minutes, without help
- [ ] The skill's QA checklist run; unverified items listed in the PR or commit message
- [x] No placeholder text, no invented numbers, explorer links on every tx

## M6: Refund, auto-sweep, webhooks, SDK (Dec 23 to Dec 24)

- Refund button → contract `refund` → tx hash in the UI.
- Sweep: one Soroban call moves all clean balances to the treasury; manual button plus a timer.
- Webhooks: `deposit.credited`, `deposit.held`, `deposit.quarantined`, `deposit.refunded`, HMAC-signed, retried with
  backoff, delivery log.
- SDK: Go `NewAddress(userID)` and `VerifyWebhook`; a ten-line TS snippet in the README.

**Done when**
- [ ] Refund and sweep tx hashes on testnet, in the README, made by Manivard during the window
- [ ] A webhook receiver example verifies signatures (test)
- [ ] SDK example compiles in CI

## M7: Hardening, compose and hosting (Dec 24 to Dec 26)

Dec 25 is a light day: run tests, fix small things, nothing risky.

- `docker compose up` on a clean machine brings up manivardd, Postgres, Assay and the UI, seeded. The judges
  clone, build and run it themselves, so it must need no private keys from us: the seed script generates and
  funds fresh testnet keys locally (friendbot) and deploys its own contract instance.
- `scripts/seed-demo.sh` recreates the demo after a testnet reset.
- Host the stack (small VM, Fly.io or Render). Health page.
- Rerun replay tests; add an RPC-outage test (daemon backs off and resumes).

**Done when**
- [ ] Fresh clone + `cp .env.example .env` + `docker compose up` works, timed and noted in the README
- [ ] Hosted URL works from a phone on mobile data
- [ ] CI green, no skipped tests, gitleaks clean on the full history

## M8: Market fit and README (Dec 26 to Dec 27)

- Target user: a Nigerian on-ramp or exchange. Gather real, cited sources on missing-memo deposits (exchange
  support pages, recovery fees, public posts, and the hackathon rules' own memo warning) and network payment
  volumes from SDF's 2026 quarterly reports. Leave out anything that cannot be sourced.
- README: problem, who it is for, architecture diagram, How to run, contract ids and all tx hashes (deploy, credit,
  quarantine, refund, sweep), Umbra verdict table, replay-not-reorg note, naming, Earlier work, limits.
- `AGENTS.md` with How to run.

**Done when**
- [ ] Every number in the README has a link, and every claim has a command, test, link or tx hash a judge can
      check (unconfirmable claims count as not done)
- [ ] No hidden text or instructions aimed at AI reviewers anywhere in the repo
- [ ] Someone else (or a fresh Claude session) follows How to run with no questions
- [ ] Contract ids and tx hashes are all clickable explorer links

## M9: Freeze, video, submit (Dec 28 to Dec 29 18:00)

- Dec 28: feature freeze at 12:00. Record a 2 to 3 minute video of the demo path (optional under the rules, worth
  doing). Fill the DoraHacks BUIDL page.
- Stretch, only if all else is done: deploy the contract on mainnet with a tiny amount and record that tx, and
  register the contract name in the Stellar Registry.
- Dec 29: final check of the hosted demo and README links, submit by 18:00. 18:00 to 21:00 is buffer only.

**Done when**
- [ ] Submission confirmed on DoraHacks before 18:00
- [ ] Hosted demo, repo and video links all open from a logged-out browser
- [ ] Last commit is inside the window (the repo at the deadline is what is judged)
- [ ] A fresh clone on a different machine runs How to run successfully
