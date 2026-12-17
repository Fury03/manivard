# Deposit lifecycle

This is the spec for Manivard's financial core: how a deposit moves from "seen on chain" to "credited", who may move
it, what gets written to the journal, and how payment intents are matched. The code follows this file:
`internal/deposits/lifecycle` (states, transitions, the machine), `internal/deposits/intents` (matching),
`internal/ledger` (storage, journal, migrations) and `internal/umbra` (decisions). Each rule below names the test
that checks it.

## 1. Addresses and attribution

Every deposit arrives at a muxed contract address (`W...`, CAP-84): the deposit contract's id plus a 64-bit mux id.
The SAC `transfer` event carries that id as `to_muxed_id`. The mux id says who the deposit belongs to:

| Mux id | Belongs to | Customer id |
|---|---|---|
| below 2^32, registered in `users` | a top-up account (the demo exchange) | the id in decimal |
| 2^32 and up, in `payment_intents` | one payment intent | the intent's `customer_id` |
| anything else, or no mux id | nobody | none: the deposit is `unattributed` |

Payment intents take their mux ids from their own sequence, starting at 2^32 (4,294,967,296), so an intent address
can never collide with a top-up account. A deposit is never assigned to a guessed customer.

## 2. States

| State | Meaning |
|---|---|
| `detected` | The watcher read a transfer into the contract. Recorded once per `(tx_hash, event_index)`. |
| `attributed` | The mux id resolved to a customer (and an intent, if it is an intent address). |
| `unattributed` | The mux id resolved to nobody. Never credited automatically. |
| `verification_pending` | Umbra is deciding. |
| `verified` | Umbra's decision is `credit`. |
| `held` | Umbra could not decide safely (missing or stale evidence, over a ceiling, needs an operator). |
| `quarantined` | Umbra refused the asset (look-alike, clawback or revocable issuer, high severity). |
| `credit_pending` | The ledger is about to post the credit. |
| `credited` | One balanced journal entry credits the customer. Final. |
| `credit_failed` | Posting the credit failed; nothing was posted. |
| `refunded` | The quarantined funds were returned on chain. Final. |
| `reconciliation_required` | A person or the reconciler must look at it. |

`detected` is written and left in the same transaction: a deposit is stored with its `detected` transition and its
`attributed` or `unattributed` transition together, so no deposit is ever left in `detected`.

## 3. Transitions

Only `internal/deposits/lifecycle` changes a deposit's state. Every change is a row in `deposit_transitions`
(from, to, actor, reason, time), written in the same transaction as the state, any journal entry and the outbox
events. A transition not in this table is refused twice: by `lifecycle.Allowed` in Go, and by a foreign key from
`deposit_transitions` to the `allowed_transitions` table in Postgres, which a test keeps equal to the Go table.
The state update is conditional (`WHERE state = from`), so two workers racing on one deposit cannot both move it.

| From | To | Actor | When |
|---|---|---|---|
| (new) | `detected` | watcher | a transfer event into the contract is read for the first time |
| `detected` | `attributed` | watcher | the mux id is a registered account or an intent |
| `detected` | `unattributed` | watcher | the mux id is neither, or there is none |
| `attributed` | `verification_pending` | umbra | Umbra starts |
| `verification_pending` | `verified` | umbra | decision `credit` |
| `verification_pending` | `held` | umbra | decision `hold` |
| `verification_pending` | `quarantined` | umbra | decision `quarantine` |
| `held` | `verification_pending` | umbra | re-evaluation once the evidence that was missing can be fetched |
| `verified` | `credit_pending` | ledger | the ledger takes the deposit |
| `credit_pending` | `credited` | ledger | the credit entry is posted |
| `credit_pending` | `credit_failed` | ledger | posting failed; the reason is recorded |
| `credit_failed` | `credit_pending` | reconciler | safe retry: the journal's unique key makes a second credit impossible |
| `credit_failed` | `reconciliation_required` | reconciler | the retry limit is reached |
| `held` | `credit_pending` | operator | an authorised review releases it; who and why are recorded |
| `quarantined` | `credit_pending` | operator | an authorised review overrides Umbra; who and why are recorded |
| `quarantined` | `refunded` | operator | the contract's `refund` for this `deposit_ref` succeeded on chain; the operator reports the transaction with `POST /v1/deposits/{id}/refund` (`{operator, refund_tx}`), and Manivard confirms the transaction on chain first: a `refunded` event with this `deposit_ref`, asset, recipient and amount (`internal/chainread`) |
| `unattributed` | `reconciliation_required` | reconciler | opened for a person |
| `held` | `reconciliation_required` | reconciler | opened for a person |
| `quarantined` | `reconciliation_required` | reconciler | opened for a person |
| (new) | `credited`, `held`, `quarantined`, `unattributed` | migration | deposits recorded before the lifecycle existed (migration 003 only) |

`credited` and `refunded` are final: nothing leaves them. Test: `TestTransitionTable`, `TestIllegalTransitionRefused`
(Go and Postgres).

## 4. Invariants

Each one has a test; the test names are in brackets.

1. **A deposit is credited at most once.** Replaying the same event 100 times creates one deposit, one credit entry
   and one balance change. Backed by the unique key on `deposits (tx_hash, event_index)` and on
   `journal_entries (deposit_id, kind)`. [`TestReplay100GivesOneCredit`]
2. **A quarantined deposit reaches `credit_pending` only through an authorised operator review, recorded.** Only
   the `operator` actor has that transition, and the review's author and reason are stored on it.
   [`TestQuarantineNeedsOperatorReview`]
3. **A webhook failure never reverses a credit.** Delivery reads the outbox; it has no path to a state change or a
   journal entry. (`TestDeadEndpointKeepsCredit` in `internal/events`.)
4. **A repeated observation never creates a financial entry.** A second observation of a stored deposit changes
   nothing but the watcher's cursor. [`TestReplay100GivesOneCredit`]
5. **Missing or stale evidence never becomes `verified`; it is `held`.** Umbra checks each piece of evidence's age
   against the policy before using it. [`TestStaleOrMissingEvidenceHolds`]
6. **An unattributable deposit stays `unattributed`.** No automatic actor has a transition out of it except to
   `reconciliation_required`. [`TestUnknownMuxStaysUnattributed`]
7. **Every state change writes its event to the outbox in the same database transaction.**
   [`TestEveryTransitionWritesItsEvent`]

## 5. Payment intents

`POST /v1/payment-intents {customer_id, order_id, asset, amount, expires_at}` creates an intent with its own mux id
and returns its id (`pi_...`) and its `W...` address. `asset` is `native` or `CODE:ISSUER` (never a code alone);
`amount` is in units with up to 7 decimals; `expires_at` is RFC 3339 and defaults to one hour from now (at most
30 days). `GET /v1/payment-intents/{id}` returns its status, the amount received and its deposits.

Intent states: `open`, `partially_paid`, `paid`, `expired`. Matching happens when a deposit to the intent's address
is **credited** (a held or quarantined deposit pays nothing until it is). Lateness is judged by the ledger close
time of the payment, not by when Manivard processed it, so replays give the same answer.

| Payment | Result | `intent_match` |
|---|---|---|
| Exact amount, right asset, before expiry | intent `paid`, deposit credited to the customer | `exact` |
| Less than the amount | intent `partially_paid`, stays open until expiry; credited to the customer, flagged | `under` |
| Enough in total over several payments | intent `paid` once the total reaches the amount | `exact` or `over` |
| More than the amount | intent `paid`; all of it credited to the customer, flagged for review | `over` |
| Wrong asset | Umbra decides as usual; if credited, credited to the customer; intent unchanged | `wrong_asset` |
| After expiry | credited to the customer; intent stays `expired`; a `late_intent_payment` task is opened | `late` |
| Unknown mux id | `unattributed`; never assigned to a guessed customer | (none) |

An intent past its `expires_at` that is not `paid` is marked `expired` by the lifecycle runner (event
`payment_intent.expired`). A payment made before the expiry but processed after it (the watcher was behind) still
pays the intent. Customer `W...` addresses of the demo exchange are top-up intents with no amount: every credited
deposit counts, `intent_match` is `top_up`.

Tests: `TestIntentMatching` (pure rules), `TestIntentExpiredUnderOver` (through the lifecycle and store).

## 6. Accounts and the journal

The journal is the source of truth for money. `journal_entries` and `journal_lines` are append-only: triggers refuse
`UPDATE`, `DELETE` and `TRUNCATE`, and `UPDATE`, `DELETE` and `TRUNCATE` are revoked from `PUBLIC`. (The service
connects as the tables' owner in the demo, so the triggers are what actually stop it.) Corrections are new,
compensating entries.

Each entry is for one asset and one deposit, and has a `kind` that is unique per deposit. A deferred constraint
trigger refuses to commit an entry whose debits and credits differ or that has fewer than two lines.

The deposit contract holds the funds, so every deposit starts as an increase of `custody`. Where it rests after
that is one account, and every move debits the account it rests in and credits the next:

| Event | Kind | Debit | Credit |
|---|---|---|---|
| credited (from `verified`) | `credit` | `custody` | `customer:<customer_id>` |
| held | `hold` | `custody` | `held` |
| quarantined | `quarantine` | `custody` or `held` | `quarantine` |
| unattributed | `unattributed` | `custody` | `unattributed` |
| credited after a hold or an operator review | `credit` | `held` or `quarantine` | `customer:<customer_id>` |
| refunded | `refund` | `quarantine` | `custody` |

| swept to the treasury (kind `sweep`, no deposit) | `sweep` | `treasury` | `custody` |

`custody` is an asset (debit-normal); the others are what Manivard owes or has yet to decide (credit-normal). So, per
asset, `custody` always equals the sum of the other accounts, and it should equal the contract's on-chain balance
less what was swept (reconciliation, M7, checks that). A customer's balance is credits minus debits on
`customer:<id>`.

A sweep moves what the contract holds of one asset to the treasury. It belongs to no deposit and customers are
still owed what they paid; it is unique per (transaction, asset). It is refused if it is more than `custody` less
what is `held`, `quarantine` and `unattributed`, because a refund or a review still needs those funds in the
contract. [`TestStores/*/sweeps`, `TestRecordSweep`]

Every credit entry records the deposit id, tx hash, payment intent, customer, asset (code and issuer), the Umbra
decision and its policy id and version.

`account_balances` is a projection of the journal, kept by a trigger on `journal_lines` in the same transaction.
Tests: `TestJournalBalances` (every entry balances, the projection equals a fresh sum over the lines, a broken entry
is refused, an update or delete is refused).

### Opening entries

Deposits recorded before the journal existed (testnet runs from M1 to M4) are brought in by migration 003: each gets
its state from its old verdict (`credit` with a user id: `credited`; `hold`: `held`, or `unattributed` when it had
no user id; `quarantine`: `quarantined`), one transition by the `migration` actor, and one opening entry from the
table above with the memo `opening entry (migration 003)`. Before dropping the old `balances` table, the migration
checks that the projection equals it for every account and asset, and aborts if it does not.
Test: `TestMigrationOpeningEntries`.

## 7. Decision records

Every Umbra verdict is stored in `decisions` (append-only): `deposit_id`, `decision` (`credit`, `hold` or
`quarantine`), `reason_codes`, `reasons` (sentences), `evidence_source` (`allow_list`, `policy`, `horizon_flags`,
`assay` or `none`), the evidence itself, `evidence_hash` (SHA-256 of its canonical JSON), `evidence_fetched_at`,
`policy_id`, `policy_version`, `evaluated_at`. A deposit can have several (a hold, then a re-evaluation); the latest
is copied onto the deposit for listing.

Policies are versioned JSON files in `internal/umbra/policies/` (`<id>/v<version>.json`), embedded in the binary.
A released version is never edited; a change is a new version. The evaluation is a pure function of the policy, the
deposit, the recorded evidence and the evaluation time, so a stored decision re-evaluated with its recorded policy
version and evidence gives the same verdict. Test: `TestReevaluateStoredDecision`.

Fail closed: any error, timeout, unknown asset, missing evidence or evidence older than the policy allows gives
`hold`, never `credit`. Tests: `TestFailsClosed`, `TestStaleOrMissingEvidenceHolds`.

## 8. Events

Written to `outbox_events` in the same transaction as the change that caused them, and delivered as signed webhooks
(section 9):

| Transition into | Event |
|---|---|
| `detected` | `deposit.detected` |
| `attributed` | `deposit.attributed` |
| `verification_pending` | `deposit.verification_started` |
| `verified` | `deposit.verified` |
| `held` | `deposit.held` |
| `quarantined` | `deposit.quarantined` |
| `credited` | `deposit.credited` |
| `refunded` | `deposit.refunded` |
| `reconciliation_required` | `deposit.reconciliation_required` |
| intent becomes `paid` | `payment_intent.paid` |
| intent becomes `expired` | `payment_intent.expired` |
| the operator records a sweep | `treasury.swept` (no deposit; data: asset, amount, tx_hash, operator) |

`unattributed`, `credit_pending` and `credit_failed` write no event of their own; the reconciler's task (M7) is what
reports them. A webhook delivery that gives up writes `webhook.delivery_failed` (section 9).

The outbox is append-only in Postgres, like the journal.

## 9. Webhooks

`internal/events` delivers the outbox. A subscription (`POST /v1/webhook-subscriptions`, a URL and optional event
types) receives the events written after it was made.

1. **Fan-out.** The dispatcher makes one delivery per (event, subscription), with a unique key on the pair, and marks
   the event fanned out in the same transaction. Running it twice, or two dispatchers at once, makes no second
   delivery.
2. **Claim.** Due deliveries are leased for 30 s (`FOR UPDATE SKIP LOCKED`). If the dispatcher dies mid-request,
   nothing is recorded; the lease runs out and the same event, same id and same body, is sent again. Delivery is
   at least once: receivers de-duplicate on the event id.
3. **Send.** `POST` with `Manivard-Event-Id`, `Manivard-Event-Type` and
   `Manivard-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, "<t>." + body)>`. A 2xx answer delivers it.
4. **Record.** Every attempt is a row in `webhook_attempts` (append-only): status code or error, duration.
5. **Retry.** After a failure, wait 10 s, doubling, at most 1 h. After 8 attempts (about 21 minutes) the delivery is
   `failed`, and the same transaction opens a `webhook_delivery_failed` reconciliation task and writes a
   `webhook.delivery_failed` event (not sent to the subscription that failed). `POST
   /v1/webhook-deliveries/{id}/retry` sends a failed delivery once more.
6. **Never touches money.** The dispatcher reads the outbox and writes only deliveries, attempts, tasks and events.

`manivardd` refuses to send webhooks to loopback, private, link-local and similar addresses, checked on the address
it actually dials. `MANIVARD_WEBHOOK_ALLOW_PRIVATE=1` lifts that for local development.

Tests: `TestKillDispatcherMidDelivery` (a dispatcher killed with a request in flight, and two crashes after the
receiver answered: every event delivered, duplicates only with the same id and body), `TestDeadEndpointKeepsCredit`,
`TestSubscriptionScope`, `TestPublicAddresses`, and the SDK's `TestShopFlow`, which verifies real signed webhooks.

## 10. Reconciliation

`internal/reconciliation` makes a pass every 30 s (and on `POST /v1/reconciliation/run`). Each mismatch becomes one
open task per type and deposit (`reconciliation_tasks`, unique while open); a re-drive fixes what is safe to repeat and
the task is closed, with a resolution, when the mismatch is gone.

| Task | Found when | Re-drive |
|---|---|---|
| `verified_not_credited` | a deposit has been `verified`, `credit_pending` or `credit_failed` for 2 minutes | the lifecycle's own credit step; the journal's unique key makes a second credit impossible |
| `credited_not_delivered` | a credited deposit's `deposit.credited` event failed to reach a subscriber that asked for it (or was never queued) | retry the failed delivery with the same event id, at most once per 10 minutes; a receiver that already has the event ignores it |

| `chain_balance_mismatch` | for an asset the contract has received, what it holds on chain (the asset contract's `balance`, read by simulation in `internal/chainread`) differs from the journal's `custody` balance, and the same two numbers are seen again 2 minutes later | none: it only reports. An asset with a deposit still in flight is skipped. One task, with no deposit, covers every asset; it closes when the balances agree again |

The reconciler never edits a balance or a journal row, and a webhook failure never reverses a credit.
[`TestVerifiedNotCredited`, `TestCreditedNotDelivered`, `TestChainBalanceMismatch`, `internal/chainread`] Not covered yet:
`observed_not_attributed`. The chain check compares balances only; it does not re-read events, and it cannot tell a
transfer the watcher never saw from a sweep nobody recorded. It also flags funds a contract held before this database
started following it.

A `webhook_delivery_failed` task follows its delivery: while the delivery is `failed` the reconciler re-drives it
(same event id, at most once per 10 minutes), and when it is `delivered` the task is closed with the resolution "the
delivery was retried and delivered". [`TestCreditedNotDelivered`]

## 11. What is not built yet

- Following the contract's `refund` and `sweep` events as they happen. The operator runs both on chain with the Stellar CLI
  and reports the transaction (`POST /v1/deposits/{id}/refund`, `POST /v1/treasury/sweeps`); Manivard confirms it against
  the contract's events before recording it, but a refund or sweep nobody reports is found only by the chain balance check.
- Re-reading the chain's events to find a deposit the watcher missed (only balances are compared).
- Authentication on `/v1`, except that `MANIVARD_OPERATOR_TOKEN`, when set, guards recording a refund or a sweep. The rest of the API is open, which is acceptable on testnet only: anyone who can reach it can read
  deposits and add webhook subscriptions.
