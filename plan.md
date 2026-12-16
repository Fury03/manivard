# Manivard: build plan

**Hackathon:** Stellar Hacks: Full Orbit (DoraHacks, SDF-sponsored, $10k paid in XLM, open theme)
**Window:** Dec 14 2026 17:00 to Dec 29 2026 21:00, Lagos time (UTC+1). The DoraHacks countdown is the official
clock and late entries are refused. Only work done in the window is scored, and **the repo as it stood at the
deadline is what gets judged.**
**Builder:** solo, Lagos. GitHub `Fury03`. **Target:** 93+ on the judges' scale.

> **Manivard: intelligent deposit infrastructure for Stellar.**
> Every customer and every payment gets its own CAP-84 muxed contract address (`W...`, Protocol 30): no memos.
> Know who paid. Know what they paid for. Know whether the deposit can be trusted. Know what happens next.
>
> Manivard watches every deposit. Umbra casts out the bad ones.

Strategy adopted Dec 16 ("Intelligent Deposit Infrastructure"). M0 to M4 were built on the earlier plan and stay;
this file now describes where the remaining work goes, layered on the core in section 0. Status lives in `milestones.md`.

---

## 0. The core does not move

The strategy below is **added on top** of the original plan. None of these change, and any session that finds
itself trading one away for a strategy feature has drifted:

1. Muxed contract addresses (`W...`, CAP-84) per customer, and now also per payment intent.
2. The Go watcher reading SAC `transfer` events, idempotent on `(tx_hash, event_index)`, replay-tested.
3. Umbra fails closed, with Assay's HTTP API as evidence **and** the deposit contract's on-chain `get_safety` check
   before every sweep.
4. One-call `sweep` of clean balances to the treasury and idempotent `refund` of quarantined deposits.
5. A hosted demo, plus `docker compose up` that works from a fresh clone with no keys of ours.
6. Verifiable proof only: contract ids and tx hashes Manivard made in the window, as explorer links; Assay's deploys
   are Assay's.
7. CI with Plumbline on the contract, gitleaks, clippy, staticcheck, Postgres replay tests.
8. The anti-ai-frontend-ui skill for every screen.
9. Assay used as a dependency, never copied, and disclosed under Earlier work.

---

## 1. Product thesis

Manivard gives Stellar applications programmable deposit attribution, verification, monitoring, reconciliation and
event-driven orchestration. It is a financial system first. Its intelligence comes from reliable transaction data,
deterministic verification, reconciliation and explainable automation; AI makes that easier to understand and never
stands in for it.

Every feature has to answer one of five questions for a deposit:

| Question | Capability | Subsystem |
|---|---|---|
| Who sent it? | Deposit attribution (W- address → customer) | Deposit Engine |
| What is it for? | Payment intent matching (W- address → order, amount, expiry) | Deposit Engine |
| Is it acceptable? | Umbra verification against a versioned policy, with Assay evidence | Umbra Engine |
| Was it processed correctly? | Journal, invariants, reconciliation | Ledger, Reconciliation Engine |
| What happens next? | Durable events, signed webhooks, recovery | Event Engine |

If a feature answers none of them, it is out of scope.

### The problem

A marketplace or fintech on Stellar has to receive payments, know which customer and which order each one belongs
to, refuse unsafe assets, credit balances exactly once, tell its own backend, and keep an auditable record. Built by
hand, that goes wrong in familiar ways: shared addresses and lost memos, duplicate credits, missed transactions,
failed webhooks that nobody notices, unsafe assets accepted, inconsistent states and slow investigations. The
hackathon's own rules show the memo half of it: "If you give an exchange deposit address, you must include the
correct memo ... A prize sent to the address and memo you provided will not be sent again if it is lost." And the
Resources page shows the asset half: "Some assets are allowlisted or have clawback enabled ... always verify the
issuer as well as the asset code."

Manivard makes deposit processing **observable, verifiable, recoverable and programmable** behind one API.

### Who it is for

Primary customer: **developers** integrating deposit processing through the API and Go SDK, with the operator console
for the people who run the payments. Any application that accepts blockchain payments has the same underlying
problem (exchanges, marketplaces, remittance, subscription and agent platforms); none of them needs Manivard to
understand the rest of its business. Manivard supports Stellar only, with explicit allow lists, and does not claim to
be universal.

Beachhead: **Stellar fintechs and marketplaces** (a Nigerian on-ramp or exchange remains the worked example for
market numbers). Payment platforms, subscription platforms and agent platforms are the next segments, named in the
README as direction only. No industry verticals in the hackathon build.

---

## 2. Architecture

Six cooperating subsystems on Stellar, Soroban and Assay. The financial core runs with the intelligence layer
switched off; nothing in detection, verification, crediting or webhook delivery depends on an AI provider.

| Subsystem | Owns | Package (existing → planned) |
|---|---|---|
| **Deposit Engine** | W- address registration, payment intents, observation, normalisation, attribution, asset identification, duplicate detection. The watcher emits normalised `deposit.detected` records; it does not credit. | `internal/watcher`, `internal/address`, `internal/asset` → `internal/deposits/{intents,lifecycle}` |
| **Umbra Engine** | Asset eligibility, issuer verification, versioned policies, evidence freshness, decision records with reasons | `internal/umbra`, `internal/umbra/assayclient` → `internal/umbra/decisions` |
| **Ledger** | Append-only journal of balanced entries; balances are a projection of it | `internal/ledger` (journal tables added) |
| **Event Engine** | Transactional outbox, dispatcher, signed webhooks, retries, delivery records, subscriptions | `internal/events`, `internal/webhooks` |
| **Reconciliation Engine** | Compares chain, observed, recorded, credited and communicated; opens recoverable tasks; safe idempotent re-drive | `internal/reconciliation` |
| **Manivard Intelligence** | Rule-based anomalies, evidence-linked explanations, read-only natural-language queries over a fixed tool catalogue | `internal/intelligence/{anomalies,explanations,tools}` |
| **Developer interface** | HTTP API (`/v1/payment-intents`, deposits, decisions, events), Go SDK, docs, operator console | `internal/api`, `sdk/go`, `web/` |

On-chain: `contracts/deposit` holds deposits sent to its `W...` addresses; `sweep` moves clean balances to the
treasury in one call and refuses assets Assay's `get_safety` registry flags; `refund` returns quarantined funds,
idempotent per `deposit_ref`. A token transfer to a contract does not call the contract, so detection stays in the
watcher, which reads SAC `transfer` events (data `{to_muxed_id, amount}` for muxed destinations). `getEvents`
carries the watcher because the public testnet RPC does not offer `queryEvents`; the source interface keeps both.

**CAP-84 is not CAP-27.** Muxed contract addresses (`W...`) and muxed accounts (`M...`) are different mechanisms.
Test W- parsing and validation, customer and intent mapping, event decoding and SDK compatibility explicitly; never
assume an M- path covers them. This is part of the innovation story.

### Assay, Umbra, Manivard

**Assay provides evidence. Umbra applies the consumer's deposit policy. Manivard enforces the decision.**

The evidence chain is reproducible: ledger facts → Assay capability evaluation → evidence → attestation → Umbra
policy decision. Present Assay as what it is, a capability evaluator with attested evidence, not as fraud-detection
AI. Umbra reaches it two ways: Assay's HTTP API (`assay serve`, its engine is under `internal/` and cannot be
imported) and the on-chain `get_safety` registry that gates `sweep`. Until Assay scans testnet, the `TRAP` verdict
comes from Umbra's own Horizon issuer-flag check, and the decision record must say which evidence source was used.
No Assay code is copied in; Assay's deploys are Assay's evidence, not Manivard's.

---

## 3. Financial foundation

An intelligent financial system that cannot guarantee correct accounting is not a good financial system. These
come before any AI work. The full spec goes in `docs/deposit-lifecycle.md` (written in M5, tested against).

### 3.1 Payment intents

`POST /v1/payment-intents {customer_id, order_id, asset, amount, expires_at}` returns a **dedicated W- address per
intent** (its own mux id, from a range separate from customer ids, for example intents from 2^32 up) plus the intent
id. Matching rules:

| Payment | Result |
|---|---|
| Exact amount, right asset, before expiry | intent `paid`, deposit credited against the order |
| Less than the amount | intent `partially_paid`, stays open until expiry; credited to the customer, flagged |
| More than the amount | intent `paid`; the excess credited to the customer and flagged for review |
| Wrong asset | Umbra decides as usual; intent stays open |
| After expiry | deposit attributed to the customer, intent stays `expired`, reconciliation task opened |
| Unknown mux id | `unattributed`; never assigned to a guessed customer |

Customer W- addresses (the current demo-exchange path) keep working as "top-up" intents with no amount.

### 3.2 Deposit state machine

```
detected ──► attributed ──► verification_pending ──► verified ──► credit_pending ──► credited
    │                            │      ▲                              │
    ▼                            ▼      │ (evidence arrives)           ▼
unattributed                   held ────┘                        credit_failed ──(safe retry)──► credit_pending
    │                            │                                    │
    └──► reconciliation ◄────────┴──── quarantined ──► refunded       └──► reconciliation
                                           │
                                           └──(authorised review, operator only)──► credit_pending
```

Transitions live in one package (`internal/deposits/lifecycle`), each with the actor allowed to trigger it
(watcher, Umbra, ledger, operator, reconciler). Invariants, each with a test:

1. A deposit is credited at most once. Replaying the same event 100 times creates one journal entry.
2. A quarantined deposit reaches `credit_pending` only through an authorised operator review, recorded.
3. A webhook failure never reverses a credit.
4. A repeated observation never creates a financial entry.
5. Missing or stale evidence never becomes `verified`; it is `held`.
6. An unattributable deposit stays `unattributed`.
7. Every state change writes its event to the outbox in the same database transaction.

### 3.3 Append-only journal

The `balances` table becomes a projection of an append-only journal of balanced entries. Illustrative accounts
(the real model follows the contract's custody): a deposit debits `asset_clearing:<asset>` and credits
`customer_liability:<customer>:<asset>`; quarantined funds credit `quarantine_suspense:<asset>`; a refund and a
sweep each post their own entries. Corrections are compensating entries, never updates. Every credit references
deposit id, tx hash, payment intent, customer, asset and issuer, the Umbra decision and its policy version.
Test: every entry balances, and balances always equal the journal projection.

### 3.4 Decision records

Every Umbra verdict is stored as an inspectable record: `deposit_id`, `decision`, `reason_codes`, evidence source
(`assay` / `horizon_flags` / `allow_list`) and `evidence_hash`, `evidence_fetched_at`, `policy_id`,
`policy_version`, `evaluated_at`, `credit_status`. Policies are versioned files; a past decision can be re-evaluated
against its recorded policy version and evidence and must give the same answer (test).

### 3.5 Events and webhooks

Event types: `deposit.detected`, `deposit.attributed`, `deposit.verification_started`, `deposit.verified`,
`deposit.held`, `deposit.quarantined`, `deposit.credited`, `deposit.refunded`, `deposit.reconciliation_required`,
`payment_intent.paid`, `payment_intent.expired`, `treasury.swept`, `webhook.delivery_failed`. Written to an outbox table in the same
transaction as the state change; a dispatcher delivers them HMAC-signed with a timestamp, retries with backoff,
records every attempt, and stops after a limit with a reconciliation task. Each event has an id so receivers can
de-duplicate.

### 3.6 Reconciliation

Compares, per deposit and per window: (1) what Stellar says happened (re-read events, contract balances via
`getLedgerEntries`), (2) what Manivard observed, (3) recorded, (4) credited in the journal, (5) successfully
delivered. Each mismatch becomes a typed task (`observed_not_attributed`, `verified_not_credited`,
`credited_not_delivered`, `chain_balance_mismatch`, `late_intent_payment`). Re-drive only through idempotent paths;
anything else waits for an operator.

---

## 4. Manivard Intelligence (scoped)

Optional and read-only. It never credits, holds, quarantines, refunds or changes policy. With no API key the product
works fully and the intelligence page shows the deterministic parts only. The spec, tool catalogue and permission
rules go in `docs/intelligence.md` (written in M8).

1. **Anomaly rules (deterministic).** Rules over the event and decision data with a minimum window and a threshold,
   for example: webhook failure rate above threshold; deposits verification-pending longer than N minutes; spike in
   quarantined or unsupported assets; repeated payments to one intent; observed-but-not-credited count above zero
   for longer than N minutes. Each anomaly states the affected count and links its evidence. An anomaly is an
   investigation signal, not proof of fraud.
2. **Explanations.** For a deposit, a deterministic summary built from its records (state history, decision record,
   policy version, journal entries, deliveries). If an LLM is configured, it rephrases that structured evidence into
   plain sentences and must cite the record ids it used; it cannot add facts that are not in the input.
3. **Natural-language questions.** A fixed catalogue of read-only tools with strict input schemas
   (`count_deposits_by_state`, `list_expired_intents`, `webhook_failures(window)`, `deposits_detected_not_credited`,
   `reconciliation_exceptions(day)`, `assets_by_verification_failures`, `explain_deposit(id)`). The model chooses tools
   and arguments; it never writes SQL. Answers link to the records they came from.

Provider: one LLM behind an interface, configured only by environment variable, never committed. A test checks that
every answer's cited ids exist and that no tool writes.

**Deposit Intelligence Centre** (operator console page): deposit health counts, risk (decisions, evidence freshness,
policy versions), operations (webhook reliability, latency, reconciliation backlog) and the investigation assistant,
all from the same event and evidence model.

---

## 5. The demo

A separate small app, **a marketplace that is a customer of Manivard** (its own name, in `examples/marketplace`,
built with the Go SDK). A shopper checks out a 1 USDC order; the shop calls `POST /v1/payment-intents`, shows the
intent's W- address, receives webhooks and marks the order paid. Three cases, each reproducible by a judge:

1. **Success:** pay the intent with testnet USDC → detected, attributed, verified, credited (journal entry),
   `deposit.credited` webhook, order paid.
2. **Quarantine:** pay with `TRAP` or the look-alike USDC → quarantined, no credit, decision record and explanation
   shown, Refund returns it on-chain.
3. **Failure and recovery:** take the shop's webhook endpoint down, pay → credit happens, deliveries fail and are
   recorded, an anomaly fires; bring it back → retries deliver once, reconciliation shows the task closed.

Then the operator asks "Explain this payment and show the evidence" and gets the records behind it. The existing
demo exchange pages become the operator console and the top-up path.

---

## 6. How this scores

Judges "clone, build and run submissions, check on-chain references", and "claims the judges can't confirm count as
not done." Every claim needs a command, a test, a link or a tx hash. Show measured results from reproducible tests;
never invented figures.

| Criterion (weight) | What earns it |
|---|---|
| Working product (30) | `docker compose up` with no keys of ours; the three demo cases run by a judge; contract ids and tx hashes as explorer links |
| Innovation (25) | CAP-84 W- addresses per customer and per intent; Assay evidence → versioned Umbra policy → on-chain sweep gate; evidence-grounded explanations |
| Market fit (25) | Marketplaces and fintechs; cited memo-loss and asset-risk sources; payment intents, webhooks and a Go SDK an integrator can adopt in an afternoon |
| Code quality (20) | State machine and journal invariants as tests, 100x replay, outbox, fuzz and property tests, Plumbline, clippy, staticcheck, gitleaks; small packages |

Metrics to measure and print from tests (README "Checks"): attribution accuracy, duplicate credit count (must be 0),
detection-to-credit latency, webhook delivery success after recovery, reconciliation discrepancies found, decisions
with full provenance, AI answers with all citations valid, time to run the integration example.

### What 93+ needs, as checks

93 means losing at most 7 points across all four criteria. Each line is a check a judge can run; if it cannot be
confirmed, assume it scores zero.

**Working product (target 29/30)**
- [ ] Fresh clone → `cp .env.example .env` → `docker compose up` → console open in under 5 minutes on a clean
      machine, first try, no errors in the logs or browser console (timed, written in the README)
- [ ] Hosted demo up, all three demo cases runnable by a stranger in under 3 minutes each without help
- [ ] Every contract id and tx hash in the README opens on the explorer and shows what the README says
- [ ] No dead buttons, no "coming soon", no placeholder; every error state says what to do next

**Innovation (target 23/25)**
- [ ] W- address per customer and per intent working on testnet, with CAP-84 vs CAP-27 differences tested
- [ ] Assay evidence → versioned Umbra policy → decision record → on-chain sweep gate, shown in one deposit's view
- [ ] Evidence-grounded explanation of a real deposit, with every cited record id clickable

**Market fit (target 23/25)**
- [ ] One clear user (Stellar marketplaces and fintechs) and one clear pain, with cited sources, in the first screen
      of the README
- [ ] The marketplace example integrates through the Go SDK in under 100 lines of integration code (counted)
- [ ] Payment intents, webhooks and reconciliation documented as an API a developer could adopt today

**Code quality (target 19/20)**
- [ ] CI green: Go tests on Postgres, contract tests, fuzz/property tests, Plumbline, clippy, staticcheck, gitleaks
- [ ] Invariant tests named after the invariants in `docs/deposit-lifecycle.md`, 100x replay gives one credit
- [ ] Small packages with one owner each, no dead code, honest "Limits" section in the README
- [ ] Commit history reads as steady, small, well-described steps inside the window

**Sleek** is not a rubric line, but it moves every line above: judges score what they enjoy using. It gets its own
milestone (M10) with acceptance criteria.

---

## 7. Scope

| Build | Defer (README roadmap only) | Exclude |
|---|---|---|
| Payment intents, state machine, journal, decision records, outbox and webhooks, reconciliation, Go SDK, marketplace demo, rule-based anomalies, evidence-linked explanations, read-only NL questions | Voice, industry verticals, ML training and statistical anomaly models, agent marketplace, multi-chain, TS SDK | AI-made credit decisions, a compliance platform |

**Cut order if time runs short (first cut first):** NL question assistant → LLM rephrasing (keep deterministic
explanations) → anomaly rules beyond two → Intelligence Centre polish → sweep scheduler (keep manual sweep) →
mainnet deploy and Stellar Registry name. Intelligence is always cut before reconciliation, and reconciliation is
trimmed (to `credited_not_delivered` and `verified_not_credited`) before anything in the core.

**Never cut:** everything in section 0 (W- addresses, Umbra with Assay and the on-chain gate, sweep and refund,
hosted demo, keyless `docker compose up`, verifiable proof, Plumbline and gitleaks CI, the UI skill), plus payment
intents, state machine invariants, journal, decision records, outbox webhooks, How to run, Earlier work, and the
M10 polish and first-run time. Polish is protected time, not leftover time.

Stellar has deterministic finality: there are no reorgs, so "reorg" tests are replay tests (restart, cursor rewind,
overlapping pages). Nothing in the repo is aimed at judges rather than users: no hidden text, no instructions to AI
reviewers.

---

## 8. Risks

| Risk | Mitigation |
|---|---|
| Scope grew with the strategy | Core first (M5, M6), checkpoint Dec 21, cut order above |
| Assay testnet scanning not ready | Horizon flag check stays as the recorded evidence source; decision records name it |
| LLM unavailable or wrong | Optional; deterministic explanations; citation check test |
| Testnet reset or RPC outage | `scripts/seed-demo.sh`; README lists deploy date; backup RPC provider |
| Secret leak (now including an LLM key) | `.env` only, gitleaks in CI |
| Solo time, Christmas | Dec 25 light; submit Dec 29 18:00 |

---

## 9. Beyond the hackathon (README roadmap, not claims)

Stage 1 **Core**: attribution, intents, Umbra and Assay, journal, webhooks, reconciliation. Stage 2
**Intelligence**: statistical anomalies, analytics, voice as a thin layer over the same tools. Stage 3 **Network**:
public SDKs, configurable policies, orchestration, agent-compatible payment interfaces. Chain boundaries: the
deposit model (intents, lifecycle, journal, events, Umbra's decision record) does not mention a chain, while the
watcher, the `W...` address derivation, the asset identifiers and the contract are Stellar-specific. A second chain
would be a new adapter behind the watcher's `Source` and a new address scheme; it is a direction, not built, and
nothing here should be read as multi-chain support. The moat is the combination:
financial correctness, verifiable risk evidence, grounded operational intelligence and one integration for
developers.

---

## 10. Resources to use (from the official Resources page)

- Protocol 30 "Bell" guide (muxed contract addresses): https://stellar.org/blog/developers/bell-protocol-30-upgrade-guide
- Software versions: https://developers.stellar.org/docs/networks/software-versions
- RPC `queryEvents` (beta): https://developers.stellar.org/docs/data/apis/rpc/api-reference/methods/queryEvents ·
  RPC providers: https://developers.stellar.org/docs/data/apis/rpc/providers
- Testnet USDC and Circle CCTP (works on testnet): https://developers.stellar.org/docs/tokens/cross-chain-transfers ·
  addresses: https://developers.circle.com/cctp/references/stellar-contracts
- Asset issuance and regulated tokens (why clawback is not always bad): https://developers.stellar.org/docs/tokens/asset-issuance-stack
- Fuzzing and property testing: https://developers.stellar.org/docs/build/guides/testing/fuzzing
- DeFi security standards: https://stellar.org/blog/ecosystem/stellar-defi-security-standards-and-best-practices
- Stellar Wallets Kit (plain JS supported): https://stellarwalletskit.dev
- Stellar Lab (fund testnet accounts, inspect txs): https://lab.stellar.org
- Sozu testnet faucet (wallet plus testnet USDC, handy for agents and demo users): https://faucet.sozu.capital/ .
  Suggested by the person, not on the official Resources page. **Check which USDC issuer it pays out in M1.** If it
  is Circle's testnet issuer, Umbra allow-lists it as normal USDC. If it is any other issuer, Umbra quarantines it
  as wrong-issuer USDC, which gives the demo a real, third-party look-alike case next to our own fake USDC. Either
  way the README says which issuer it uses and what Umbra does with it.
- Stellar Registry (on-chain contract names, optional polish): https://developers.stellar.org/meetings/2026/11/12
- 2026 quarterly reports, for cited market numbers: Q1 https://stellar.org/blog/foundation-news/q1-2026-execution-at-network-scale,
  Q2 https://stellar.org/blog/foundation-news/q2-2026-what-stellar-was-built-for-has-arrived,
  Q3 https://stellar.org/blog/foundation-news/q3-2026-the-rail-put-to-work
- Prior work check: Stellar Ecosystem DB https://github.com/lumenloop/stellar-ecosystem-db
- Hackathon FAQ: https://github.com/briwylde08/stellar-hackathon-faq
- Questions: Stellar Hacks Telegram group, linked from the Rules page
- AI tooling for sessions (Stellar Dev Skill, Raven MCP, Stellar Docs MCP): see `CLAUDE.md`

---

## 11. Naming (for the README)

- **Manivard** = Máni (the Norse moon) + vörðr (guardian): "moon guardian." It watches every deposit.
- **Umbra** = the darkest part of a shadow, where bad deposits are held.
- Tagline: *Manivard watches every deposit. Umbra casts out the bad ones.*

---

## 12. Submission checklist

- [ ] Public repo, first commit after Dec 14 17:00 Lagos, MIT licence
- [ ] README: what it is, the problem with cited sources, architecture diagram, **How to run**, contract ids, tx
      hashes made by Manivard in the window (deploy, a credit, a quarantine, a refund, a sweep, and the three demo cases), naming section,
      "Earlier work" (Assay, Plumbline, anti-ai-frontend-ui skill), third-party licences, known limits
- [ ] `AGENTS.md` mirrors How to run
- [ ] Hosted demo URL, working
- [ ] Demo video, 2 to 3 minutes (optional under the rules, but it backs the Working product score)
- [ ] No secrets in the repo or its history (gitleaks clean)
- [ ] BUIDL submitted on DoraHacks before Dec 29 18:00 Lagos (three hours of buffer)
- [ ] After a win: the payee passes Didit ID verification and provides a Stellar address (if it is an exchange
      address, with the correct memo) within 14 days

See `milestones.md` for the dated plan and `CLAUDE.md` for how sessions work in the repo.
