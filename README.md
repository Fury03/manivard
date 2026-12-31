# Manivard

Every customer, and every payment, gets its own Stellar deposit address: a CAP-84 muxed contract address (`W...`),
new in Protocol 30. One deposit contract holds the funds; each `W...` address is that contract plus a 64-bit id, so
deposits need no memo, and a sender who forgets one cannot land money in the wrong account.

On top of those addresses Manivard builds deposit infrastructure for an exchange, wallet or shop: a Go watcher
detects each deposit and attributes it by its id; **Umbra** checks it against a versioned policy, using issuer flags
and Assay's asset safety evidence, and decides credit, hold, quarantine or refund; an append-only, balanced journal
credits it exactly once; and payment intents give each order its own `W...` address and say when it is paid.

Deposit infrastructure in six steps: observe, attribute, evaluate, reconcile, understand, orchestrate.

## The problem

CAP-84's own motivation names it: before muxed contract addresses, "the only way to distinguish between multiple
off-chain balances held behind a contract is to deploy a distinct contract for each balance"
([CAP-84, Motivation](https://github.com/stellar/stellar-protocol/blob/master/core/cap-0084.md)). An exchange, wallet or
shop that wants one deposit address per customer, or per order, had to deploy a contract per address or fall back on a
shared address and a memo that the sender must remember. Manivard uses CAP-84 so one contract holds the funds and each
address is that contract plus an id, then does the work around it: attribution, a safety verdict, a journal, events and
reconciliation. It is for Stellar developers building deposits for a shop, an exchange or a wallet; it has been tested
only against its own demo shop.

```mermaid
flowchart LR
  S[Sender's wallet] -->|SAC transfer to a W... address| C[Deposit contract]
  C -->|transfer event with to_muxed_id| W[manivardd watcher]
  W -->|attribute by id| L[Lifecycle and journal, Postgres]
  W -->|each deposit| U[Umbra: versioned policy]
  A[Assay: HTTP API and on-chain registry] --> U
  U -->|credit, hold, quarantine, refund| L
  L -->|outbox, same transaction| H[Signed webhooks]
  H --> SH[The shop or exchange backend]
  L --> R[Reconciliation tasks]
  L --> O[Operator console and API]
  O -->|records refund and sweep after the operator runs them| C
```

**Hosted demo (testnet):** [Manivard](https://manivard.fly.dev) (console and top-up page) and the demo marketplace
[Kettle & Kiln](https://kettle-and-kiln.fly.dev). Both run on Stellar testnet with no real money.

**Demo video:** https://vimeo.com/1258959755

| Case | What happens | Run it |
|---|---|---|
| 1. Success | A shop order gets its own `W...` address; a payment credits once and the shop marks the order paid | `scripts/demo-success.sh` |
| 2. Quarantine and refund | An asset whose issuer can claw back is quarantined by Umbra, then refunded on chain | `scripts/demo-quarantine-refund.sh` |
| 3. Webhook down, then recovered | The shop's endpoint fails; the credit stands, retries and a task follow, and the order is paid after recovery | `scripts/demo-webhook-recovery.sh` |

Transactions for each case are listed under "The three demo cases" and "The hosted shop" below.

## What is real, and what is not

**Real, and run on Stellar testnet:** the deposit contract and its `sweep`, `refund` and allow list; `W...` addresses derived
from the contract and an id; the watcher reading SAC `transfer` events from SDF's testnet RPC; Umbra's verdicts under a
versioned policy, with Assay's evidence and Horizon's issuer flags; the append-only journal and the lifecycle state machine
in Postgres; signed webhooks with retries; reconciliation; the Go SDK. Every contract id and transaction hash listed in this
README opens on the Stellar explorer.

**Demo or mocked, on purpose:**
- Kettle & Kiln is a demo shop with a made-up catalogue and fictional sellers. Prices are in US dollars and paid in testnet
  XLM at a fixed, labelled rate (`SHOP_XLM_PER_USD`), not a market price. It pays no seller out and takes no cards.
- `TRAP` (an asset whose issuer can claw back) and the look-alike `USDC` are test assets we issued ourselves to show Umbra
  refusing them. Testnet XLM and Circle's testnet USDC are the assets Umbra credits.
- Refunds and sweeps are run on chain by an operator with the contract admin key; the console holds no keys and only
  records them, after checking the transaction against the contract's events.
- The Deposit Intelligence layer is optional and read-only. Without an API key it shows its rule-based findings only; its one
  live run of free-form questions gave one wrong sentence (`docs/intelligence.md`).
- The demo video (https://vimeo.com/1258959755) uses a synthetic voice.

**Not done:** mainnet, an audit of the contract, per-customer authentication on `/v1` (only refund, sweep and assistant
routes need the operator token), and any comparison against alternatives. See "Path to production (mainnet)" and
`docs/security.md`.

## How to run

There are two ways to see it. The first needs nothing installed.

### A. Look at the hosted demo (nothing to install)

Both run on Stellar testnet with no real money.

1. Open the shop, https://kettle-and-kiln.fly.dev, and sign in with `buyer@kettle-and-kiln.example` / `kettle-demo`.
2. Add any product to the cart and check out. The pay page shows the order's own deposit address (it starts with `W`).
3. Open the console, https://manivard.fly.dev, to see deposits, Umbra's decisions and the journal. Past orders and
   their transactions are listed under "The three demo cases" below; every hash opens on the Stellar explorer.

You can place orders on the hosted pair, but the quarantine, refund and webhook-recovery cases need keys that only the
operator holds, so to run all three cases yourself use option B.

### B. Run everything yourself (a few installs, then three commands)

This starts the whole stack on your machine and runs all three demo cases against your own contract. It works on
Linux (where it was tested) and should on macOS; on Windows use WSL 2, because the scripts are bash.

**In short, once the tools are installed (Step 0):**

```bash
git clone https://github.com/Fury03/manivard.git && cd manivard
scripts/doctor.sh          # checks your machine; ends with "Ready."
scripts/seed-demo.sh       # deploys your contract, starts everything, prints a W... address
scripts/demo-all.sh        # runs the three demo cases; ends with "All three cases passed."
docker compose down -v     # stop and delete the local data when you are done
```

Below, each step says what you should see, so you know it worked before you go on.

**Environment variables** (no secrets belong in the repo; put values in `.env`, which git ignores). `scripts/seed-demo.sh`
and `docker-compose.yml` set the ones compose needs.

| Variable | Needed | What it does |
|---|---|---|
| `DATABASE_URL` | yes | Postgres URL for Manivard (compose sets it) |
| `MANIVARD_CONTRACT` | yes | the deposit contract id `C...`; `scripts/seed-demo.sh` deploys one and writes it to `.env` |
| `MANIVARD_ASSAY_URL` | no | an `assay serve` instance; compose points it at the Assay container, and without it assets off the allow list are held |
| `MANIVARD_RPC_URL`, `MANIVARD_NETWORK_PASSPHRASE` | no | default to SDF's testnet RPC and passphrase |
| `MANIVARD_WEBHOOK_ALLOW_PRIVATE`, `MANIVARD_WEBHOOK_MAX_ATTEMPTS`, `MANIVARD_WEBHOOK_BACKOFF`, `MANIVARD_REDRIVE_AFTER` | no | let webhooks reach the local shop, and shorten retries so case 3 takes about a minute (compose sets them) |
| `MANIVARD_OPERATOR_TOKEN` | no | when set, recording a refund or a sweep needs `Authorization: Bearer <token>` (export the same value when running case 2 or the sweep) |
| `MANIVARD_LLM_API_KEY`, `MANIVARD_LLM_MODEL` | no | turn on the Intelligence page's questions; everything else works without them |
| `DATABASE_URL`, `MANIVARD_URL`, `SHOP_PUBLIC_URL`, `SHOP_ASSET`, `SHOP_SEED`, `SHOP_DEMO`, `SHOP_ADDR` | shop only | the demo shop's own settings (compose sets them); `SHOP_DEMO=1` creates the demo logins, `SHOP_ADMIN_EMAIL` and `SHOP_ADMIN_PASSWORD` create an admin |

The full list with defaults is in the comment at the top of `cmd/manivardd/main.go` and `examples/marketplace/main.go`.

**Step 0. Install what it needs once.**

| You need | How to get it |
|---|---|
| Docker, running | https://docs.docker.com/get-docker/ , then start Docker Desktop (or the Docker service) |
| Rust, with the contract's build target | https://rustup.rs , then `rustup target add wasm32v1-none` |
| Stellar CLI **30.0.1** (exactly) | https://github.com/stellar/stellar-cli/releases/tag/v30.0.1 : download the archive for your system and put the `stellar` file on your `PATH` (`cargo install --locked stellar-cli@30.0.1` also works but compiles for a long time) |
| `curl` and `jq` | `brew install jq` or `sudo apt install curl jq` |

You also need internet access (testnet is a public network) and free ports 8080, 8081 and 8090.

**Step 1. Get the code and check your machine.**

```bash
git clone https://github.com/Fury03/manivard.git
cd manivard
scripts/doctor.sh
```

`doctor.sh` changes nothing. It prints `ok` or `FIX` for each requirement, says how to fix each `FIX`, and ends with
`Ready.` when you can go on.

**Step 2. Start it.**

```bash
scripts/seed-demo.sh
```

This deploys a deposit contract of your own to testnet, so your addresses never collide with the hosted demo or with
anyone else's run. Its id is saved in `.env`, which git ignores. It creates a test key in the Stellar CLI's key store,
funded by the testnet's friendbot, so no key is written into the repository. It then builds and starts Manivard, Assay,
Postgres and the shop with Docker, waits until they answer, and prints a demo account's `W...` address. The first run
builds three images and a contract, so expect it to take several minutes. The script ends with the line "Next: the three demo
cases".

**Step 3. Look at it.**

- http://localhost:8080 is the console and the top-up page. The top-up page shows a `W...` address you can send testnet
  XLM to; the deposit appears live.
- http://localhost:8081 is the shop. Sign in with `buyer@kettle-and-kiln.example` / `kettle-demo`.

**Step 4. Run the three demo cases.**

```bash
scripts/demo-all.sh
```

It creates and funds the other test keys it needs, issues the `TRAP` test asset, and then runs: (1) a shop order paid
and credited once; (2) a payment in an asset whose issuer can claw it back, quarantined by Umbra and refunded on chain;
(3) the shop's webhook switched off while a payment arrives, then recovered. It prints a block per case with explorer
links for every transaction and ends with a summary of three `PASS` lines and "All three cases passed." It takes a few
minutes on testnet. Watch the console while it runs: the deposits appear, the quarantined one shows Umbra's reasons, and the
Webhooks and Reconciliation pages show the failed delivery and its recovery.

**Step 4b. Send a payment yourself (optional).** Open http://localhost:8080, choose "Top-up account", and copy the `W...`
address. From the Stellar CLI, send it testnet XLM (`payer` can be any key name; friendbot funds it):

```bash
stellar keys generate payer --network testnet --fund
stellar contract invoke --network testnet --source payer --id "$(stellar contract id asset --network testnet --asset native)" -- \
  transfer --from "$(stellar keys address payer)" --to W...YOUR_ADDRESS... --amount 50000000
```

`50000000` is 5 XLM (seven decimal places). Within a few seconds the deposit appears on the top-up page and in the console's
Deposits list as credited, with its decision record.

**Where to look in the console** (http://localhost:8080/ops), in this order:

1. **Deposits**: click a row for the lifecycle, Umbra's decision (policy version, evidence, reasons) and the journal lines.
   The "Quarantined" filter shows the `TRAP` deposit from case 2; its panel has the refund steps.
2. **Payment intents**: one per shop order, with the order's `W...` address.
3. **Webhooks**: each delivery and its attempts; case 3's failed ones are here.
4. **Reconciliation**: open tasks, and the pass that closed them.
5. **Treasury**: what the contract holds, what customers are owed, and the sweep command.

**Step 5. Stop it.**

```bash
docker compose down -v
```

`-v` also deletes the local database, so the next run starts empty. Your contract and keys stay (in `.env` and the key
store), and `scripts/seed-demo.sh` reuses them.

**If something goes wrong**

| What you see | What to do |
|---|---|
| `doctor.sh` prints `FIX ...` | Do what the line says, then run it again |
| `Cannot connect to the Docker daemon` | Start Docker Desktop (or `sudo systemctl start docker`) and run `scripts/seed-demo.sh` again |
| `port is already allocated` | Something else uses 8080, 8081 or 8090; stop it, or run `docker compose down` if it is an earlier run |
| Friendbot or `stellar keys ... --fund` fails | The testnet faucet is busy; wait a minute and run the same command again, it continues where it stopped |
| A container stopped | Every service has `restart: unless-stopped`; killing Postgres and Manivard outright (SIGKILL) on Dec 23 brought both back healthy in seconds. A container you stop yourself with `docker stop` or `docker kill` stays stopped: `docker compose up -d` |
| `Manivard is not answering` | `docker compose ps` and `docker compose logs manivardd` show why; the usual cause is a wrong or missing `MANIVARD_CONTRACT` in `.env` |
| A case says it did not reach "paid" | Testnet was slow; run `scripts/demo-all.sh` again (each run uses new orders) |
| You want to use a contract you deployed yourself | Put `MANIVARD_CONTRACT=C...` in `.env` and run `docker compose up --build`; the demo scripts find the admin key by asking the contract |

Without Docker, see "Running the watcher".

**What has been run.** On Dec 17 and again on Dec 23 the three images (Manivard, Assay at `v0.1.0`, the shop) were built
from these Dockerfiles and started with compose against a contract deployed by `scripts/seed-demo.sh`. The Dec 23 run
used a key store with no earlier keys in it and a contract deployed that day by the same script, as a new user would
have: `scripts/demo-all.sh` created and funded its own keys and passed all three cases. Manivard connected to Assay
(`MANIVARD_ASSAY_URL`); the contract was
[`CCIIHEKP…4OQVAN`](https://stellar.expert/explorer/testnet/contract/CCIIHEKPO53TOV2JIOXGMZG46NRGINGQGREA6TBUYQBK72H4R44OQVAN),
and the three cases were order KK-EAWLC paid by
[`6c9c0fce…`](https://stellar.expert/explorer/testnet/tx/6c9c0fce29b58337ab7f159ebb4a165fb1b131e3c20a1152a2cecb32c4b9dcb1),
a `TRAP` payment
[`46cd28ba…`](https://stellar.expert/explorer/testnet/tx/46cd28bae1ac2bd145b6f27ccb9034db4dc72436867d102ea12bee96cde16a8f)
quarantined and refunded in
[`911dec13…`](https://stellar.expert/explorer/testnet/tx/911dec1381f9eda0f3bd3ade3c4a9f902940331c966a413bac2530cb70238267),
and order KK-CERV2 paid after a webhook outage by
[`cb9ee829…`](https://stellar.expert/explorer/testnet/tx/cb9ee829fb4b19d18d9f8252d20c375556100de204d2782be18203481239b6f3).
Both runs used a compose override with host networking and the sandbox's proxy certificate, because the sandbox they ran
in cannot reach the internet from inside containers; the compose file as committed has not been run on a machine without
that proxy, nor on macOS or Windows. On Dec 25 the same was done from a fresh `git clone` of `main` (commit `5246490`) in an empty folder: `go build`, `go vet` and
`go test` passed, `scripts/seed-demo.sh` built the contract and deployed
[`CAO5BDLT…EC34S`](https://stellar.expert/explorer/testnet/contract/CAO5BDLT3ARLCESKTMIHFFSMMTWNRMI3EQDLWKB5CQ7SXDR4PGWEC34S),
compose built and started the four containers, and `scripts/demo-all.sh` created new keys and passed all three cases: order
KK-GENDY paid by [`192a732a…`](https://stellar.expert/explorer/testnet/tx/192a732a0cda8303b70146947046645f44f4e45ca96465731f4ae7a7917600f2),
a `TRAP` payment [`576838ad…`](https://stellar.expert/explorer/testnet/tx/576838adbafd69c24100b0cb7c8dd6205fdd5f3cf5e03ae1452cc16fc41db5cf)
refunded in [`160d7e9b…`](https://stellar.expert/explorer/testnet/tx/160d7e9bb6e34c44f4bdefcd8ff6d57f3b3bfa516f8c53e65cce8435336e5cfd),
and order KK-MTYMN paid after a webhook outage by [`5fb0c76c…`](https://stellar.expert/explorer/testnet/tx/5fb0c76cf74b07616ee44cf3b0db36742ae63456bcc75d0393319674bbcab2be).
It was still the same sandbox, with the same networking override, so it is not a clean second machine. The same `scripts/demo-all.sh` run natively (Manivard and the shop as plain
processes, a new contract, new keys) also passed on Dec 23.

| | What it does | Where |
|---|---|---|
| Observe | Detect incoming transfers and normalise the chain's events | `internal/watcher` |
| Attribute | Identify the customer and the payment (the `W...` address carries the id) | `internal/address`, `internal/deposits` |
| Evaluate | Umbra applies an acceptance policy to evidence; it explains which requirement decided | `internal/umbra`, [docs/umbra.md](docs/umbra.md) |
| Reconcile | Keep an append-only, balanced record and re-drive failures safely | `internal/ledger`, `internal/reconciliation` |
| Understand | Explain anomalies and decisions (optional, read-only) | `internal/intelligence`, [docs/intelligence.md](docs/intelligence.md) |
| Orchestrate | Signed, retried webhooks for the application's own backend | `internal/events`, `sdk/go` |

It is built for developers: an API and a Go SDK first, with the operator console for the people running the
payments. Today it supports Stellar only, with explicit per-asset allow lists; it does not claim to be
chain-agnostic or to accept arbitrary assets. Whether it is better than building this yourself, or than an
existing provider, has not been tested against alternatives; the claims below are the ones you can run.

Status: early. Working on testnet:

- `W...` addresses for customers (top-up accounts) and for payment intents (`POST /v1/payment-intents`, one mux id
  from 2^32 up per intent).
- A deposit contract whose `sweep` moves clean assets to a treasury and refuses the rest, and whose `refund`
  returns a deposit once.
- `manivardd`, which follows the contract's deposits and hands each to the deposit lifecycle
  ([docs/deposit-lifecycle.md](docs/deposit-lifecycle.md)): Postgres refuses any transition not in the table, any
  unbalanced journal entry, and any UPDATE or DELETE of the journal, transitions or decisions.
- Umbra's rules: credit allow-listed assets (XLM and Circle's testnet USDC), quarantine a look-alike `USDC` from
  another issuer or an asset whose issuer can claw back or freeze it (read from Horizon), and hold anything they
  cannot decide or whose evidence is missing or stale. Every decision stores its policy version and evidence and can
  be replayed. Under the default policy (`manivard-testnet` v2) Umbra asks a self-run `assay serve` first and falls
  back to the issuer's Horizon flags when Assay cannot answer.

- Signed webhooks from a transactional outbox, with retries, an attempt log and a failure task, and a Go SDK
  (`sdk/go`); see "Webhooks and the Go SDK".

Does not work yet: free-form questions have been run once against the live model API and gave one wrong sentence (see `docs/intelligence.md`), rewording has only been run against a stand-in, reconciliation covers three mismatches (see `docs/deposit-lifecycle.md` section 10; the chain check compares balances and does not re-read events), and `/v1` has no authentication except for recording refunds and sweeps. The demo exchange UI (below) shows deposit addresses, balances and lifecycle
states live; refunds and sweeps are run by the operator on chain and recorded in the console, which holds no keys. The contract is not audited; see
[docs/security.md](docs/security.md).

## On testnet

Everything here was made by Manivard on Dec 16 2026 and can be checked on the explorer. Assay's registry is listed
only as a dependency the contract calls; its deploys are not Manivard's.

**The hosted instance** at https://manivard.fly.dev, on Fly.io, deployed Dec 16. It runs on its own empty database
(`manivard_demo`), so what you see there is what you create. An earlier proof payment (intent
`pi_ea975fe8195e76feb9c0992c1a66a237`, tx [`07b7d1d1…`](https://stellar.expert/explorer/testnet/tx/07b7d1d1c433e31417436ad98d7a2aab44ee4eba687c874f24efa8413ceb3333))
lives on the database it replaced and no longer shows on the hosted API; the transaction is still on the chain.
On Dec 17 the contract's balances (33 XLM and 5 USDC from earlier testing) were swept to the treasury in
[`614ffb96…`](https://stellar.expert/explorer/testnet/tx/614ffb9678e60034b715be7ddc3ee425c40d4f11ffaaeddd68e1a6bfc2d7c053), and the hosted instance was given
four deposits you can see on it now: 2 XLM credited ([`8bd7dae5…`](https://stellar.expert/explorer/testnet/tx/8bd7dae50c0219ea6f236c01c232c31aa43132fbf3b87378c446a7bb8af371cc)),
1 USDC credited ([`3dba4e0c…`](https://stellar.expert/explorer/testnet/tx/3dba4e0ceb88388a9b175dff757f3756f9aed0c05074436c7f23b0f06b53cf48)), and two `TRAP`
deposits quarantined for `issuer_clawback`, one of them refunded
([`6229eeba…`](https://stellar.expert/explorer/testnet/tx/6229eeba16ffd1dc73612bb82194c23810a880d7a3bdc5ba6c2dab5a342bb2d0) refunded in
[`b1371c57…`](https://stellar.expert/explorer/testnet/tx/b1371c5701a02696d5466f7ceeefc4c572562a61684f1d5a8038ca0a3c87b8da)) and one
([`813e13a0…`](https://stellar.expert/explorer/testnet/tx/813e13a08e57ee628d1876432f763a4f6977aea55d82223ccbea46f2e2e79cc9)) left for you to refund. The first sweep was
run on chain only; the hosted journal did not hold those funds. The hosted deposits' 2 XLM and 1 USDC were then swept in
[`73348452…`](https://stellar.expert/explorer/testnet/tx/73348452087d387c295b879f33323300a37d142a003cac743b7a24edca4b11b8) and recorded on the hosted instance
(two `sweep` journal entries and two `treasury.swept` events). 30 `TRAP` from earlier testing is
still in the contract, which refuses to sweep it, so the chain balance check stays off on the hosted instance.
The hosted instance runs without an `assay serve` beside it, so Umbra uses its Horizon flag fallback there, and
without the one-click `TRAP` buttons, which need issuer seeds. It is the only instance following the deposit contract
`CCE6LZMX…2CO77K`: two databases on one contract would hand out the same intent mux ids, so local work uses a second
contract (see "The three demo cases").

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

**Watcher (M3):** `manivardd` running against the public testnet RPC, with a fresh Postgres database, on Dec 16:

| Deposit | Tx | Ledger closed | Recorded by `manivardd` | Verdict |
|---|---|---|---|---|
| 3 XLM to user 3001's `W...` address | [`7fd4a689…`](https://stellar.expert/explorer/testnet/tx/7fd4a689c33925f5b677cd0f6fc4d6c85cb72070ef9bb9f5cfb241c77e73c1bf) | 08:07:54 UTC | 08:07:54.584 | `credit` (native is on the allow list) |
| 5 `TRAP` to user 3002's `W...` address | [`8fb0039e…`](https://stellar.expert/explorer/testnet/tx/8fb0039e12bb8edc59c980a90adda4a2102bd1af49562e9c3b4f89ee9f0a2c30) | 08:08:44 UTC | 08:08:45.468 | `hold` (not on the allow list) |

The RPC reports close times to the second, so each deposit was recorded within about 1.5 s of its ledger closing.
The watcher polls every 2 s once caught up, so expect up to that plus the RPC's own delay. In the same run I
restarted `manivardd` and then set its cursor back 100 ledgers by hand. It re-read the XLM deposit both times and
recorded nothing new: one row, one credit.

**Umbra (M4):** the same contract, `manivardd` with Umbra's rules, Dec 16:

| Step | Tx | Verdict stored |
|---|---|---|
| `scripts/trap-asset.sh`: wrap the look-alike `USDC:GCENG645…WEHW` (our own issuer, no flags) in its SAC `CBHHNCXX…Q6G3` | [`b51caee6…`](https://stellar.expert/explorer/testnet/tx/b51caee696d0fee36b4cb7348a9b58ed37a3e07b9877cbb4c8279c025cdc624f) | |
| 10 look-alike `USDC` to user 3003's `W...` address | [`6e180810…`](https://stellar.expert/explorer/testnet/tx/6e180810e7c1b44caa513e3a0ab5f37644d7485eb632336e9d1f8360205a620c) | `quarantine`: "look-alike: USDC is issued by GCENG645…WEHW, but the USDC Manivard accepts is issued by GBBD47IF…FLA5" |
| 1 Circle testnet USDC to user 3005's `W...` address | [`05b1e7d7…`](https://stellar.expert/explorer/testnet/tx/05b1e7d740ad8112e60370c48f4e2250b45daddc7629248eace971428932f555) | `credit`: on the allow list |
| 5 `TRAP` to user 3004's `W...` address | [`fa02e4ef…`](https://stellar.expert/explorer/testnet/tx/fa02e4efd9d6f77f4c9c49d3d0f4c579bebf264cf7ffe854c586b09101c2d926) | `quarantine`: "issuer GBG7MG3C…6K6K has AUTH_CLAWBACK_ENABLED (Horizon): it can take TRAP back after it is credited" |

The `TRAP` issuer `GBG7MG3C…6K6K` has `auth_revocable` and `auth_clawback_enabled` set: check
`https://horizon-testnet.stellar.org/accounts/GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K`, field
`flags`. Umbra read those flags itself; the `TRAP` verdict above did not come from Assay (see "How I use Assay").

**Umbra with Assay (M4, finished in M5):** the same contract, `manivardd` with policy `manivard-testnet` v2 and
`assay serve` v0.1.0 (`-network testnet`, testnet Horizon), Dec 16:

| Deposit | Tx | Result |
|---|---|---|
| 5 `TRAP` to user 10003's `W...` address | [`30610f9c…`](https://stellar.expert/explorer/testnet/tx/30610f9cb98e70533ab38d07d651bc8b51cbddc1e7b5955504872b42f8bbde0e) | `quarantined`, evidence source `assay`: "issuer can claw back TRAP after it is credited", Assay severity `high`; Assay could not reach stellar.expert for its reputation check, which the decision record says, and v2 acts on the checks that concluded. One journal entry: debit `custody`, credit `quarantine`, 50000000 each. |
| 5 `TRAP` to mux id 3004, which no customer is registered under | [`50f667fb…`](https://stellar.expert/explorer/testnet/tx/50f667fb169b2d56a8defabc83d8a2247ebb0e205a11d839df054b97458b771d) | `unattributed`, with no Umbra decision: the funds sit in the `unattributed` account until an operator acts. |

**Payment intents and the journal (M5):** `manivardd` with the lifecycle, Dec 16. An intent for 2.5 USDC
(`pi_04233378858ba9d0d302ca207f7bd923`, order `m5-proof-1`) got mux id 4294967296, the first in the intent range,
and the address `WCE6LZMX…AZ5A`:

| Step | Tx | Result |
|---|---|---|
| 2.5 Circle testnet USDC to the intent's `W...` address | [`6a57a125…`](https://stellar.expert/explorer/testnet/tx/6a57a12534a64da73fb6f832fc2f8536824acee956dc60783aebe491b0b74ff7) | intent `paid` (`exact`) 8 s after creation; deposit `detected` → `attributed` → `verification_pending` → `verified` (policy `manivard-testnet` v1, `allow_listed`) → `credit_pending` → `credited`; one journal entry: debit `custody` 25000000, credit `customer:shop-demo` 25000000 |

Check it with `GET /v1/payment-intents/{id}` and `GET /v1/deposits/{id}` on a `manivardd` that has followed that
ledger (6281419). The 15 deposits recorded before the journal existed were given opening entries by migration 003,
which checked them against the old balances table before dropping it.

**M1 spike** (a minimal admin-and-balance contract): `CAFZ5R2R…RFNU`, XLM and USDC deposits to two `W...`
addresses. Details and hashes in [docs/m1-spike.md](docs/m1-spike.md).

## Running the watcher

```bash
export DATABASE_URL=postgres://user@localhost:5432/manivard        # tables are created on start
export MANIVARD_CONTRACT=CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K
go run ./cmd/manivardd
```

Optional: `MANIVARD_RPC_URL` (default `https://soroban-testnet.stellar.org`), `MANIVARD_NETWORK_PASSPHRASE` (default
testnet), `MANIVARD_START_LEDGER` (where to begin when there is no stored cursor; default the latest ledger, so no
backfill), `MANIVARD_POLICY` (the Umbra policy as `id/vN`, one of the frozen files in `internal/umbra/policies`; default
`manivard-testnet/v2`, which allows XLM and Circle's testnet USDC),
`MANIVARD_ASSAY_URL` (an `assay serve` instance; unset, assets that need Assay are held), `MANIVARD_DEMO_ASSETS`
(see "Demo exchange"), `MANIVARD_HORIZON_URL`
(where issuer flags are read; default SDF's Horizon for the network, `off` to skip) and
`MANIVARD_CHAIN_CHECK=off` (skip comparing the contract's on-chain balances with the journal; the hosted instance turns it off because its contract held funds before its database started following it),
`MANIVARD_LLM_API_KEY` and `MANIVARD_LLM_MODEL` (optional; turn on the Intelligence page's questions and rewording, see `docs/intelligence.md`), `MANIVARD_OPERATOR_TOKEN` (when set, recording a refund or a sweep needs `Authorization: Bearer <token>`; the demo
scripts send `$MANIVARD_OPERATOR_TOKEN`; the hosted instance has one set, so recording a refund or a sweep there needs it),
`MANIVARD_WEBHOOK_ALLOW_PRIVATE=1` (let webhooks reach loopback and private addresses, for local development),
`MANIVARD_WEBHOOK_MAX_ATTEMPTS` (delivery attempts before giving up, default 8) and `MANIVARD_WEBHOOK_BACKOFF` (first retry
delay as a Go duration, doubling to at most 1h, default 10s). `MANIVARD_REDRIVE_AFTER` is the least time between two re-drives of one failed delivery by the reconciler (default 10m); the demo stacks set 5s, because a pass that re-drives while the shop's endpoint is still down otherwise blocks the re-drive that would work once it is back.

How it works: it reads SAC `transfer` and `mint` events whose destination is the deposit contract, takes the user
id from the event's `to_muxed_id`, and accepts an event only from the SAC that the event's asset name derives to, so
a token contract calling itself `USDC` is ignored. It records each deposit and moves its cursor in one Postgres
transaction, and deposits are unique on `(tx_hash, event_index)`, so a restart, a re-sent page or a rewound cursor
never credits twice. The replay tests in `internal/watcher/watcher_test.go` check all three against Postgres in CI.

It asks for `queryEvents` first and falls back to `getEvents` when the RPC does not offer it. The public testnet RPC
does not (it answers "method not found"), so on testnet it runs on `getEvents`.

**Event retention.** An RPC keeps events only for a window: 120,960 ledgers, about 7 days, on the public testnet RPC
(`getHealth` reports `ledgerRetentionWindow`; `manivardd` logs it on start). If `manivardd` is down for longer than
that, the deposits in the gap cannot be read from that RPC any more. It logs an error on start when its cursor is
older than the oldest ledger the RPC keeps; those deposits have to be reconciled from another source, such as a
history archive or an indexer. That is not built.

## Webhooks and the Go SDK

Every state change writes its events to an outbox in the same Postgres transaction. `manivardd` delivers them to
webhook subscriptions, signed, at least once, and records every attempt. The full rules are in
[docs/deposit-lifecycle.md](docs/deposit-lifecycle.md), section 9.

```bash
curl -X POST localhost:8080/v1/webhook-subscriptions -H 'content-type: application/json' \
  -d '{"url":"https://shop.example/hooks/manivard","event_types":["payment_intent.paid","deposit.credited"]}'
```

The answer carries the subscription's `secret` once. Each request has `Manivard-Event-Id` (de-duplicate on it),
`Manivard-Event-Type` and `Manivard-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, "<t>." + body)>`. Read a
deposit's deliveries in `GET /v1/deposits/{id}` (`webhooks`), one delivery and its attempts in
`GET /v1/webhook-deliveries/{id}`, and send a failed one again with `POST /v1/webhook-deliveries/{id}/retry`. A
failed delivery never changes the deposit: a credit stays credited. Webhooks to loopback and private addresses are
refused unless `MANIVARD_WEBHOOK_ALLOW_PRIVATE=1`.

The Go SDK (`go get github.com/Fury03/manivard/sdk/go`, package `manivard`) wraps this: `CreatePaymentIntent`,
`GetPaymentIntent`, `GetDeposit`, `CreateWebhookSubscription`, `RetryWebhookDelivery`, `VerifyWebhook`,
`WebhookHandler` and `NewAddress`. [`sdk/go/example_test.go`](sdk/go/example_test.go) is a shop in about 40 lines;
`TestShopFlow` runs that integration against a real API and dispatcher and verifies the signed webhooks.

Tests: `go test ./internal/events/ ./sdk/go/` (`TestKillDispatcherMidDelivery`, `TestDeadEndpointKeepsCredit`,
`TestShopFlow`); with `MANIVARD_TEST_DATABASE_URL` set they also run on Postgres.

## Demo exchange

`manivardd` also serves a small demo exchange on `MANIVARD_HTTP_ADDR` (default `:8080`; `off` turns it off). It is
plain HTML, CSS and JavaScript from `web/`, built into the binary with `go:embed`.

- `/`: open a demo account (numbered from 10001) or go to an existing one.
- `/u/{id}`: the account's `W...` deposit address with a copy button and a QR code, balances, every deposit with
  Umbra's verdict and reason and a stellar.expert link, a form to pay from a browser wallet, buttons that send
  assets Umbra refuses, and copyable Stellar CLI commands that send 1 USDC or 5 XLM.
- `/ops`: held and quarantined deposits, newest first, each with the `refund` contract call to run with the admin key.

New deposits appear without a reload: the page listens on `/api/events` (Server-Sent Events). On Dec 16, account
10002 received 2 XLM in tx
[`f3381865…74b2`](https://stellar.expert/explorer/testnet/tx/f338186545a15eec45b3d8eba20de8775ebd3e1f36386258d812a296638374b2)
and the row appeared 8 ms after the Stellar CLI reported the transaction confirmed (measured with Playwright).

**Paying from a browser wallet.** The deposit page has an asset and amount form that opens Stellar Wallets Kit
2.8.0 with Freighter (the kit's Varial module, which talks to the extension through `@stellar/freighter-api`),
LOBSTR, Albedo, Rabet and Hana. The wallet list is Manivard's own `<dialog>`, because the kit's modal cannot be used
from a keyboard (`docs/ui-qa.md`). A wallet does not need to understand `W...`
addresses: `manivardd` builds the SAC `transfer` to the muxed contract address, simulates it, and returns the
unsigned transaction (`POST /api/pay/build`). The wallet only signs it, and `manivardd` relays it
(`POST /api/pay/submit`). The relay accepts nothing but one transfer of an allow-listed asset to a `W...` address of
this contract (`pay.Check`, tested in `TestCheckRefuses`). On Dec 16 this path sent
[5 XLM](https://stellar.expert/explorer/testnet/tx/32cdd0dfb32e317a30f1f895aaf753b6354e604e41c2bb242865a8e97ff968a4)
and [1 USDC](https://stellar.expert/explorer/testnet/tx/c034376ee3b849c1ffef1aaddf6345a4fb531d50615e38accd7526abb2157118)
to account 10002; both were credited, and each deposit row appeared about 6 s after the click. In that test the
page, the kit and its Hana module were real; the Hana browser extension was replaced by a stand-in
that signed with the Stellar CLI, because the test browser has no wallet extension. On Dec 31 a real Freighter
extension on testnet sent 68 XLM to a payment intent's `W...` address on the hosted contract (mux id 4294967397) in
[`bce25623…`](https://stellar.expert/explorer/testnet/tx/bce2562326c72395c6087a8e3f821c9137e662791c0158061194bffe62b044b9); the destination and mux id are in the transaction, and the owner saw the deposit credited in the hosted
console. Other wallets (LOBSTR, Albedo, Rabet, Hana) have not been tried with a real extension.

The kit is built into `web/static/vendor/stellar-wallets-kit.js` by `scripts/walletkit/build.sh` (versions pinned in
its `package-lock.json`; rebuilding gives the same SHA-256). LOBSTR's module is a separate file,
`stellar-wallets-kit-lobstr.js`, because its signer library `@lobstrco/signer-extension-api` is GPL-3.0 while
Manivard and the rest of the kit are MIT; each file has its licences in a `.LICENSES.txt` next to it. xBull is left
out: its connector package states no licence.

**Watching Umbra refuse a deposit.** With `MANIVARD_DEMO_ASSETS=TRAP=S...,USDC=S...` (testnet issuer secret seeds,
kept in `.env`, testnet only), the deposit page shows "Send 5 TRAP" and "Send 5 look-alike USDC". `manivardd` sends
them from those issuers, so a visitor needs no wallet. On Dec 16 account 10003 received
[TRAP](https://stellar.expert/explorer/testnet/tx/a92f66af20378d1d7e6f7113b39198ac6f7dd4121ef0771294bf025cd05541fd)
and [look-alike USDC](https://stellar.expert/explorer/testnet/tx/ab9e1efc4dfe8bd149f2f95b836c2ff9d5227a6169c3cfaaf06922c0a323d6a0);
both were quarantined with their reasons, about 4 s after the click. Sends are spaced 5 s apart, one at a time.

The console records a refund or a sweep after the operator has run it on chain (deposit detail and the Treasury page); it never signs. The rest of the JSON API is `GET /api/config`,
`POST /api/users`, `GET /api/users/{id}`, `GET /api/deposits?verdict=hold,quarantine` (the default; also `credit`),
`POST /api/demo/send` and `GET /api/qr?data=`.

## Deposit Intelligence

The console's Intelligence page (`/ops/intelligence`) is optional and read-only. It shows deposit and webhook health,
five anomaly rules (webhook failures, deposits waiting too long, seen but not credited, a quarantine spike, repeated
payments to one intent) with their counts, thresholds and evidence links, what needs a person, and an assistant that
explains one deposit from its decision record, policy version, journal entries and webhook deliveries, citing each
by id. It cannot credit, hold, refund or change a policy: it works through an interface with only read methods and
a catalogue of eight typed tools, and there is no SQL in it. With no `MANIVARD_LLM_API_KEY` everything but free-form
questions and rewording still works. The rules, tools and limits are in `docs/intelligence.md`; the tests are
`go test ./internal/intelligence/... ./internal/api -run Intelligence`.

## The three demo cases

`examples/marketplace` is Kettle & Kiln, a multi-seller marketplace for independent makers. It is a product of its
own: its own Postgres database, accounts, catalogue, carts, orders, seller workspace and admin pages (the
pages are in `examples/marketplace/templates`). It happens to use Manivard for payment and nothing else of Manivard's:
`TestOnlyTheSDKIsImported` fails if any non-test file imports more than `sdk/go`. Buyers browse, search and filter, fill
one cart from several sellers, and pay once; the order is split into one parcel per seller, each with its own status.
Sellers open a shop, list products with options, stock and photos, and ship their own parcels. An admin approves
sellers, hides listings and handles orders that need a person. A buyer can open a dispute about one seller's paid parcel;
the buyer, that seller and the admin write in one thread until the admin records an outcome (`TestDisputeThread`,
`TestDisputeThreadIsPrivateToItsParties`). A seller's rating is the average of verified-purchase reviews of its products
and is not shown when there are none (`TestSellerRatingsOnlyFromRealReviews`). Added Dec 22: buyers can save items, see their
payments and ask a seller about a product (`TestSavedItems`, `TestEnquiries`); a buyer's notifications are read from their own
orders, answers and disputes (`TestBuyerNotifications`); sellers get a sales page (`TestSellerAnalytics`); the admin gets an
account list and an append-only audit log of admin actions (`TestAuditLogAndUsers`). Lighthouse on the local build (Dec 17, mobile
preset): performance 97 to 100, accessibility 100, best practices 100, SEO 100 on the home, shop, product, sellers
and seller pages. On Dec 23 the pages added on Dec 22 (saved items, payments, notifications, questions, sales, accounts, audit log) were run in light and dark on the mobile and desktop presets: performance 99 to 100, accessibility, best practices and SEO 100 (`docs/ui-qa.md`, section 6); the dispute pages were not run.

The shop's whole Manivard integration is four functions in `examples/marketplace/internal/payments/payments.go`: `CreateIntent`,
`Subscribe`, `Handler` (the signed-webhook endpoint) and `ReconcileOnce`, 87 non-blank, non-comment lines counted on Dec 17. 
Payment goes through Manivard: checkout creates a payment intent, the pay page shows the intent's `W...` address with a QR
code, and a signed webhook marks the order paid, being checked, under review or refunded. Only a verified Manivard event
(or Manivard answering the shop's own server-to-server query) marks an order paid; opening the pay page or a redirect
never does. Duplicate events do nothing (`processed_events`, `TestPaymentEvents`, `TestOnlyAVerifiedEventPays`), a
payment after the window or after a cancel is flagged for an admin, and unpaid orders older than ten minutes are
reconciled against Manivard (`TestReconcileAsksManivard`). Its "Demo controls" page (demo mode only) has a switch that
makes the shop's webhook endpoint answer 503.

What it does not do: pay sellers out (the Finances page shows what is pending and ready to settle and says so), take
card payments, refund automatically (an admin records the refund reference; a dispute outcome is a record, not a payment), or sell real goods. The catalogue is made
up and drawn in code; there are no photographs and no fake reviews (a review needs a delivered order). Prices are in US
dollars and are paid in XLM at a fixed, labelled demo rate (`SHOP_XLM_PER_USD`), not a market price.

```bash
# 1. a deposit contract of your own (the hosted one has a database following it already)
MANIVARD_ADMIN=mv-admin scripts/deploy-testnet.sh        # prints the contract id; allow-lists XLM and Circle USDC
scripts/trap-asset.sh                                    # optional: case 2 runs it for you when the TRAP key is missing
# 2. the daemon, with quick webhook retries so case 3 takes a minute
MANIVARD_CONTRACT=C... DATABASE_URL=postgres://... MANIVARD_WEBHOOK_MAX_ATTEMPTS=3 MANIVARD_WEBHOOK_BACKOFF=2s MANIVARD_REDRIVE_AFTER=5s \
  MANIVARD_WEBHOOK_ALLOW_PRIVATE=1 go run ./cmd/manivardd
# 3. the shop (a second terminal; needs its own Postgres database), then a case (a third)
DATABASE_URL=postgres://.../shop MANIVARD_URL=http://127.0.0.1:8080 SHOP_ASSET=native SHOP_SEED=1 SHOP_DEMO=1 \
  go run ./examples/marketplace                          # http://127.0.0.1:8081; demo logins are on /login
scripts/demo-success.sh
scripts/demo-quarantine-refund.sh
scripts/demo-webhook-recovery.sh
scripts/demo-sweep.sh                                    # after a case: sweep the contract's XLM to the treasury
```

`scripts/demo-all.sh` runs the three cases in a row and prints a summary. The scripts need the `stellar` CLI, `curl` and
`jq` (`scripts/doctor.sh quick` checks them). They create and fund the sender key (`mv-sender`, override with
`DEMO_SENDER`) and issue the `TRAP` asset themselves, and find the contract's admin key in the `stellar keys` store by
asking the contract who its admin is (set `DEMO_ADMIN` to choose one); refunds and sweeps fail with a clear message if
that key is not in the store. `MANIVARD_WEBHOOK_ALLOW_PRIVATE=1` is needed because the shop listens on 127.0.0.1,
which Manivard refuses by default. If Manivard runs with `MANIVARD_OPERATOR_TOKEN`, export the same value when running
case 2 or the sweep, because recording a refund or a sweep needs it.

Run on testnet on Dec 16 2026 against Manivard's own development contract
[`CA3B4YOO…5TPL`](https://stellar.expert/explorer/testnet/contract/CA3B4YOOXXCZRSYJETFEAMDTZ2DZ5SYIR3V4MD3Q57JQQYYEEQSR5TPL)
(deployed in [`3ff49901…`](https://stellar.expert/explorer/testnet/tx/3ff499011f120467d123c16e29ae7a7800742e1171d02a92b2edb566c7b03baf)):

| Case | What happened | Transactions |
|---|---|---|
| 1. Success | Order KK-1001: 2 XLM to the order's `W...` address; credited once; order `paid` | payment [`4643e3fb…`](https://stellar.expert/explorer/testnet/tx/4643e3fbb0e9a65c080e7cf6655f431a4459c8cbc9eec685737ea1c19422ac0c) |
| 2. Quarantine and refund | Order KK-1006: 2 `TRAP` quarantined (`issuer_clawback`, `assay_severity_high`), order `under review`; refunded with the admin key, recorded through `POST /v1/deposits/{id}/refund`; order `refunded` | payment [`c19f1585…`](https://stellar.expert/explorer/testnet/tx/c19f1585bda20277706603ebd7b2a111fa21e19521a819791264018beaf827a2), refund [`d1ac142a…`](https://stellar.expert/explorer/testnet/tx/d1ac142a604b5ffcf7541c6f8984fce3d0fe4b1c5f11ef42d0a2e71d0480e0e2) |
| 3. Webhook down, then recovered | Order KK-1005: endpoint off, 2 XLM credited anyway, order stayed `awaiting payment`, a `webhook_delivery_failed` task opened; endpoint back on, reconciliation re-drove the deliveries, order `paid`, tasks closed | payment [`258453ce…`](https://stellar.expert/explorer/testnet/tx/258453ce62f152fa4a23415b8d2ce87c4b26fd1ceb3830a353d040bb0b0dc137) |

A sweep moves the contract's XLM to the treasury: the operator runs the contract's `sweep` with the admin key and
records it with `POST /v1/treasury/sweeps`, which posts a journal entry (`treasury` debited, `custody` credited) and a
`treasury.swept` event in one transaction, and moves no deposit. On the dev contract: 6 XLM swept in
[`8f47875c…`](https://stellar.expert/explorer/testnet/tx/8f47875cbea5f2175c01edce6ca52d6a070bdcdec6db528761c047b3ecf7c0af),
then 2 XLM in [`b26a2f07…`](https://stellar.expert/explorer/testnet/tx/b26a2f0747ae24032c349e029e4a0298ae5ba48dda49513deb979d88deca2a73)
(`scripts/demo-sweep.sh`). The quarantined `TRAP` stays in the contract, which refuses to sweep it.

### Confirming a reported refund or sweep

The operator runs `refund` or `sweep` on chain and reports the transaction. Before Manivard records it, it reads that
transaction from the RPC (`getTransaction`, then the deposit contract's own events with `getEvents`) and requires:
for a refund, a `refunded` event with this deposit's `deposit_ref`, its asset contract, its sender as recipient and its
exact amount; for a sweep, a `swept` event for the asset and the exact amount. A transaction that is not found, failed or
holds the wrong event is refused with a 422 and nothing is written (`internal/chainread`, `TestConfirm`,
`TestConfirmAgainstChain`). The check depends on the RPC node's event retention (about seven days on SDF's testnet RPC): an
older transaction cannot be confirmed and is refused. A server built without a confirmer records the hash as given.

The console has a Treasury page (`/ops/treasury`, keyboard `g s`, API `GET /v1/treasury`): per asset, what the contract
holds in the journal, what customers are owed, what is held or quarantined, what has been swept and what a sweep may
take, with the sweep command and a form to record it. It does not sign anything: the admin key stays with the operator.

### The hosted shop

The marketplace is also hosted: https://kettle-and-kiln.fly.dev (Fly app `kettle-and-kiln`, config in
`examples/marketplace/fly.toml` and `Dockerfile`), with its own database. It places orders on the hosted Manivard and
receives its signed webhooks at `/hooks/manivard`.

On Dec 17 the first, much simpler version of the shop (in-memory orders) was run against the hosted Manivard with the
three scripts, and the transactions below come from those runs. It was replaced the same day by the marketplace described above;
the transactions are real and Manivard's, but the order numbers belong to the old shop. The scripts were then re-run
against the new marketplace and a local Manivard on Dec 17 (all three passed). The new marketplace was then deployed and
run against the hosted Manivard: case 1 (payment [`9e302c9a…`](https://stellar.expert/explorer/testnet/tx/9e302c9a9a8b2aac85321e50d64104dcb4dcac3d426ba9b2739ccba60883648e), order `paid`) and case 3 (payment
[`ac31d5b3…`](https://stellar.expert/explorer/testnet/tx/ac31d5b3b12ec2af15601a32dc5058aaf2d909a91c5cd7d5906af52a373569a2), order `paid` after recovery). Case 2 was re-run on the hosted pair on Dec 17 (order KK-LSLQ6, deposit 46): 1 `TRAP` payment
[`7a763b63…`](https://stellar.expert/explorer/testnet/tx/7a763b63f461398ee2cc2b083e8485813e5e4481dd5cb9f483b05fce3cc4f4ef) was quarantined for `issuer_clawback` under `manivard-testnet` v2, then refunded in
[`44c4a3d7…`](https://stellar.expert/explorer/testnet/tx/44c4a3d70b9bf72756c4856200a48767c054355279918750352bde5f4f939638) and recorded; the order shows `refunded`. The case 2 hashes in the table below are from the old shop.

Three screen recordings of the cases were made on the hosted pair on Dec 17 with `scripts/video/record.js`: case 1 order KK-3DGPW (payment [`24f1b4e7…`](https://stellar.expert/explorer/testnet/tx/24f1b4e7da5f7d3db3b0139683c582ff34d104c4937c665f60fc8d9c3adab1d7)), case 2 order KK-J6A9Q (`TRAP` payment [`4661540b…`](https://stellar.expert/explorer/testnet/tx/4661540bc9ef9b6ce8b358730390b69ce5d4b6b0d02fbe14663aefd3a82d2e5c), refund [`9b186af1…`](https://stellar.expert/explorer/testnet/tx/9b186af155e1260120f45d5a1f19c5b20a16e732e8ca6d4d8d7c62caf7671e4a)) and case 3 order KK-BM7NU (payment [`286bf478…`](https://stellar.expert/explorer/testnet/tx/286bf4781c973223039656c242f26778a01958b856bb6b4711e45eef572b444a)). Earlier attempts at case 2 the same day left two more `TRAP` deposits quarantined on the hosted instance.

| Case | Old shop's order | Transactions |
|---|---|---|
| 1. Success | KK-1001, 2 XLM, `paid` | payment [`ba030bae…`](https://stellar.expert/explorer/testnet/tx/ba030bae5962ae05fdcbf6055a43760e686cffe358c00c8494ba11f9649be22d) |
| 2. Quarantine and refund | KK-1002, 2 `TRAP`, `refunded` | payment [`f5965003…`](https://stellar.expert/explorer/testnet/tx/f5965003b23bb81ec7cfc7ff01e44643aa99d45e05d3b3d4497443b497f492ef), refund [`b02e82c7…`](https://stellar.expert/explorer/testnet/tx/b02e82c7479c936aa4de528f523eebc911c9de39e416813bb97bb1136ff2d101) |
| 3. Webhook down, then recovered | KK-1003, 2 XLM, `paid` after recovery | payment [`eb3ad645…`](https://stellar.expert/explorer/testnet/tx/eb3ad6451c3c82549f7a6fa9bf71d35ca2bf8fd239e23215e864d74099e4bded) |
| Sweep | 4 XLM to the treasury, recorded | [`c5946f74…`](https://stellar.expert/explorer/testnet/tx/c5946f74a220593d06384f86786cf267a9329f5e941474cc0ec6d57b81a11fbd) |

The hosted Manivard runs with `MANIVARD_WEBHOOK_MAX_ATTEMPTS=3`, `MANIVARD_WEBHOOK_BACKOFF=2s` and `MANIVARD_REDRIVE_AFTER=5s` so case 3 takes a minute.

After the on-chain confirmation was added, the hosted pair ran case 1 (order KK-DKFTE, payment [`40d91c95…`](https://stellar.expert/explorer/testnet/tx/40d91c954ad71499cbda197bc9937f1fe3602468ed6ff700043c02c90cfb1d77)), case 2 (KK-Z6JQX, payment [`7c1f0134…`](https://stellar.expert/explorer/testnet/tx/7c1f013493564f59bc4fcac7e3e97124aaa44d2e87aa45d3ade3c0158f87c485), refund [`8e69cb82…`](https://stellar.expert/explorer/testnet/tx/8e69cb82d2b22c3ad95d5c155c25495976e8ed3c5f3b4befebeae77f84ca0fbf)) and a sweep ([`2db1e707…`](https://stellar.expert/explorer/testnet/tx/2db1e707a1baf3556f5991ef340afd6f2f29d74c4471521ae5e371218ddae229)); each refund and sweep was recorded only after Manivard read its event from the chain.

On Dec 22 the hosted database was moved to a larger Postgres plan (Fly managed Postgres, "Basic") after the small one stalled
under the new pages, and the three cases were re-run on the hosted pair afterwards (Dec 22 and 23). Case 1: order KK-LXJXS,
payment [`101977ba…`](https://stellar.expert/explorer/testnet/tx/101977ba9eb12885af03549f098efa4635c1c00230791bd1015ccc6d8fede23b)
(deposit 93 credited). Case 2: order KK-W88EA, `TRAP` payment
[`9eac2d80…`](https://stellar.expert/explorer/testnet/tx/9eac2d805c76cf639b090aede1553432a8de733d3fe6a83a0d4345ab5b47869c)
quarantined for `issuer_clawback` (deposit 95), refunded in
[`76583723…`](https://stellar.expert/explorer/testnet/tx/76583723a59bf63c0579e5c3c1f7940139112c22ae5301836a823547199e153f).
Case 3: order KK-CU2RA, payment
[`b79bf4a9…`](https://stellar.expert/explorer/testnet/tx/b79bf4a947918a367fb886d0234aa44a113e2d6d60f539f9d1ca50700f0d7693)
credited as deposit 94 while the shop's endpoint was off, order `paid` after recovery. After the move, `/shop` and
`/api/deposits` answered in 0.17 to 0.25 s over 12 repeated requests; before it they sometimes took 1 to 36 s. The reconciler
still lists 15 open `webhook_delivery_failed` tasks from the slow period; they do not affect any credit.

Correction: the first versions of the demo scripts read the wrong 64-character string out of the Stellar CLI's output
as the refund transaction, so the refund of the hosted order KK-1002 (deposit 6) is recorded in the hosted journal under
a hash that is not a transaction (`b9353f03…`); the real refund is the transaction linked above. The journal is
append-only, so the record is left as it is. The scripts now read the hash from the CLI's `tx/` link, and Manivard
checks a reported refund or sweep against the contract's own events before it records one (see "Confirming a
reported refund or sweep").

## Path to production (mainnet)

Everything here runs on testnet, and nothing has been deployed to mainnet. Moving to mainnet is mostly
configuration:

- Deploy the contract to mainnet with `scripts/deploy-testnet.sh` changed to the mainnet network, and allow-list
  Circle's mainnet USDC, `USDC:GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN` (the issuer SDF's own
  [disbursement platform](https://github.com/stellar/stellar-disbursement-platform-backend/blob/develop/internal/services/assets/assets_pubnet.go)
  uses).
- Run `manivardd` with `MANIVARD_RPC_URL` set to a mainnet RPC provider, `MANIVARD_NETWORK_PASSPHRASE` set to
  `Public Global Stellar Network ; September 2015` (Horizon then defaults to `https://horizon.stellar.org`), and
  `MANIVARD_POLICY=manivard-public/v2` (the default on that passphrase), which allows XLM and Circle's mainnet USDC.

Two things are not just configuration. The Assay registry the contract checks exists only on testnet, so on mainnet
only allow-listed assets would sweep until a mainnet registry exists. And the contract has not been audited.

## Naming

Both names describe what the parts do.

- **Manivard** joins Máni, the moon in Norse myth, with vörðr, a guardian or watcher: "moon guardian". I chose it
  for the part that keeps watch. It watches every deposit sent to a `W...` address and records whose it is.
- **Umbra** is the darkest part of a shadow. I chose it for the part that keeps unsafe deposits out of a balance: a
  deposit that fails the policy is held or quarantined, kept out of the user's balance, and never swept to the treasury.

## How I use Assay and Plumbline

I built both before this hackathon. Manivard depends on them and copies none of their code. Plumbline runs in CI,
and the deposit contract calls Assay's on-chain registry. Assay's testnet scanning (`-network testnet`, tagged
`v0.1.0` on Dec 16 2026) was added in Assay's own repository during the hackathon window; before it, the daemon's
HTTP check could not scan testnet assets.

**[Assay](https://github.com/use-assay/Assay)** answers one question about a Stellar asset: can its issuer take or
freeze the tokens after you hold them? Umbra needs that answer for every deposit, and Manivard asks it twice:

- **Before crediting (works on testnet):** `manivardd` calls a self-run `assay serve` over its HTTP API
  (`internal/umbra/assayclient`, `MANIVARD_ASSAY_URL`), tested against `github.com/use-assay/assay@v0.1.0`:
  `go install github.com/use-assay/assay/cmd/assay@v0.1.0`, then
  `assay serve -addr 127.0.0.1:8090 -horizon https://horizon-testnet.stellar.org -network testnet`. An issuer that
  can claw back or freeze, or severity high or critical, means `quarantine`; an error, a stale report or an unknown
  asset means `hold`, never `credit`. A report one of whose checks could not conclude is used under policy v2 only
  for what the other checks found (clawback, freeze or high severity quarantine) and never credits; v1 holds it.
  The earlier pin, `4dd20d342fa6`, always scanned against mainnet and answered `502 upstream_unavailable` for
  testnet Horizon, so Umbra held those deposits.
- **Umbra's own issuer check (fallback):** `manivardd` reads the issuer's account flags from Horizon
  (`internal/horizon`, `MANIVARD_HORIZON_URL`) and quarantines an asset whose issuer has `AUTH_CLAWBACK_ENABLED` or
  `AUTH_REVOCABLE`. Under v2 it runs only when Assay is not configured or cannot answer, and the decision then names
  `horizon_flags` as its evidence source; it can quarantine, never credit. This is a plain read of two ledger flags,
  not Assay's engine, which also weighs reputation, home domain and history. Allow-listed assets such as Circle's
  USDC skip it.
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

## Prior work by others

We searched the Stellar Ecosystem DB (Dec 16 2026) and Stellar Raven (Dec 26 2026) and found no other project using CAP-84
(`W...`) addresses for per-user deposits or screening incoming deposits against asset safety data. That covers public
listings and repositories only, so a private or unlisted project could exist, and we do not say Manivard is the first or
the only one. The address idea is not ours: CAP-84 is the protocol's, the Stellar Development Foundation
[promotes it for this use](https://stellar.org/blog/developers/introducing-bell-protocol-30-on-stellar), and exchanges
already do something similar with `M...` addresses. What Manivard adds is the combination: one contract and an id
per customer or payment, plus a safety verdict (Umbra) before anything is credited. The closest project Raven found,
[Stellar Address Kit](https://github.com/Boxkit-Labs/stellar-address-kit), reads a customer id from an `M...` address or a
memo and does not mention `W...` addresses. The searches, their exact queries and the projects compared are in
[docs/prior-work.md](docs/prior-work.md).

## Earlier work

Built by the same author before the hackathon window (Dec 14 2026 17:00 Lagos).

- **Assay** (https://github.com/use-assay/Assay): asset safety scanner, used as a dependency as described above.
  Its testnet scanning (`v0.1.0`, Dec 16 2026) was added in Assay's repository during the hackathon window.
- **Plumbline** (https://github.com/use-plumbline/plumbline): Soroban contract linter.
- **anti-ai-frontend-ui** (https://github.com/Fury03/anti-ai-frontend-ui, MIT): UI skill, vendored under
  `.claude/skills/` at commit `b11cbc7`.

## Pinned versions

| Tool | Version | Where it is pinned |
|---|---|---|
| Stellar CLI | 30.0.1 | `.github/workflows/ci.yml` (release binary, SHA-256 checked); check with `stellar --version` |
| soroban-sdk | 30.0.0 | `contracts/deposit/Cargo.toml` and `Cargo.lock` |
| Go | 1.25 or newer to build (`go.mod`); CI and staticcheck use 1.26 | `go.mod`, `.github/workflows/ci.yml` |
| go-stellar-sdk | v0.9.0 | `go.mod` |
| pgx (Postgres driver) | v5.13.0 | `go.mod` |
| Postgres | 16 | `.github/workflows/ci.yml` (test service) |
| staticcheck | 2026.2.2 | `.github/workflows/ci.yml` |
| Plumbline | v0.1.0 | `.github/workflows/ci.yml` |
| Assay (`assay serve`, run beside `manivardd`) | v0.1.0 | this table and "How I use Assay"; Manivard does not import it |

The network runs Protocol 30 on testnet (RPC `getVersionInfo`). The JS SDK is not a dependency yet; it gets pinned
when the SDK lands.

Install the Stellar CLI from the prebuilt release binary
(https://github.com/stellar/stellar-cli/releases/tag/v30.0.1). `cargo install` works too but compiles for a long
time. soroban-sdk 30 builds a contract only through `stellar contract build`, not plain `cargo build`.

## Checks

```bash
go vet ./... && staticcheck ./... && go test ./...
cd contracts/deposit && cargo test && cargo clippy --all-targets -- -D warnings && stellar contract build
```

`go test` runs the ledger and watcher tests on an in-memory store. To run them on Postgres too, as CI does, point
`MANIVARD_TEST_DATABASE_URL` at a database the tests may create schemas in; each test uses its own schema and drops
it:

```bash
MANIVARD_TEST_DATABASE_URL=postgres://user@localhost:5432/manivard_test go test ./...
```

`cargo test` includes the property test (256 random operation sequences). The same model runs under `cargo-fuzz`,
which needs nightly Rust and `cargo install --locked cargo-fuzz`:

```bash
cd contracts/deposit && cargo +nightly fuzz run sweep_refund -- -max_total_time=600
```
