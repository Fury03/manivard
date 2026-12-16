# Umbra: deposit acceptance and risk evaluation

Umbra evaluates every deposit against verifiable evidence and a versioned acceptance policy before Manivard credits
it. It does not claim to know whether a deposit is "good" or "bad". It makes an informed, traceable acceptance
decision, and says which requirement decided it, on what evidence, under which policy version.

A deposit can be valid on Stellar and still not be one the application should credit: the asset may not be the one
it asked for, its issuer may be able to claw it back, the amount or the payment reference may be wrong, or, in a
case Manivard does not cover, the source of the funds may raise a compliance question. These are different problems
with different evidence, so Umbra keeps them in separate layers.

## The three layers

| Layer | Question | Evidence | Status |
|---|---|---|---|
| 1. Asset integrity | Is this exactly the asset the application meant to accept? | Asset code **and issuer** (never the code alone), the allow list in the policy, the issuer's authorization flags (clawback, freeze) from Assay or Horizon | Built. `internal/umbra`, policies `manivard-testnet` v1 and v2 |
| 2. Transaction integrity | Does the payment satisfy what was asked? | Destination (a transfer to the contract's `W...` address), attribution by mux id, payment-intent match (exact, under, over, wrong asset, late), duplicate detection on `(tx_hash, event_index)`, events read from closed ledgers | Built. `internal/watcher`, `internal/deposits`, `internal/ledger` |
| 3. Risk intelligence | Are there credible indicators that warrant investigation? | External blockchain analytics, sanctions or adverse-address data, transaction-pattern analysis | **Not built.** No such data source is wired in |

Layers 1 and 2 are deterministic: the same deposit, policy and evidence give the same decision, and Umbra
fails closed (an error, a timeout or an unknown asset gives `hold`, never `credit`). Layer 3 would need data
Manivard does not have. Assay is an asset-safety registry and scanner; it is not a source-of-funds or compliance
tool, and Manivard does not present it as one.

## What a decision looks like

Every decision record carries the verdict, one reason per requirement that decided it, the policy id, version and
hash, the evidence source, the evidence hash, and when the evidence was fetched and the decision made. The deposit
page in the console shows them next to the lifecycle timeline and the journal lines, so an operator sees which
requirement failed, what evidence supports that, and why the deposit was not credited.

| Verdict | Meaning | What follows |
|---|---|---|
| `credit` (accepted) | Every configured requirement is met | The ledger credits the customer exactly once |
| `hold` (needs evidence) | Umbra cannot decide: evidence missing or stale, an unknown asset, an error | Kept out of the balance; Umbra looks again after a delay, or an operator reviews it |
| `quarantine` | A requirement failed: a look-alike issuer, an issuer that can claw back or freeze | Kept out of the balance and out of the sweep; an operator can refund the sender with the contract's `refund` |
| `refund` (an operator outcome, not an Umbra verdict) | The operator returned a quarantined deposit on chain | Recorded in the journal |

There is no separate "rejected" verdict. An unsupported asset is not necessarily malicious (a customer may simply
have sent the wrong token), so it is held or quarantined, recorded, and left for a person, not discarded.

## Why explicit allow lists first

The default policies credit only assets the application names, by code and issuer. Manivard does not claim that
every asset on Stellar has been independently vetted. Accepting arbitrary assets and having Umbra evaluate their
eligibility is a possible later policy; it is not part of this build.

## What Umbra does not do

- It cannot tell that money is illegal by reading a transaction. A transaction hash alone does not establish that
  its sender did anything wrong, and Umbra makes no such claim.
- It does not replace an application's own compliance process. Anything that needs one (screening, reporting,
  review) belongs in that process; Umbra's hold and quarantine give it a place to wait.
- It does not edit its own policy. Released policy versions are frozen files; a change is a new version.
- The intelligence layer (planned, optional) may explain decisions and anomalies. It never credits, holds,
  quarantines or refunds.
