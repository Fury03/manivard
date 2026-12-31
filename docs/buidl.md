# DoraHacks BUIDL page text

Paste the sections below. The video and wallet test links below are filled in. All links open without signing in.

## Name

Manivard

## One line

A Stellar deposit address for every customer and every payment, and a verdict on each deposit before it is credited.

## Description

Every customer, and every payment, gets its own Stellar deposit address: a CAP-84 muxed contract address (`W...`),
new in Protocol 30. One deposit contract holds the funds; each `W...` address is that contract plus a 64-bit id. A
deposit needs no memo, and a sender who forgets one cannot land money in the wrong account.

On top of those addresses Manivard is deposit infrastructure for an exchange, wallet or shop. A Go watcher reads each
deposit from the chain and attributes it by its id. **Umbra** checks it against a versioned policy, using issuer
flags and Assay's asset-safety evidence, and decides credit, hold, quarantine or refund; any error or unknown asset
holds, never credits. An append-only, balanced journal credits each deposit exactly once. Signed webhooks tell the
shop, and a webhook failure never reverses a credit. Reconciliation opens tasks for what went wrong, and an optional,
read-only assistant can explain a decision from the records. The deposit contract also refuses to sweep an asset that
Assay has not cleared.

Kettle & Kiln, a separate demo marketplace with its own database, uses Manivard through the Go SDK to give each order
its own `W...` address and to mark it paid.

## What works, with proof

- Three demo cases on the hosted pair, all on Stellar testnet:
  success ([`9e302c9a…`](https://stellar.expert/explorer/testnet/tx/9e302c9a9a8b2aac85321e50d64104dcb4dcac3d426ba9b2739ccba60883648e)),
  quarantine and refund of a clawback-enabled asset
  ([`7a763b63…`](https://stellar.expert/explorer/testnet/tx/7a763b63f461398ee2cc2b083e8485813e5e4481dd5cb9f483b05fce3cc4f4ef),
  refunded in [`44c4a3d7…`](https://stellar.expert/explorer/testnet/tx/44c4a3d70b9bf72756c4856200a48767c054355279918750352bde5f4f939638)),
  and a webhook outage that recovers
  ([`ac31d5b3…`](https://stellar.expert/explorer/testnet/tx/ac31d5b3b12ec2af15601a32dc5058aaf2d909a91c5cd7d5906af52a373569a2)).
  Run them yourself with `scripts/demo-success.sh`, `demo-quarantine-refund.sh` and `demo-webhook-recovery.sh`.
- The contract refused to sweep `TRAP`, an asset Assay had not attested, while sweeping USDC in the same call
  ([`7936eca0…`](https://stellar.expert/explorer/testnet/tx/7936eca099e4cc88101f3f180590315f15fbb64011a4a04e73d1a8fa28eceeb7)).
- Idempotent crediting, replay and restart tests on Postgres, run in CI along with Plumbline on the contract,
  clippy, staticcheck and gitleaks.
- Every contract id and transaction hash is listed in the README under "On testnet" and "The three demo cases".

## Run it

```bash
git clone https://github.com/Fury03/manivard && cd manivard
scripts/seed-demo.sh
```

It deploys a deposit contract of your own to testnet, starts Manivard, Assay, Postgres and the shop with Docker
Compose, and prints a `W...` address. It needs Docker, the Stellar CLI 30.0.1 with a Rust toolchain, `curl` and `jq`.

## Limits

Testnet only, no real money. The contract and the code are not audited. The `/v1` API has no per-customer
authentication except for recording refunds, sweeps and assistant questions. The shop pays sellers nothing out. The
compose path has been run once, with workarounds for the environment it was tested in, not yet on a second clean
machine. Details are in the README and `docs/security.md`.

## Earlier work

Assay (asset-safety scanner) and Plumbline (Soroban linter) were built by the same author before the hackathon;
Manivard uses Assay through its HTTP API and its on-chain registry and copies none of its code. The
anti-ai-frontend-ui skill is also earlier work. The README's "Earlier work" section has the details and licences.

## Links

- Hosted demo: https://manivard.fly.dev (Manivard) and https://kettle-and-kiln.fly.dev (the shop)
- Repository: https://github.com/Fury03/manivard
- Video: https://vimeo.com/1258959755
- Wallet test transaction on the hosted demo: https://stellar.expert/explorer/testnet/tx/bce2562326c72395c6087a8e3f821c9137e662791c0158061194bffe62b044b9 (68 XLM from a real Freighter
  extension to a payment intent's `W...` address, Dec 31)
