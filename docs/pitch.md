# Pitch and video script

Drafted Dec 17 2026 for the DoraHacks BUIDL page and the 2 to 3 minute video. Every claim below is backed by a
command, a test, a link or a transaction hash, listed in the right-hand column. Where something is not done, it says so.
Change a sentence only if the thing it points to changes.

## One line

Every customer and every payment on Stellar gets its own deposit address, a CAP-84 muxed contract address (`W...`),
and Manivard decides whether each deposit is safe to credit before it counts.

## The idea (BUIDL page, first paragraph)

CAP-84 (Protocol 30, status Implemented) lets one contract hold the funds while each `W...` address is that contract
plus a 64-bit id. A deposit to a `W...` address needs no memo, so a sender who forgets one cannot land money in the
wrong account. Manivard builds deposit infrastructure on that: a Go watcher reads each deposit and attributes it by
its id; **Umbra** checks it against a versioned policy using Assay's asset evidence and decides credit, hold,
quarantine or refund; an append-only, balanced journal credits it once; signed webhooks tell the shop; reconciliation
catches what went wrong; and an optional, read-only assistant explains decisions.

| Claim | Where to check it |
|---|---|
| CAP-84 exists, is implemented, and is in Protocol 30 | [cap-0084.md](https://github.com/stellar/stellar-protocol/blob/master/core/cap-0084.md) (Status: Implemented, Protocol version: 30) |
| Nothing in the Stellar Ecosystem DB uses muxed contract addresses for per-user deposits | the search and the command to rerun it in [docs/prior-work.md](prior-work.md) (searched Dec 16 against commit `8aecb0f`); this is one database, not a survey of the whole ecosystem |
| A `W...` address is the contract plus an id | `go run ./cmd/waddr <C...> <id>`; the address page in the console |
| Crediting happens once | unique key on `(tx_hash, event_index)`; the duplicate, restart and replay tests in `internal/watcher/watcher_test.go`, run on Postgres in CI |
| Umbra fails closed | an error, a timeout or an unknown asset is `hold`; tests in `internal/umbra`; [docs/umbra.md](umbra.md) |
| The contract refuses to sweep what Assay does not clear | one `sweep` of USDC and `TRAP`: USDC swept, `TRAP` refused with reason 2 (not attested) and left in the contract, [`7936eca0…`](https://stellar.expert/explorer/testnet/tx/7936eca099e4cc88101f3f180590315f15fbb64011a4a04e73d1a8fa28eceeb7) |

## What a viewer sees (video script, about 2 minutes 30 seconds)

Record on the hosted demo, https://manivard.fly.dev and https://kettle-and-kiln.fly.dev, in a logged-out browser.
Keep the console's dark or light theme on one setting for the whole take.

| Time | On screen | Say (plain, no slogans) | Proof shown |
|---|---|---|---|
| 0:00 to 0:20 | The top-up page with a `W...` address and its QR code | "This is a deposit address on Stellar testnet. It is one contract plus my account's id, so a sender needs no memo. Each customer and each order gets its own." | the address on the explorer |
| 0:20 to 1:00 | **Case 1.** The shop's checkout, then the pay page, then a send from a wallet, then the order flipping to paid | "A shop order gets its own address. I pay it. Manivard reads the transfer, Umbra checks the asset, the journal credits it once, and a signed webhook tells the shop." | case 1 payment [`9e302c9a…`](https://stellar.expert/explorer/testnet/tx/9e302c9a9a8b2aac85321e50d64104dcb4dcac3d426ba9b2739ccba60883648e) |
| 1:00 to 1:45 | **Case 2.** A `TRAP` payment appears as quarantined, the decision record opens with its reasons, the operator refunds | "This asset's issuer can claw it back. Umbra quarantines it and stores why, with the policy version and the evidence. The operator refunds on chain and records it; Manivard checks the transaction against the contract's own events before it believes it." | payment [`7a763b63…`](https://stellar.expert/explorer/testnet/tx/7a763b63f461398ee2cc2b083e8485813e5e4481dd5cb9f483b05fce3cc4f4ef), refund [`44c4a3d7…`](https://stellar.expert/explorer/testnet/tx/44c4a3d70b9bf72756c4856200a48767c054355279918750352bde5f4f939638) |
| 1:45 to 2:15 | **Case 3.** The shop's demo controls switch its webhook endpoint off, a payment arrives, the console shows the credit and a failed delivery with a task, then the endpoint comes back | "The shop is down. The credit stands, because webhooks never reverse a credit. Retries run, a task is opened, and when the shop is back the order is paid." | case 3 payment [`ac31d5b3…`](https://stellar.expert/explorer/testnet/tx/ac31d5b3b12ec2af15601a32dc5058aaf2d909a91c5cd7d5906af52a373569a2) |
| 2:15 to 2:30 | The README's "How to run" and `scripts/seed-demo.sh` | "To run it yourself: one script deploys your own contract and starts everything with Docker." | the compose run on Dec 17, README "How to run" |

Do not add the Intelligence page to the video unless there is time left: it is optional, and its one live run gave
one wrong sentence (see [docs/intelligence.md](intelligence.md)).

## What not to claim

- Not audited. Plumbline is a linter, not an audit; the contract's own limits are in [security.md](security.md).
- Not a production system: `/v1` has no per-customer authentication except for recording refunds, sweeps and assistant
  questions (security.md, "The HTTP API is open except for three operator routes").
- No real money: testnet only, and the shop pays sellers nothing out.
- Not tested against alternatives or against any provider; nobody's numbers are compared here.
- The compose file as committed has been run once, with the sandbox workarounds listed in the README, not yet on a
  clean second machine.
- The wallet send in case 1 has not been recorded on the hosted pair from a real browser wallet yet; add its
  transaction hash to the README before filming.

## Before recording

- [ ] Hosted Manivard and the shop open from a logged-out browser
- [ ] A real browser-wallet send recorded (Freighter or LOBSTR through the Wallets Kit button), hash in the README
- [ ] Re-run the three cases the day before (`scripts/demo-*.sh`, README "The three demo cases") so the video matches the repo
- [ ] The repo link, hosted link and video link on the BUIDL page open from a logged-out browser
