# AGENTS.md

Notes for a coding agent working in this repository. `CLAUDE.md` holds the full project rules; this file is the short
version of how to build, test and run it.

## Commands

```bash
go build ./... && go vet ./... && go test ./...          # Go; add MANIVARD_TEST_DATABASE_URL=postgres://... to run the Postgres tests
cd contracts/deposit && cargo test && cargo clippy --all-targets -- -D warnings
scripts/seed-demo.sh                                     # deploys a contract, writes .env, runs docker compose, prints a W... address
```

## Rules that are easy to break

- A deposit changes state only through `internal/deposits/lifecycle`. The watcher never credits.
- The journal is append-only and balanced; fix mistakes with compensating entries.
- Umbra fails closed: an error, a timeout or an unknown asset is `hold`, never `credit`.
- Crediting is unique on `(tx_hash, event_index)`; keep the duplicate, restart and replay tests green.
- Never commit secrets, including testnet keys. Keys live in `.env` or the `stellar keys` store.
- The shop under `examples/marketplace` may import only `sdk/go` from Manivard (`TestOnlyTheSDKIsImported`).
- Commit messages carry no attribution lines.

## How to run (start to finish)

Live, nothing to install: https://manivard.fly.dev (console) and https://kettle-and-kiln.fly.dev (demo shop; sign in with
`buyer@kettle-and-kiln.example` / `kettle-demo`). Both run on Stellar testnet.

To run it yourself you need Docker (running), Rust with `rustup target add wasm32v1-none`, Stellar CLI 30.0.1, `curl`
and `jq`, internet access, and free ports 8080, 8081 and 8090. Then:

```bash
git clone https://github.com/Fury03/manivard.git && cd manivard
scripts/doctor.sh          # checks the machine and says how to fix anything; ends with "Ready."
scripts/seed-demo.sh       # deploys your own testnet contract, writes MANIVARD_CONTRACT to .env, runs docker compose, prints a W... address
scripts/demo-all.sh        # creates its own funded test keys and runs the three demo cases; ends with "All three cases passed."
docker compose down -v     # stop and delete local data
```

Console http://localhost:8080, shop http://localhost:8081, Assay http://localhost:8090. The full explanation, the
environment variable table, troubleshooting and what has and has not been run are in README.md, "How to run".
