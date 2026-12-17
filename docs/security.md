# Security

How the deposit contract (`contracts/deposit`) stands against SDF's
[Stellar DeFi Security Standards and Best Practices](https://stellar.org/blog/ecosystem/stellar-defi-security-standards-and-best-practices),
section by section, and what the contract itself does. Written Dec 16 2026 for the M2 contract.

**Status: a hackathon project on testnet. Not audited, not production-ready, and not meant to hold real funds.**

## What the contract can do, and who can do it

There is one privileged role, the **admin**, fixed at deploy time. It cannot be changed later, and neither can the
registry address, `max_severity` or `max_age_secs`. There is no upgrade function: the code at an address never
changes.

| Function | Who | What it does |
|---|---|---|
| `sweep(assets, treasury)` | admin | Moves the whole balance of each clean asset to `treasury`. Skips and reports every other asset. At most 10 assets per call. |
| `refund(asset, to, amount, deposit_ref)` | admin | Sends `amount` to `to`, once per `deposit_ref`. |
| `allow(asset)` / `disallow(asset)` | admin | Adds or removes an asset from the allow list, which skips the registry check. |
| `balance`, `check`, `config`, `admin`, `is_allowed`, `is_refunded` | anyone | Read only. |

Each admin function calls `require_auth` on the admin before it reads or writes anything. Users never call the
contract: they deposit with a token `transfer` to their `W...` address.

The admin key can move every asset the contract holds, to anywhere, through `refund`. The sweep gate stops a trap
asset reaching the treasury by mistake. It does not protect against a compromised admin key.

## Checks in the code

- **Auth on every state change.** Unit tests (`every_state_change_requires_the_admin`,
  `a_stranger_cannot_sweep_refund_or_change_the_allow_list`) and the property model check that only the admin's
  auth is ever used and that a stranger's call fails and changes nothing. Plumbline's `missing-auth` rule runs in CI.
- **Amounts.** `i128`. `refund` rejects zero and negative amounts (`InvalidAmount`), tested down to `i128::MIN`.
  `sweep` moves the balance the token contract reports, never a caller-supplied amount. The release profile keeps
  `overflow-checks = true`.
- **Refund at most once.** The `deposit_ref` marker is written before the transfer, and the whole call reverts if
  the transfer fails, so a failed refund leaves no marker (tested). The marker's storage TTL is extended to a year.
- **Fail closed on the registry.** No attestation, a stale one, a failed or panicking registry call, an answer with
  a missing field, or a registry address that is not a contract all refuse the sweep. Each case has a test.
- **No unbounded loops.** `sweep` takes at most 10 assets (`TooManyAssets`).
- **Property and fuzz tests.** `src/model.rs` runs random sequences of deposits, attestations, allow-list changes,
  sweeps and refunds by the admin and by a stranger. After every step it checks that, for each asset, contract
  balance + swept + refunded = deposited, and that each sweep outcome matches the gate's rules. It runs as a proptest
  (256 cases of up to 40 operations in `cargo test`) and as a `cargo fuzz` target (`sweep_refund`): 28,331 runs in
  10 minutes on Dec 16 with no crash, though libFuzzer's inputs only grew to 29 bytes, which is a few operations. Two bugs planted by hand (skipping the
  clawback check, not recording a refund) were each caught.

## The standards, section by section

| Section | Where Manivard stands |
|---|---|
| Security audits | **None.** Hackathon code. Says so here and in the README. Not for real funds. |
| Disclosure and bug bounty | **None yet**: no disclosure policy and no bounty. |
| Risk posture | This page. Dependencies are listed below. |
| Economic risk | Not applicable: no prices, no lending, no parameters beyond the registry thresholds, which are fixed at deploy. |
| Financial resilience | No capital buffer or insurance. Testnet only. |
| Infrastructure hygiene | **Single admin key, no multisig, no hardware wallet.** Acceptable on testnet only. A production deploy should make the admin a multisig account. No price oracle is used. |
| Emergency pause | **None.** Only the admin can move funds, so a pause would only guard against the admin. A compromised admin key is the main risk and is not mitigated. |
| Governance and upgrades | No upgrade path and no parameter changes after deploy. The allow list is the only mutable policy, and every change emits an `allow` event. No timelock on it. |
| Incident response | Every sweep, refusal and refund emits an event (`swept`, `sweep_refused`, `refunded`), so they can be monitored. No monitoring or on-call process exists yet. |
| User transparency | This page, the README and the contract source. |

## External dependencies

| Dependency | If it is wrong or down |
|---|---|
| Assay safety registry (`get_safety`, testnet `CBK4FBIHMDTXCUPE4E3ZDVSFJSCY5FJETTKNIQPN4LFJIKKIBLKIXQ73`) | Down or broken: non-allow-listed assets are refused. Wrong (a trap attested as clean): the trap could be swept to the treasury. The registry has one attester key. |
| The allow list | An admin mistake here skips the registry for that asset. |
| Stellar Asset Contracts | Balances and transfers are the SAC's. An issuer with clawback can take tokens back from the contract. |
| The watcher (`manivardd`, M3) | Decides which deposit a refund is for, and its `deposit_ref`. The contract cannot check that a refund matches a real deposit. |

## The HTTP API is open except for three operator routes

This is a demo, and its API is not production-ready. The routes in `internal/api/api.go` fall into two groups:

- **Needs `MANIVARD_OPERATOR_TOKEN`** (sent as `Authorization: Bearer <token>`, compared in constant time):
  `POST /v1/deposits/{id}/refund`, `POST /v1/treasury/sweeps` and `POST /v1/intelligence/ask`. With no token set, the
  server accepts them without one, so a deployment must set it. The hosted instance has one set.
- **No authentication at all:** every other `/v1` and `/api` route, including `POST /v1/payment-intents`,
  `POST /v1/webhook-subscriptions`, `POST /v1/webhook-deliveries/{id}/retry`, `POST /v1/reconciliation/run`, and every
  read (deposits, intents, treasury, reconciliation tasks, webhook deliveries, intelligence). Anyone who can reach the
  server can create intents and accounts, register a webhook subscription (the signing secret is returned once to its
  creator) and read every deposit and address.
- **Mitigations that exist:** the token-gated routes only *record* a refund or sweep and check it against the contract's
  own events first; the admin key that signs them never reaches the server; webhook targets that resolve to private or
  loopback addresses are refused unless `MANIVARD_WEBHOOK_ALLOW_PRIVATE=1`; nothing in the API can move funds.
- **What production needs:** per-customer API keys on every `/v1` route, scoped by customer, with rate limits, and the
  console behind a sign-in. None of that is built.

## Known limits

- Refunds trust the admin about amount and recipient. The contract cannot see which deposit came from whom.
- The live Assay attestations are months old, so with a one-day age limit almost every non-allow-listed asset is
  refused. That is the fail-closed default, but it means the allow list does most of the work today.
- `sweep_refused` reports the reason as a number: 1 registry unavailable, 2 not attested, 3 stale, 4 severity too
  high, 5 issuer can freeze or claw back.
