# M1 spike: W- addresses on testnet

Date: Dec 16 2026. Network: Stellar testnet, Protocol 30 (RPC `getVersionInfo` reports stellar-rpc 30.0.1,
stellar-core 30.0.0, protocol 30). Tool: Stellar CLI 30.0.1.

**Result: go.** A SAC `transfer` to a `W...` address lands in the deposit contract, and the event names the plain
contract in its topics and carries the user's id as `to_muxed_id` in its data.

## Evidence

| What | Value |
|---|---|
| Deposit contract (M1 spike: admin and `balance` only) | [`CAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLRFNU`](https://stellar.expert/explorer/testnet/contract/CAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLRFNU) |
| Deploy tx | [`6113a4d2c15f0d7ff5d7b46b082c6860c28505128ed4e1e75510594c31d56b0c`](https://stellar.expert/explorer/testnet/tx/6113a4d2c15f0d7ff5d7b46b082c6860c28505128ed4e1e75510594c31d56b0c) |
| User 1001 address | `WAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLQAAAAAAAAAAD5HXP2` |
| User 1002 address | `WAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLQAAAAAAAAAAD5KG42` |
| 10 XLM to user 1001 | [`7da106f736921e094994f1ca744f9cbd6f967aa784aae43b15305c840335aa20`](https://stellar.expert/explorer/testnet/tx/7da106f736921e094994f1ca744f9cbd6f967aa784aae43b15305c840335aa20), ledger 6276191 |
| 5 USDC to user 1002 | [`164a29fb90c10103fb6df3ce60d8046be5ba54271d3c22a708560fe72a6a5075`](https://stellar.expert/explorer/testnet/tx/164a29fb90c10103fb6df3ce60d8046be5ba54271d3c22a708560fe72a6a5075), ledger 6276198 |

The two `transfer` events as `getEvents` returns them (filter: `topic0 = "transfer"`, `topic2 = ` the contract):

```
XLM SAC  CDLZFC3S...  topics ["transfer", GAS5Z4L5..., CAFZ5R2R..., "native"]
                      data   {amount: 100000000, to_muxed_id: 1001}
USDC SAC CBIELTK6...  topics ["transfer", GAS5Z4L5..., CAFZ5R2R..., "USDC:GBBD47IF..."]
                      data   {amount: 50000000,  to_muxed_id: 1002}
```

After both transfers, `balance` on the contract returns `100000000` for the XLM SAC and `50000000` for the USDC SAC.

## What we learned

- **Event shape.** The SAC `transfer` event has four topics: `"transfer"`, `from`, `to` (the plain `C...` contract,
  never the `W...` form) and the asset name (`"native"` or `"CODE:ISSUER"`). The data is a map
  `{amount: i128, to_muxed_id: u64}`. A transfer to the plain contract address would carry a bare `i128` instead,
  so the watcher must handle both.
- **Address encoding.** CLI 30.0.1 decodes the `W...` strings our Go code makes (`stellar strkey decode`) and
  produces the same zero vector (`stellar strkey zero muxed_contract`). These vectors are now in
  `internal/address/address_test.go`.
- **`queryEvents` is not on the public testnet RPC.** `soroban-testnet.stellar.org` answers
  `{"code":-32601,"message":"method not found","data":"queryEvents"}`. The docs say it runs only on RPC nodes built
  from the `archive-node-beta` tag, and the providers page names none for testnet. The watcher therefore uses
  `getEvents` against the public RPC, keeping `queryEvents` behind the same interface for a node that has it.
- **Testnet USDC.** Circle's testnet issuer is `GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5`
  (home domain `centre.io` on Horizon). Its SAC is `CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA`. The
  issuer has `auth_revocable` set, so Umbra must allow-list it as a regulated issuer rather than treat revocable
  auth as a trap. The sender bought its 5 USDC on the testnet DEX for under 3 XLM.

## Not done yet

- Sending from a wallet through Stellar Wallets Kit: the demo page does not ask the wallet to understand `W...`.
  `manivardd` builds and simulates the SAC `transfer` to the muxed contract address, and the wallet only signs a
  ready-made Soroban transaction. So any wallet the kit supports that signs Soroban transactions should work.
  Tried on Dec 16 with the kit's real wallet list and Hana module, with the extension itself replaced by a
  stand-in that signs with the Stellar CLI (README, "Demo exchange", txs `32cdd0df…` and `c034376e…`). On Dec 31 a
  real Freighter extension paid a payment intent on the hosted demo ([`bce25623…`](https://stellar.expert/explorer/testnet/tx/bce2562326c72395c6087a8e3f821c9137e662791c0158061194bffe62b044b9)). Not yet
  tried: a real Albedo, Rabet or Hana install, and whether a wallet that builds the payment itself can type
  a `W...` destination.
- Sozu faucet USDC issuer: Circle's testnet issuer, confirmed on-chain on Dec 16. One claim with
  `npx @sozu/faucet@0.2.0 claim GAG5TPMUQZDZBI67LDYKXPAAWRGQNKI5IIRKPYFSJTWC3QCKDZZNLXZP` (the demo treasury) sent
  100 USDC in tx
  [`20b109bf…1ddb`](https://stellar.expert/explorer/testnet/tx/20b109bf29ccb5a28fd8ad891c89a094a21812ef13f4c398d79f700b23761ddb)
  (ledger 6277889). Horizon's operation record for that tx shows a `transfer` of `USDC` issued by
  `GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5`, from the faucet account
  `GAXNVUILIPXXAJCCGVI4MRK7DLNYZWULMJOMI5JQA5DKRNS4VHE6ELKX`. That matches the faucet's status API
  (`"asset": "circle_usdc_sac"`) and its CLI (`lib/wallet.js`, line 18). Rule: Umbra allows it, because Umbra keys on
  issuer and code; USDC from any other issuer is quarantined as a look-alike (`internal/umbra`, `TestDecide`).
  Check it with
  `curl -s https://horizon-testnet.stellar.org/transactions/20b109bf29ccb5a28fd8ad891c89a094a21812ef13f4c398d79f700b23761ddb/operations`.

## Reproduce

```bash
stellar network use testnet
stellar keys generate mv-admin --fund
stellar keys generate mv-sender --fund
cd contracts/deposit && stellar contract build
stellar contract deploy --wasm target/wasm32v1-none/release/manivard_deposit.wasm \
  --source mv-admin --alias mv-deposit -- --admin mv-admin
cd ../..
W=$(go run ./cmd/waddr <contract id from deploy> 1001)
stellar contract invoke --id $(stellar contract id asset --asset native) --source mv-sender \
  -- transfer --from mv-sender --to "$W" --amount 100000000
```

The CLI prints the `transfer` event, including `to_muxed_id`, after the transaction succeeds.
