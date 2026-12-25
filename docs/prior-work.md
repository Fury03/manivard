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

## Stellar Raven (SDF's MCP server)

Run by the project owner in their own Claude Code session with the `stellar-raven` MCP server, on Dec 26 2026 (the date
in Raven's own summary). Raven searches public project listings, repositories, hackathon builds, research and Stellar
documentation; it does not cover private or unlisted work. The summary below is Raven's, as reported to us; the exact
queries are listed under it. Links from Raven's answers that this session could not open are marked.

Findings:

- **`W...` (CAP-84) addresses for per-user deposits:** no project found.
- **A separate deposit address per customer without a memo:** no product confirmed. The closest is
  [Stellar Address Kit](https://github.com/Boxkit-Labs/stellar-address-kit), a library that reads a customer id from an
  `M...` address or a memo; its README does not mention `W...` addresses.
- **Screening incoming deposits against asset safety data:** no project found. [Assay](https://github.com/use-assay/Assay)
  supplies safety data (Manivard's own dependency, see below) but Raven found no deposit screening in its listing.
  Scorechain (stellarlight.xyz/project/scorechain, not opened here) and Predicate (stellarlight.xyz/project/predicate,
  not opened here) cover wallet and transaction risk or issuer rules instead.
- Raven also reported that the Stellar Development Foundation promotes CAP-84 for this use
  ([Bell, Protocol 30 announcement](https://stellar.org/blog/developers/introducing-bell-protocol-30-on-stellar)) and that
  exchanges already do something similar with `M...` addresses.

What we claim from this, and what we do not:

- We say: searching Stellar Raven's indexes on Dec 26 2026, we found no other project using CAP-84 addresses for
  per-user deposits or screening deposits against asset safety data.
- We do not say Manivard is the first or the only one: Raven covers public listings and repositories, so a private or
  unlisted project could exist.
- We do not claim the address idea as ours. CAP-84 is the protocol's, and per-customer deposit addresses already exist
  with `M...` addresses. What Manivard adds is the combination: one contract and an id per customer or payment, plus a
  safety verdict (Umbra) before anything is credited.

<details>
<summary>All Raven queries, by tool</summary>

`search` (tool discovery): `directory by keyword`; `search projects, repos and hackathon builds`;
`muxed contract address CAP-84 documentation search`; `research search over history, repos, papers and posts`.

`scout.searchHackathonBuilds`, `scout.searchProjects` and `lumenloop.projects_search`, each of these on all three:
`muxed contract address`; `CAP-84`; `per-user deposit address`; `unique deposit address per customer without memo`;
`muxed account deposits exchange`; `deposit attribution`; `payment gateway unique address per invoice`;
`virtual accounts deposit address`; `screen incoming deposits asset safety`; `asset risk score clawback detection`;
`token safety check scam asset`; `quarantine suspicious deposit`; `deposit compliance screening AML`;
`fake USDC look-alike asset detection`; `asset safety registry on-chain`.

`scout.searchHackathonBuilds` only: keyword mode `muxed`, `deposit address`, `memo-less deposits`,
`asset scanner clawback freeze`, `screen tokens before accepting payment`; default mode `PLUTO Stellar Payment API`,
`Shield Stellar risk assessment`, `ScamGuardAI`.

`scout.searchProjects` only: `muxed`, `deposit address`, `Dfns`, `Predicate`, `Blockaid`.

`scout.searchRepos`: `muxed`, `muxed address`, `CAP-84`, `deposit address`, `deposit watcher`, `payment gateway muxed`,
`asset risk`, `asset safety`, `token screening`, `muxed deposits`, `muxed contract address`, `M-address`,
`virtual account`, `payment intents`, `memoless`, `exchange deposit`, `asset scanner`, `scam asset`,
`clawback detection`, `sanctions screening`, `deposit screening`.

`scout.searchResearch`: `CAP-84 muxed contract address`; `muxed contract address W... per-user deposits`;
`unique deposit address per customer without memo`; `screen incoming deposits asset safety`;
`Nostro Stellar Rails for Diaspora Banking deposit address per customer muxed`;
`Nostro unique deposit address per customer bank West Africa Stellar`;
`CAP-84 motivation muxed contract addresses exchanges custodial deposits`;
`CAP-0084 muxed contract addresses motivation goals use cases`;
`Support muxed contract addresses who needs it deposits`;
`Support muxed contract addresses exchanges custodians wallets deposit`;
`screen incoming deposits token risk clawback before crediting`;
`muxed account per customer deposit address exchange custody`.

`lumenloop.documents_search`: `muxed contract`, `muxed address`, `CAP-84`, `deposit address`, `without memo`,
`asset screening`, `scam token deposit`, `Predicate Asset Compliance`.

`lumenloop.funding_search`: `muxed` (twice), `deposit address`, `deposit screening`, `asset risk`.

`stellarDocs.search_docs`: `muxed contract address deposit`, `exchange deposits muxed accounts`.
`stellarDocs.search_meeting_notes`: `CAP-84 muxed contract addresses`.

`lumenloop.projects_get` (lookups by slug): `dfns`, `cobo`, `cryptomate`, `tender`, `whalestack`, `blockaid`, `webacy`,
`scorechain`, `merkle-science`, `assay`, `scam-flagging-system`, `web3-antivirus`.

`scout.explainRepo`, one question each:
- `Boxkit-Labs/stellar-address-kit`: does it support muxed contract addresses (`W...`, CAP-84) or only `M...`, and how
  does it route deposits to users?
- `CosmosPay/CosmosPay-Community-Server`: how is a payment attributed to a payment intent (memo, muxed address or a
  unique address), and does it screen the asset?
- `emdevelopa/Stellar_Payment_API`: how is an incoming payment matched to a payment?
- `stellar-compliance-kit/compliance-adapters`: does it screen incoming deposits, and against what data?
- `use-assay/Assay`: does Assay screen deposits or only classify assets, and what does `get_safety` return?
- `mariaelisaaraya/shield-stellar`: does it screen assets, addresses or agents, and are incoming deposits screened?

</details>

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

- The hackathon's Builds tab on DoraHacks itself (not reachable from the session that ran the Ecosystem DB search). Raven's
  `scout.searchHackathonBuilds` index was searched above; it is not the DoraHacks page.
