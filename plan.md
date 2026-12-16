# Manivard: build plan

**Hackathon:** Stellar Hacks: Full Orbit (DoraHacks, SDF-sponsored, $10k paid in XLM, open theme)
**Window:** Dec 14 2026 17:00 to Dec 29 2026 21:00, Lagos time (UTC+1). The DoraHacks countdown is the official
clock and late entries are refused. Only work done in the window is scored, and **the repo as it stood at the
deadline is what gets judged.**
**Builder:** solo, Lagos. GitHub `Fury03`.
**Target:** 90+ on the judges' scale.

> Manivard watches every deposit. Umbra casts out the bad ones.

---

## 1. What we are building

An exchange or on-ramp today gives every user the same deposit address and asks them to type a memo. When the
memo is missing or wrong, the money lands in the pooled account with no owner, and support has to match it by
hand, or never does. The hackathon's own rules show the problem: "If you give an exchange deposit address, you must
include the correct memo ... A prize sent to the address and memo you provided will not be sent again if it is
lost." Manivard removes the memo.

1. **Every user gets their own deposit address.** Manivard derives a muxed contract address (`W...`, CAP-84,
   Protocol 30 "Bell") from one deposit contract plus the user's id. Funds sent to it land in the contract, and the
   mux id says whose they are.
2. **A Go watcher credits the right user.** `manivardd` follows token `transfer` events whose destination is the
   deposit contract. For a muxed destination the event data is `{to_muxed_id, amount}`, so the watcher maps the mux
   id to a user, writes an idempotent ledger entry and fires a signed webhook.
3. **Umbra decides what is safe to credit.** Before crediting, Umbra checks the asset (issuer *and* code) with
   Assay and returns one of four verdicts: `credit`, `hold`, `quarantine` or `refund`. Clean funds are credited and
   swept to the treasury. Trap assets (clawback or revocable auth outside a known regulated issuer) and look-alikes
   (right code, wrong issuer) are quarantined and can be refunded to the sender.
4. **A small SDK** gives integrators `newAddress(userId)`, webhook verification and a balance read.

The official resources page warns builders: "Some assets are allowlisted or have clawback enabled. Check an asset's
flags before you build around it, and always verify the issuer as well as the asset code." Umbra is that check,
automated, for every incoming deposit. Quote it in the README.

### Important protocol fact

A token transfer to a contract address **does not call the contract**. So the deposit contract does not "receive"
anything in code; the SAC (Stellar Asset Contract) emits the `transfer` event and the balance sits on the contract.
Detection is the watcher's job. The contract's job is custody: `sweep` and `refund`, admin-gated, with an on-chain
safety check.

### Components

| Part | Language | What it does |
|---|---|---|
| `contracts/deposit` | Rust, soroban-sdk 30.0.0 | Holds deposits sent to its `W...` addresses. `sweep(assets, treasury)` moves clean balances to the treasury in one call; `refund(asset, to, amount, deposit_ref)` returns quarantined funds. Admin-gated. Calls Assay's on-chain `get_safety(asset)` registry and refuses to sweep a flagged asset. |
| `cmd/manivardd` | Go (go-stellar-sdk v0.9.x) | Watcher daemon: Stellar RPC `queryEvents` (beta) with `getEvents` as fallback, persisted cursor, crediting, webhooks, sweep scheduler. |
| `internal/umbra` | Go | The safety net. New hackathon code. Verdict engine with reasons, backed by Assay. |
| `internal/ledger` | Go | Postgres store; unique key on `(tx_hash, event_index)`. |
| `sdk/` | Go first, JS snippet second (JS SDK 17.4.0, Node 22.12+) | `NewAddress(userID)`, `VerifyWebhook(sig, body)`. |
| `web/` | Plain HTML/CSS/JS served by the Go binary | The demo "exchange": demo user, W- address and QR, live balance, quarantine tab with Refund, a "send test funds" button using Stellar Wallets Kit (plain JS build) with Varial or another testnet wallet. |
| `docker-compose.yml` | | `manivardd`, Postgres, `assay serve`, the web UI. One command. |

Pinned toolchain (from the official resources page): **Stellar CLI 30.0.1, soroban-sdk 30.0.0, JS SDK 17.4.0 on
Node 22.12+.** Mainnet and testnet both run Protocol 30. Check
https://developers.stellar.org/docs/networks/software-versions on day one in case of a patch release.

### How Umbra uses Assay

Assay's engine packages are all under `internal/` (`internal/scan`, `internal/mechanics`, ...), and Go does not let
another module import those. So Umbra uses Assay without changing it:

- **Off-chain:** run Assay's own container (`assay serve`) as a compose service and call its documented HTTP API
  (`POST /api/v1/scan`, Assay's `openapi.yaml`) through `internal/umbra/assayclient`.
- **On-chain:** the deposit contract calls Assay's testnet safety registry (`get_safety(asset)`) before it sweeps,
  so a trap asset cannot reach the treasury even if the daemon is wrong. Two independent gates.

Fallback only if the HTTP route fails: add a public `pkg/` to Assay upstream. That puts window commits into earlier
work and muddies the disclosure, so avoid it.

**No Assay code is copied into the repo.** The README's "Earlier work" section says Assay, Plumbline and the
anti-ai-frontend-ui skill were built before the hackathon by the same author, with links. **Assay's own registry
deploy and its tx hashes are Assay's evidence, not Manivard's.** The rules disqualify "fake or borrowed on-chain
evidence", so Manivard's README lists only transactions Manivard made during the window, and names the Assay
registry id only as a dependency it calls.

### Umbra verdicts

| Verdict | When | What happens |
|---|---|---|
| `credit` | Known asset (issuer + code on the allow list, e.g. testnet USDC from Circle's issuer) or Assay severity none/low | Balance credited, webhook `deposit.credited`, eligible for sweep |
| `hold` | Assay unreachable, unknown asset with no history, or amount over a per-user threshold | Not credited, webhook `deposit.held`, re-checked on a timer, operator can release |
| `quarantine` | Assay reports a trap (clawback or revocable auth outside the regulated-issuer list), or a look-alike code from the wrong issuer | Never credited or swept, webhook `deposit.quarantined`, shown in the UI with the reason |
| `refund` | Operator (or the demo user) refunds a quarantined deposit | Contract `refund` returns the funds to the sender, tx hash shown |

Umbra fails closed: no verdict means `hold`, never `credit`. Every verdict stores Assay's reasons so the UI can say
*why* in one plain sentence.

---

## 2. How this scores

The rules say judges "clone, build and run submissions, check on-chain references", and "claims the judges can't
confirm count as not done." Ties go to the higher Working product score. So every claim in the README needs a way to
check it: a command, a test, a link or a tx hash.

| Criterion (weight) | What earns it | Where |
|---|---|---|
| Working product (30) | `git clone` + `docker compose up` works on a clean machine with no secrets needed (a seed script creates and funds testnet keys locally). Hosted demo a judge can use in two minutes: get a W- address, send testnet USDC, watch it credit; send the trap asset, watch Umbra quarantine it, press Refund. Contract ids and tx hashes as explorer links. | M2 to M7 |
| Innovation (25) | Built on CAP-84 muxed contract addresses from the newest protocol. Two-layer safety (daemon verdict plus on-chain `get_safety` gate on sweep). One-call sweep. Checked against the Stellar Ecosystem DB for prior work in M0. | M0, M1, M4, M6 |
| Market fit (25) | A named target user (a Nigerian on-ramp or exchange), the memo-loss problem with real cited sources (including the rules quote above and SDF's 2026 quarterly reports for payment volumes), SDK and webhooks so an integrator can adopt it in an afternoon. | M6, M8 |
| Code quality (20) | Unit, replay and fuzz/property tests; Plumbline, clippy and staticcheck in CI; the DeFi security standards checklist applied to the contract; small packages; honest README with known limits. | Every milestone |

---

## 3. Scope rules

1. **Protect the demo path first:** W- address, live credit, Umbra quarantine, Refund. Everything else is cut
   before these are.
2. **Cut order if behind** (first cut first): JS SDK snippet, hold-release UI, wallet-connect send button (keep the
   CLI instructions), sweep scheduler (keep the manual button), metrics endpoint, mainnet deployment, Stellar
   Registry name.
3. **Never cut:** contract ids and tx hashes in the README, "How to run", the Earlier work disclosure, tests for
   duplicates and restarts, Plumbline in CI.
4. Testnet is the target. Mainnet also runs Protocol 30, so a small mainnet deploy of the contract (no real user
   funds) is a stretch goal for M9 if everything else is done. The rules make you responsible for anything you put
   on mainnet: keep it tiny.
5. Stellar has deterministic finality, so there are no chain reorgs. The "reorg" tests are *replay* tests: the daemon
   re-reads ledgers it already processed (restart, cursor rewind, RPC returning overlapping pages) and must not
   double-credit. Say this in the README.
6. Nothing in the repo is aimed at the judges rather than at users: no hidden text, no instructions to AI reviewers
   in README, AGENTS.md or code comments. The rules treat "hidden or misleading content meant to influence how a
   submission is evaluated" as grounds for disqualification.

---

## 4. Risks

| Risk | Mitigation |
|---|---|
| CAP-84 tooling is new: wallets, SDKs or RPC may not handle sending to a `W...` address yet | Spike it on day one (M1) with the pinned CLI. Go/no-go Dec 16 21:00. Fallback: classic muxed `M...` accounts on a G treasury, same product story, no memo. |
| `queryEvents` is beta | Wrap event reading behind one interface; `getEvents` is the fallback. Mention the choice in the README. |
| Assay HTTP API changes or is slow | Pin the Assay image tag. Cache verdicts per asset. Fail closed to `hold`. |
| Testnet reset or RPC outage during judging | `scripts/seed-demo.sh` redeploys, funds and recreates demo state in minutes. README lists the deploy date. Use a listed RPC provider as backup. |
| Secret leak | `.env` git-ignored, `gitleaks` in CI, testnet keys generated by the seed script, never committed. The rules forbid exposing keys. |
| Solo time; Christmas mid-window | Dec 25 is a light day. Submit by Dec 29 18:00, three hours before close. |

---

## 5. Resources to use (from the official Resources page)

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

## 6. Naming (for the README)

- **Manivard** = Máni (the Norse moon) + vörðr (guardian): "moon guardian." It watches every deposit.
- **Umbra** = the darkest part of a shadow, where bad deposits are held.
- Tagline: *Manivard watches every deposit. Umbra casts out the bad ones.*

---

## 7. Submission checklist

- [ ] Public repo, first commit after Dec 14 17:00 Lagos, MIT licence
- [ ] README: what it is, the problem with cited sources, architecture diagram, **How to run**, contract ids, tx
      hashes made by Manivard in the window (deploy, a credit, a quarantine, a refund, a sweep), naming section,
      "Earlier work" (Assay, Plumbline, anti-ai-frontend-ui skill), third-party licences, known limits
- [ ] `AGENTS.md` mirrors How to run
- [ ] Hosted demo URL, working
- [ ] Demo video, 2 to 3 minutes (optional under the rules, but it backs the Working product score)
- [ ] No secrets in the repo or its history (gitleaks clean)
- [ ] BUIDL submitted on DoraHacks before Dec 29 18:00 Lagos (three hours of buffer)
- [ ] After a win: the payee passes Didit ID verification and provides a Stellar address (if it is an exchange
      address, with the correct memo) within 14 days

See `milestones.md` for the dated plan and `CLAUDE.md` for how sessions work in the repo.
