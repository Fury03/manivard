# Prior work

What already exists near Manivard on Stellar, and how Manivard differs. Searched Dec 16 2026.

## Stellar Ecosystem DB

Source: https://github.com/lumenloop/stellar-ecosystem-db at commit `8aecb0f` (export dated Dec 16 2026),
976 project files under `projects/`, 43 under `contracts/`.

Searches run over every `projects/*.yaml` and `contracts/*.yaml` (case-insensitive):

| Pattern | Matches |
|---|---|
| `muxed` | none |
| `CAP-84`, `memo-less`, `without a memo`, `per-user deposit`, `unique deposit address` | none |
| `deposit address`, `virtual account`, `sub-account`, `deposit screening`, `asset safety`, `asset screening` | 6, all fiat bank "virtual accounts": [Blockroll](https://lumenloop.com/projects/blockroll), [Diameter](https://lumenloop.com/projects/diameter), [Onboard](https://lumenloop.com/projects/onboard), [Vesseo](https://lumenloop.com/projects/vesseo), [Yativo](https://lumenloop.com/projects/yativo), [Zynta](https://lumenloop.com/projects/zynta) |
| `token risk`, `token safety`, `scam token`, `malicious asset` | 1: [Scam Flagging System](https://lumenloop.com/projects/scam-flagging-system) |
| `deposit monitoring`, `payment notification`, `webhook` and similar | 6: [SorobanHooks](https://lumenloop.com/projects/sorobanhooks), [QuickNode](https://lumenloop.com/projects/quicknode), [Uniblock](https://lumenloop.com/projects/uniblock), [Paykit](https://lumenloop.com/projects/paykit), [Paywit](https://lumenloop.com/projects/paywit), [Cosmos Pay](https://lumenloop.com/projects/cosmos-pay) |

Reproduce:

```bash
git clone --depth 1 https://github.com/lumenloop/stellar-ecosystem-db
cd stellar-ecosystem-db
grep -l -i -E "muxed|CAP-?84|memo-?less|without (a )?memo" projects/* contracts/*
```

## How Manivard differs

- **Bank virtual accounts** (Blockroll, Diameter, Onboard, Vesseo, Yativo, Zynta) give a user a fiat bank account
  number. Manivard gives a user an on-chain Stellar address, derived from one contract and the user's id, with no
  bank in the path and no per-user account to create or fund.
- **Event and webhook infrastructure** (SorobanHooks, QuickNode, Uniblock) delivers raw chain events. Manivard is a
  layer above: it maps `to_muxed_id` to a user, credits a ledger idempotently and decides per asset whether to
  credit at all.
- **Merchant checkout** (Paykit, Paywit, Cosmos Pay) takes payments to a merchant. Manivard is for an exchange or
  on-ramp crediting many users' deposits into one contract.
- **Scam Flagging System** reports bad assets and domains to explorers. Umbra acts on the verdict at deposit time:
  it holds, quarantines or refunds the deposit, and the contract refuses to sweep a flagged asset.

No listed project uses muxed contract addresses (`W...`, CAP-84) for deposits.

## Name collision

The DB lists a project called **Assay** ([entry](https://lumenloop.com/projects/assay),
`github.com/garkuwa-studio/assay`): a proof-of-reserves registry. It is **not** the Assay that Manivard depends
on (`github.com/use-assay/Assay`, an asset safety scanner by Manivard's author). The two are unrelated.

Assay itself predates the hackathon. Its testnet scanning (`assay serve -network testnet`, tagged `v0.1.0` on Dec 16
2026) was added during the hackathon window, in Assay's own repository, so that Umbra could ask it about testnet
assets. Manivard runs it as a separate server and copies none of its code.

## Not searched yet

- The hackathon's Builds tab on DoraHacks (not reachable from the session that ran this search).
