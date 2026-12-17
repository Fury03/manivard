# Manivard Intelligence

Optional and read-only. It reads Manivard's own records and says what they show, citing each record by id. It
never credits, holds, quarantines, refunds, sweeps or changes a policy. With no language-model key everything
below works except free-form questions and rewording.

Console page: **Intelligence** (`/ops/intelligence`, shortcut `g n`). API: `GET /v1/intelligence/overview`,
`/anomalies`, `/explain/{deposit_id}` and `/tools`; `POST /v1/intelligence/ask`.

## What it can and cannot do

| It can | It cannot |
|---|---|
| Count deposits, deliveries and tasks | Change any record. It receives an `intelligence.Reader`, an interface with only read methods; a test lists them and a second test snapshots the store before and after every tool |
| Raise an anomaly when a rule's threshold is crossed | Say a payment is fraud. An anomaly is a signal to look, with the records that raised it |
| Explain one deposit from its records | State anything a record does not show. Each sentence carries the ids it came from |
| Answer a question with the eight tools below | Write or run SQL. Tool inputs are typed and checked against a schema; an unknown tool or an unexpected field is refused |

## Anomaly rules

Each rule has a window, a threshold, a count and a list of evidence records. Defaults (`intelligence.DefaultConfig`):
window 24 hours, the rest below. A rule that has not crossed its threshold is silent.

| Rule | Fires when | Default threshold | Evidence |
|---|---|---|---|
| `webhook_failures` | deliveries created in the window ended `failed` (all attempts used) | 1 or more; **high** if half or more of the window's deliveries failed | each failed delivery and the deposit its event belongs to |
| `verification_pending_too_long` | a deposit has been between detection and credit (detected, attributed, verification pending, verified, credit pending) since its last transition | 5 minutes | the deposits |
| `observed_not_credited` | an open `verified_not_credited` task, or a deposit in `credit_failed` or `reconciliation_required` | any | the tasks and deposits |
| `quarantine_spike` | deposits whose Umbra verdict is quarantine and that closed in the window | 3 or more | the deposits |
| `repeated_intent_payments` | one payment intent received several deposits in the window | 2 or more | the intent and its deposits |

Thresholds are the fields of `intelligence.Config`. They are not configurable by environment variable yet.

## Explanations

`GET /v1/intelligence/explain/{id}` builds the explanation from the deposit's own rows, in order:

1. the deposit (amount, asset, sender, transaction, event index, ledger);
2. its attribution (customer or payment intent, and how the amount matched);
3. every Umbra decision: verdict, policy id and version, each evidence source and whether it answered, the evidence
   hash and fetch time, and the reasons;
4. the lifecycle (each state and who moved it);
5. every journal entry with its lines;
6. every webhook delivery with its status and attempts.

This text is built without a model. With a key, `?rephrase=1` asks the model to reword those facts in plain
sentences. The wording is kept only if every citation in it is one of the explanation's own; otherwise the
deterministic text stands and the response says why.

## The tool catalogue

Fixed in `internal/intelligence/tools`. Each tool returns its data and the ids of the records it read.

| Tool | Input | Reads |
|---|---|---|
| `list_deposits` | `state?`, `limit?` (1 to 50) | deposits, newest first |
| `explain_deposit` | `deposit_id` | the explanation above |
| `list_intents` | `status?` (`open`, `paid`, `expired`), `limit?` | payment intents |
| `get_intent` | `intent_id` | one intent and the deposits to its address |
| `list_deliveries` | `status?`, `deposit_id?`, `limit?` | webhook deliveries |
| `list_reconciliation_tasks` | `status?` (`open`, `closed`) | reconciliation tasks |
| `list_anomalies` | none | the rules above, evaluated now |
| `get_balances` | none | journal balances by account and asset |

`GET /v1/intelligence/tools` returns the same list with each tool's JSON input schema.

## Questions (needs a key)

`POST /v1/intelligence/ask {"question": "..."}` sends the question and the tool schemas to the Anthropic Messages
API. The model chooses tools and arguments; Manivard runs them and returns their results. The loop stops after six
rounds. The reply is then checked:

- every `[kind:id]` citation in it must be a record some tool returned in this conversation;
- if one is not, the model is told once and asked to rewrite;
- a citation still not returned is removed from the text and listed in `dropped`, never shown as a fact.

The response lists the tools called and the records cited. When an operator token is set
(`MANIVARD_OPERATOR_TOKEN`), asking needs it, because each question costs a model call.

## Configuration

| Variable | Meaning |
|---|---|
| `MANIVARD_LLM_API_KEY` | An Anthropic API key. Lives only in `.env` or the host's secret store, never in the repository. Unset: questions return 503 and rewording is declined |
| `MANIVARD_LLM_MODEL` | Model id; default `claude-haiku-5-5` |

## What is not here

- No statistical or learned anomaly detection; the rules are counts over a window.
- The assistant has not been run against the live model API in this repository's tests: they use a stand-in server
  that returns scripted replies, which checks the loop, the citation check and that the key is sent only as a header.
  A first run with a real key is noted in the README when it has been done.
- Thresholds are code constants, not settings.
