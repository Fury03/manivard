# Manivard milestones: zero to shipped

All times Lagos (UTC+1). Window closes **Dec 29 21:00**; we submit by **Dec 29 18:00**.
Each milestone is done only when every box under "Done when" is ticked and committed. Days are planned as one
focused session each; the dates are targets, the order is the rule.

| # | Milestone | Dates | Status |
|---|---|---|---|
| M0 | Repo, CI, skill | Dec 15 | Done (two small items open) |
| M1 | W- address spike, **go/no-go** | Dec 15 to Dec 16 | **Go** |
| M2 | Deposit contract v1 on testnet | Dec 16 | Done |
| M3 | Watcher records deposits | Dec 16 | Done |
| M4 | Umbra quarantines a trap asset | Dec 16 to Dec 17 | Done: `TRAP` and look-alike USDC quarantined on testnet; Assay v0.1.0 answers for testnet assets |
| M5 | Financial core: intents, lifecycle, journal, decision records | Dec 17 to Dec 19 | Done Dec 17: lifecycle table enforced by Postgres, balanced append-only journal, payment intents, replayable decisions |
| M6 | Events: outbox, signed webhooks, retries; Go SDK | Dec 19 to Dec 21 | Done Dec 17: outbox, signed webhooks with retries and failure tasks, `sdk/go`, refund and sweep recording checked against the chain |
| ✓ | **Checkpoint: the core is real** | Dec 21 21:00 | |
| M7 | Reconciliation and the marketplace demo (three cases) | Dec 21 to Dec 23 | Done: all three cases pass locally and on the hosted pair (Dec 17) |
| M8 | Manivard Intelligence (anomalies, explanations, NL questions) | Dec 23 to Dec 24 | Built and checked Dec 17 |
| M9 | Hardening, compose, hosting, docs | Dec 25 (light) to Dec 26 | In progress: hosted on Fly; `docker-compose.yml` and `scripts/seed-demo.sh` written, compose image builds not yet run end to end |
| M10 | **Sleek UI and a flawless judge first run** (protected time) | Dec 26 to Dec 27 | |
| M11 | Freeze, video, submit | Dec 28 to Dec 29 18:00 | |

If time runs short, cut **intelligence first, then trim reconciliation, never the core** (order in `plan.md`
section 7). The core in `plan.md` section 0 never moves, and M10's polish time is never spent on features.
Target: 93+, checked against `plan.md` section 6.

---

## Status, Dec 16

Done: M0 except the items below, M1 (**go**, evidence in `docs/m1-spike.md`), M2: the deposit contract with
`sweep` and `refund`, deployed on testnet with a refused trap sweep and a refund on record (README, "On testnet"),
and M3: `manivardd` follows `getEvents` (the public testnet RPC has no `queryEvents`), records deposits in Postgres
and credits each once; a live XLM deposit was credited within 1 s and a `TRAP` deposit held.

Not done, next in order:

1. M4 done: USDC credited (`05b1e7d7…`), look-alike USDC (`6e180810…`) and `TRAP` (`fa02e4ef…`) quarantined, then
   `TRAP` quarantined again with Assay as the evidence source (`30610f9c…`, `assay serve` v0.1.0 on testnet, policy
   `manivard-testnet` v2, Horizon flags as the fallback). Assay's testnet support was added during the hackathon,
   noted in `docs/prior-work.md`.
   M5 done: lifecycle, journal, payment intents and decision records; a live intent payment (`6a57a125…`) went
   `paid` with one balanced entry.
   UI so far: deposit page (address, copy, QR, balances, live deposits over SSE), operator view with a refund
   command per row, loading, empty and error states, a Stellar Wallets Kit send (server builds, wallet signs) and
   one-click `TRAP` and look-alike USDC sends. QA checklist run on these screens on Dec 16 (`docs/ui-qa.md`):
   Lighthouse 100 in all four categories on mobile and desktop (96 best practices on the missing-account page),
   axe clean in light and dark, keyboard pass, 320 to 1440 px sweep with touch sizes. Still open for M10: a send
   from a real wallet extension, a real phone, a screen reader, and the stranger tests.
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
- [x] `/anti-ai-frontend-ui` is available in a Claude Code session opened in the repo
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
- [x] Notes on which wallets can send to a `W...` address today (feeds the UI's send button)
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
  pinned Assay scanned only mainnet; with Assay as the evidence: `30610f9c…`)
- [x] Assay stopped → new deposits go to `hold`, never `credit` (test: `TestWatcherHoldsWhenAssayIsDown`, `TestFailsClosed`)
- [x] Both tx hashes in the README

## Remaining plan after the Dec 16 strategy change

The strategy in `plan.md` ("Intelligent Deposit Infrastructure") is mapped onto the work that is left. M0 to M4 stand
as built. The demo-exchange UI work already done (deposit page, operator view, SSE, wallet send, one-click trap
sends) is kept: it becomes the operator console and the customer top-up path. Its open QA items move to M9.

Order rule: **core before reliability before intelligence.** Each milestone ends with a working, tested result.

## M4 (finish): Assay evidence on testnet (done Dec 16)

- When Assay scans testnet: bump the pin, run `assay serve` against testnet Horizon, send `TRAP` with
  `MANIVARD_ASSAY_URL` set, record the tx, and note in `docs/prior-work.md` that Assay's testnet support was added
  during the hackathon (in Assay's repo).

**Done when**
- [x] A `TRAP` quarantine whose evidence source is Assay, tx in the README
- [x] The Horizon flag check stays as a fallback and is named as the evidence source when used

## M5: Financial core: intents, lifecycle, journal, decisions (Dec 17 to Dec 19)

- Write `docs/deposit-lifecycle.md` first: states, allowed transitions with their actor, the seven invariants
  (`plan.md` 3.2), payment-intent matching rules (3.1), the account model (3.3). Code and tests follow the doc.
- Payment intents: `POST /v1/payment-intents` and `GET /v1/payment-intents/{id}`; one W- address per intent from a
  separate mux-id range; expiry; exact, under, over, wrong-asset, late and unknown-mux handling.
- `internal/deposits/lifecycle`: the state machine; the only code allowed to change a deposit's state.
  The watcher now stops at `detected` / `attributed` and hands over; crediting moves behind the lifecycle.
- Journal: `journal_entries` and `journal_lines` (append-only, no UPDATE or DELETE grants), balances rebuilt as a
  projection, a migration that posts opening entries for deposits already credited on testnet.
- Decision records: `policy_id`, `policy_version`, evidence source, `evidence_hash`, `evidence_fetched_at`,
  `reason_codes`; the policy as a versioned file in the repo.

**Done when**
- [x] A real testnet USDC payment to an intent's W- address marks the intent `paid` and posts one balanced entry
      (tx in the README)
- [x] Tests: 100x replay gives one credit; every journal entry balances; balances equal the projection; an illegal
      transition is refused; expired, under- and overpaid intents; unknown mux id stays `unattributed`;
      concurrent deposits for several customers
- [x] Re-evaluating a stored decision with its recorded policy version and evidence gives the same verdict (test)
- [x] Stale or missing evidence gives `held`, never `verified` (test)

## M6: Events, webhooks and the Go SDK (Dec 19 to Dec 21)

- Outbox table written in the same transaction as every state change; dispatcher with HMAC-SHA256 signatures over
  timestamp and body, exponential backoff, a delivery record per attempt, a retry limit that opens a reconciliation
  task.
- `POST /v1/webhook-subscriptions`; event ids for receiver de-duplication.
- `sdk/go`: `CreatePaymentIntent`, `GetDeposit`, `VerifyWebhook`, `NewAddress(userID)`; an example that compiles in
  CI.

**Done when**
- [x] Kill the dispatcher mid-delivery and restart: every event delivered, none lost, receivers see duplicates only
      with the same event id (test)
- [x] A credit with a dead webhook endpoint stays credited; deliveries recorded as failed (test)
- [x] SDK example verifies a real signed webhook in a test

### Checkpoint, Dec 21 21:00: is the core real?

From a clean terminal: create an intent, pay it on testnet, see it credited once with a journal entry and a
delivered `deposit.credited` webhook; pay with `TRAP` and see it quarantined with a decision record. If any step
fails, Dec 22 goes to fixing it and the cut order in `plan.md` section 7 applies (intelligence first). Write the
result here.

## M7: Reconciliation and the marketplace demo (Dec 21 to Dec 23)

- `internal/reconciliation`: compare chain (contract balances read by simulating the asset's `balance`; re-reading events is not built), observed,
  recorded, credited and delivered; typed tasks; idempotent re-drive only; operator view of open tasks.
- `examples/marketplace`: Kettle & Kiln, a standalone multi-seller marketplace (own database, buyers, sellers, admin), built on the Go SDK: checkout creates an intent,
  shows the W- address and QR, receives webhooks, marks the order paid only on a verified event. A switch to take its webhook endpoint down.
- The three demo cases scripted end to end (`scripts/demo-*.sh`) so a judge can run each one.
- Sweep through the lifecycle: the operator reports the sweep (`POST /v1/treasury/sweeps`, or the console's Treasury
  page; a scheduler is not built), Manivard confirms it against the contract's `swept` event, and posts its journal entry and a `treasury.swept` event; the on-chain `get_safety` gate still refuses flagged assets.

**Done when**
- [x] Case 1 success, case 2 quarantine and refund, case 3 webhook down then recovered, each with testnet tx hashes
      in the README
- [x] Reconciliation finds a planted `credited_not_delivered` and a `verified_not_credited` and closes them safely
      (tests: `internal/reconciliation`)

## M8: Manivard Intelligence (Dec 23 to Dec 24)

Optional layer, read-only. Cut in the order given in `plan.md` section 7 if behind.

- `docs/intelligence.md`: the anomaly rules, the tool catalogue with input schemas, the read-only and no-SQL
  rules, the citation rule, and what happens with no API key.
- Anomaly rules (at least: webhook failure rate, verification-pending too long, observed-not-credited, quarantine
  spike, repeated payments to one intent), each with window, threshold, affected count and evidence links.
- Explanations: deterministic summary of a deposit's records; optional LLM rephrasing that cites record ids.
- NL questions over the fixed read-only tool catalogue.
- Deposit Intelligence Centre page in the operator console (health, risk, operations, assistant), built with the
  anti-ai-frontend-ui skill.

**Done when**
- [x] In demo case 3 the webhook-failure anomaly fires with the right count and links
- [x] "Explain this payment and show the evidence" returns the decision record, policy version, journal entry and
      deliveries for a real deposit (Dec 17, local stack, deposit 3 of the dev contract: `docs/intelligence.md`)
- [x] Tests: no tool writes; every cited id in an answer exists; with no API key everything except NL questions and
      rephrasing still works (`internal/intelligence/...`, `internal/api/intelligence_test.go`)

## M9: Hardening, compose, hosting, docs (Dec 25 light, to Dec 26)

- `docker compose up` on a clean machine: manivardd, Postgres, Assay, operator console, marketplace. No keys of
  ours: `scripts/seed-demo.sh` generates and funds testnet keys locally and deploys its own contract instance.
- Host the stack; health page; backup RPC provider.
- README: thesis and five questions, architecture diagram (from `plan.md` section 2), How to run, the three demo
  cases with tx hashes, "Checks" with measured metrics from tests, naming, Earlier work, limits, roadmap stages.
  `AGENTS.md` mirrors How to run. Market sources cited.

**Done when**
- [ ] Fresh clone + `cp .env.example .env` + `docker compose up` works, timed and noted in the README
- [x] Hosted URL works from a phone on mobile data (tested by the owner on a phone, Dec 23)
- [x] CI green, no skipped tests (a CI step fails on any skip except the two live-service tests), gitleaks clean on the full history (CI scans it)
- [x] Every number in the README has a link or comes from a test a judge can run (recounted Dec 23: the 87-line and 40-line
      figures re-measured and still hold; timings name the run they come from)
- [x] No hidden text or instructions aimed at AI reviewers anywhere in the repo

## M10: Sleek UI and a flawless judge first run (Dec 26 to Dec 27, protected)

Every screen built in M5 to M8 already uses the anti-ai-frontend-ui skill; this milestone is the pass that makes the
whole product feel finished. No new features. Screens: operator console (deposits, deposit detail with lifecycle
timeline, decision record and journal lines, Intelligence Centre, reconciliation tasks), customer top-up page, and
the marketplace example.

- Run the skill's full workflow again on every screen: tokens only from `web/static/tokens.css`, no AI tells
  (`references/ai-tells.md`), plain copy (`references/copywriting.md`), data-dense type rules
  (`references/apps-and-dashboards.md`), meaningful motion only (a deposit moving through its states live).
- Open items carried from the earlier UI work: a send from a real wallet extension, Lighthouse, keyboard, dark mode,
  the 320 to 430 px sweep with touch sizes forced.
- First-run path for a judge: README top section → one command → console opens with a short "Try it" panel that
  runs the three demo cases in order; each step says what just happened on-chain with an explorer link.
- Empty, loading and error states on every screen, written as next steps ("Assay is not reachable, so new deposits
  are held. Start it with ...").

**Done when**
- [x] The skill's QA checklist is run on every screen and the results are in `docs/ui-qa.md`, with what was not
      verified
- [x] Lighthouse on the production build: Performance, Accessibility and Best Practices each 95 or higher (local builds, Dec 23:
      shop pages 99 to 100; console mobile preset 96 to 97 on performance, `docs/ui-qa.md` section 6; hosted not run)
- [x] No console errors or warnings on any screen; no horizontal scroll from 320 px up (900 page loads, `docs/ui-qa.md` section 7;
      pages behind form submissions were not crawled)
- [x] Every action responds within 100 ms (optimistic state or a visible pending state); live deposit updates land
      within 2 s of the ledger closing (console actions timed, `docs/ui-qa.md` section 8; the shop's actions are page loads
      and Refund was not timed)
- [ ] Two people who have never seen Manivard run the three demo cases from the README alone, each in under 10
      minutes total, without asking a question; their stumbles are fixed and noted
- [ ] A fresh clone on a second machine goes from `git clone` to the console in under 5 minutes, timed

## M11: Freeze, video, submit (Dec 28 to Dec 29 18:00)

- Dec 28: feature freeze at 12:00. Record a 2 to 3 minute video of the three demo cases and one explanation. Fill
  the DoraHacks BUIDL page. The page and the video open with the `W...` addresses (CAP-84 muxed contract
  addresses on Protocol 30), the core idea, before anything layered on top.
- Dec 28 morning: run every check in `plan.md` section 6 ("What 93+ needs") and fix what fails before the freeze.
- Stretch only if all else is done: tiny mainnet deploy of the contract; Stellar Registry name.
- Dec 29: final check of the hosted demo and README links, submit by 18:00. 18:00 to 21:00 is buffer only.

**Done when**
- [ ] Submission confirmed on DoraHacks before 18:00
- [ ] Hosted demo, repo and video links all open from a logged-out browser
- [ ] Last commit is inside the window (the repo at the deadline is what is judged)
- [ ] A fresh clone on a different machine runs How to run successfully
