# AGENTS.md

Notes for a coding agent working in this repository. `CLAUDE.md` holds the full project rules; this file is the short
version of how to build, test and run it.

## Commands

```bash
go build ./... && go vet ./... && go test ./...          # Go; add MANIVARD_TEST_DATABASE_URL=postgres://... to run the Postgres tests
cd contracts/deposit && cargo test && cargo clippy --all-targets -- -D warnings
docker compose up --build                                # Manivard :8080, shop :8081, Assay :8090, Postgres
scripts/seed-demo.sh                                     # waits for the stack and prints a W... deposit address
```

## Rules that are easy to break

- A deposit changes state only through `internal/deposits/lifecycle`. The watcher never credits.
- The journal is append-only and balanced; fix mistakes with compensating entries.
- Umbra fails closed: an error, a timeout or an unknown asset is `hold`, never `credit`.
- Crediting is unique on `(tx_hash, event_index)`; keep the duplicate, restart and replay tests green.
- Never commit secrets, including testnet keys. Keys live in `.env` or the `stellar keys` store.
- The shop under `examples/marketplace` may import only `sdk/go` from Manivard (`TestOnlyTheSDKIsImported`).
- Commit messages carry no attribution lines.
