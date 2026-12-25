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
| Nothing in the Stellar Ecosystem DB uses muxed contract addresses for per-user deposits | the search and the command to rerun it in [docs/prior-work.md](prior-work.md) (searched Dec 16 against commit `8aecb0f`); this is one database, not a survey of the whole ecosystem; a second search of Stellar Raven's indexes on Dec 26 found no other project using CAP-84 addresses for per-user deposits or screening deposits against asset safety data (not a claim to be first or only) |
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
| 0:20 to 1:00 | **Case 1.** The shop's checkout, then the pay page, then a send from a wallet, then the order flipping to paid | "A shop order gets its own address. I pay it. Manivard reads the transfer, Umbra checks the asset, the journal credits it once, and a signed webhook tells the shop." | case 1 payment [`24f1b4e7…`](https://stellar.expert/explorer/testnet/tx/24f1b4e7da5f7d3db3b0139683c582ff34d104c4937c665f60fc8d9c3adab1d7) |
| 1:00 to 1:45 | **Case 2.** A `TRAP` payment appears as quarantined, the decision record opens with its reasons, the operator refunds | "This asset's issuer can claw it back. Umbra quarantines it and stores why, with the policy version and the evidence. The operator refunds on chain and records it; Manivard checks the transaction against the contract's own events before it believes it." | payment [`4661540b…`](https://stellar.expert/explorer/testnet/tx/4661540bc9ef9b6ce8b358730390b69ce5d4b6b0d02fbe14663aefd3a82d2e5c), refund [`9b186af1…`](https://stellar.expert/explorer/testnet/tx/9b186af155e1260120f45d5a1f19c5b20a16e732e8ca6d4d8d7c62caf7671e4a) |
| 1:45 to 2:15 | **Case 3.** The shop's demo controls switch its webhook endpoint off, a payment arrives, the console shows the credit and a failed delivery with a task, then the endpoint comes back | "The shop is down. The credit stands, because webhooks never reverse a credit. Retries run, a task is opened, and when the shop is back the order is paid." | case 3 payment [`286bf478…`](https://stellar.expert/explorer/testnet/tx/286bf4781c973223039656c242f26778a01958b856bb6b4711e45eef572b444a) |
| 2:15 to 2:30 | The README's "How to run" and `scripts/seed-demo.sh` | "To run it yourself: one script deploys your own contract and starts everything with Docker." | the compose run on Dec 17 and Dec 23, README "How to run" |

Do not add the Intelligence page to the video unless there is time left: it is optional, and its one live run gave
one wrong sentence (see [docs/intelligence.md](intelligence.md)).

The scene hashes above are from the recordings made on Dec 17 with `scripts/video/record.js` (orders KK-3DGPW, KK-J6A9Q, KK-BM7NU):
the hosted demo shows those orders. `scripts/video/voiceover.py` adds a synthetic narration; say so where the video is posted.

### Newer runs for the same scenes (Dec 22 to 23)

Use these if the video is re-recorded on the current console and shop. Each row is a run of the matching script; the
transaction opens on the explorer and the order and deposit numbers are in the README ("The hosted shop" and "How to run").

| Scene | Where it ran | Order | Transactions |
|---|---|---|---|
| Case 1 | hosted pair, after the database move (Dec 23) | KK-LXJXS | payment [`101977ba…`](https://stellar.expert/explorer/testnet/tx/101977ba9eb12885af03549f098efa4635c1c00230791bd1015ccc6d8fede23b) |
| Case 2 | hosted pair (Dec 23) | KK-W88EA | `TRAP` payment [`9eac2d80…`](https://stellar.expert/explorer/testnet/tx/9eac2d805c76cf639b090aede1553432a8de733d3fe6a83a0d4345ab5b47869c), refund [`76583723…`](https://stellar.expert/explorer/testnet/tx/76583723a59bf63c0579e5c3c1f7940139112c22ae5301836a823547199e153f) |
| Case 3 | hosted pair (Dec 23) | KK-CU2RA | payment [`b79bf4a9…`](https://stellar.expert/explorer/testnet/tx/b79bf4a947918a367fb886d0234aa44a113e2d6d60f539f9d1ca50700f0d7693) |
| "How to run" scene | docker compose, new contract [`CCIIHEKP…4OQVAN`](https://stellar.expert/explorer/testnet/contract/CCIIHEKPO53TOV2JIOXGMZG46NRGINGQGREA6TBUYQBK72H4R44OQVAN), `scripts/demo-all.sh` | KK-EAWLC, `TRAP` payment, KK-CERV2 | payments [`6c9c0fce…`](https://stellar.expert/explorer/testnet/tx/6c9c0fce29b58337ab7f159ebb4a165fb1b131e3c20a1152a2cecb32c4b9dcb1), [`46cd28ba…`](https://stellar.expert/explorer/testnet/tx/46cd28bae1ac2bd145b6f27ccb9034db4dc72436867d102ea12bee96cde16a8f) (refund [`911dec13…`](https://stellar.expert/explorer/testnet/tx/911dec1381f9eda0f3bd3ade3c4a9f902940331c966a413bac2530cb70238267)), [`cb9ee829…`](https://stellar.expert/explorer/testnet/tx/cb9ee829fb4b19d18d9f8252d20c375556100de204d2782be18203481239b6f3) |

Re-recording on Dec 23 (`scripts/video/record.js`, hosted pair): case 1 order KK-MFZK2, payment [`b3aee819…`](https://stellar.expert/explorer/testnet/tx/b3aee819d32239b8605707f7c2b416c408b82717fe1308a5c063f60cfcbfb25a); case 2 order KK-W6W3G, `TRAP` payment [`7b2386df…`](https://stellar.expert/explorer/testnet/tx/7b2386df2b03a75566b5f0a2fc812e31e813d930038b6c005d45084d1c05d67e), refund [`5782621d…`](https://stellar.expert/explorer/testnet/tx/5782621d591d85ebcbbf33245155c0a9a2ff7293c5028c520d1d79b5171fed37); case 3 order KK-CG36T, payment [`4ca29ab0…`](https://stellar.expert/explorer/testnet/tx/4ca29ab0d449c55cfc84df2af087bf6385de52b7ac1c3486d1e1dcee576032db). The first attempt at case 3 failed: the reconciler re-drove the failed deliveries once while the shop's endpoint was still off, and its 10-minute spacing then blocked the re-drive that would have worked. `MANIVARD_REDRIVE_AFTER=5s` (hosted and compose) fixes that; the second attempt passed. The three takes run 47 s, 62 s and 126 s (3 min 55 s in all, with a synthetic voice), longer than the 2:30 script, so cut them to fit.

In the 2:15 scene, `scripts/demo-all.sh` is the one command that runs all three cases after `scripts/seed-demo.sh`.

## What not to claim

- Not audited. Plumbline is a linter, not an audit; the contract's own limits are in [security.md](security.md).
- Not a production system: `/v1` has no per-customer authentication except for recording refunds, sweeps and assistant
  questions (security.md, "The HTTP API is open except for three operator routes").
- No real money: testnet only, and the shop pays sellers nothing out.
- Not tested against alternatives or against any provider; nobody's numbers are compared here.
- The compose file as committed has been run on Dec 17 and Dec 23 with the sandbox workarounds listed in the README (the
  Dec 23 run passed all three cases from a key store with no earlier keys), not yet on a clean second machine.
- The wallet send in case 1 has not been recorded on the hosted pair from a real browser wallet yet; add its
  transaction hash to the README before filming.

## Before recording

- [ ] Hosted Manivard and the shop open from a logged-out browser
- [ ] A real browser-wallet send recorded (Freighter or LOBSTR through the Wallets Kit button), hash in the README
- [ ] Re-run the three cases the day before (`scripts/demo-*.sh`, README "The three demo cases") so the video matches the repo
- [ ] The repo link, hosted link and video link on the BUIDL page open from a logged-out browser
