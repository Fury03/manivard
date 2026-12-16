package ledger

import (
	"context"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
)

var schemaSeq atomic.Int64

// testSchema opens a store on a fresh schema, migrated up to upTo, and a plain
// connection to the same schema for raw SQL. Skipped without a test database.
func testSchema(t *testing.T, upTo int) (*Postgres, *pgx.Conn) {
	t.Helper()
	dsn := os.Getenv("MANIVARD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("MANIVARD_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("p_%d_%d", time.Now().UnixNano(), schemaSeq.Add(1))
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	p, err := openPostgres(ctx, u.String(), "CTEST", upTo)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Close()
		_ = conn.Close(ctx)
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	return p, conn
}

// The allowed_transitions table in Postgres is the Go transition table.
func TestTransitionTableMatchesPostgres(t *testing.T) {
	_, conn := testSchema(t, len(migrations))
	rows, err := conn.Query(context.Background(), `SELECT from_state, to_state, actor FROM allowed_transitions`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var f, to, a string
		if err := rows.Scan(&f, &to, &a); err != nil {
			t.Fatal(err)
		}
		got = append(got, f+">"+to+">"+a)
	}
	var want []string
	for _, tr := range lifecycle.Transitions() {
		want = append(want, string(tr.From)+">"+string(tr.To)+">"+string(tr.Actor))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("Postgres allows\n %v\nGo allows\n %v", got, want)
	}
}

// seed stores one credited deposit through the store and returns its id.
func seed(t *testing.T, p *Postgres) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := p.NewUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mux := id
	d := Deposit{TxHash: strings.Repeat("a", 64), EventID: fmt.Sprintf("%019d-%010d", int64(100)<<32, 0), Ledger: 100,
		ClosedAt: time.Now().UTC(), Contract: "C", Asset: "native", AssetContract: "C", From: "G", MuxID: &mux,
		Amount: big.NewInt(5), CustomerID: fmt.Sprint(id)}
	e := lifecycle.Entry{Kind: lifecycle.KindCredit, Asset: "native", TxHash: d.TxHash, Lines: []lifecycle.Line{
		{Account: lifecycle.AccountCustody, Side: lifecycle.Debit, Amount: big.NewInt(5)},
		{Account: lifecycle.CustomerAccount(d.CustomerID), Side: lifecycle.Credit, Amount: big.NewInt(5)}}}
	got, _, err := p.Observe(ctx, d, []lifecycle.Change{
		{From: lifecycle.New, To: lifecycle.Detected, Actor: lifecycle.Watcher, Reason: "test"},
		{From: lifecycle.Detected, To: lifecycle.Attributed, Actor: lifecycle.Watcher, Reason: "test"},
	}, Cursor{Ledger: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []lifecycle.Change{
		{From: lifecycle.Attributed, To: lifecycle.VerificationPending, Actor: lifecycle.Umbra},
		{From: lifecycle.VerificationPending, To: lifecycle.Verified, Actor: lifecycle.Umbra},
		{From: lifecycle.Verified, To: lifecycle.CreditPending, Actor: lifecycle.Ledger},
		{From: lifecycle.CreditPending, To: lifecycle.Credited, Actor: lifecycle.Ledger, Entry: &e},
	} {
		c.DepositID, c.Reason = got.ID, "test"
		if _, err := p.Apply(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	return got.ID
}

// Even SQL that bypasses the Go code cannot record an illegal transition, rewrite
// history, or post an unbalanced entry.
func TestPostgresEnforcesTheRules(t *testing.T) {
	p, conn := testSchema(t, len(migrations))
	ctx := context.Background()
	sub, err := events.NewSubscription("https://shop.example/hooks", nil, "whsec_x", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	id := seed(t, p)
	if _, err := conn.Exec(ctx, `INSERT INTO outbox_events (id, type, deposit_id, data, created_at) VALUES ('evt_rules', 'deposit.credited', $1, '{}', now())`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.FanOut(ctx, time.Now(), 100); err != nil {
		t.Fatal(err)
	}
	jobs, err := p.Claim(ctx, time.Now(), time.Minute, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v %v", jobs, err)
	}
	if err := p.Finish(ctx, events.Attempt{DeliveryID: jobs[0].Delivery.ID, N: 1, At: time.Now(), StatusCode: 200}, events.Outcome{Delivered: true}); err != nil {
		t.Fatal(err)
	}
	refused := func(what, sql string, args ...any) {
		t.Helper()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql, args...)
		if err == nil {
			err = tx.Commit(ctx)
		} else {
			_ = tx.Rollback(ctx)
		}
		if err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	refused("illegal transition", `INSERT INTO deposit_transitions (deposit_id, from_state, to_state, actor, reason) VALUES ($1, 'unattributed', 'credited', 'ledger', 'x')`, id)
	refused("watcher crediting", `INSERT INTO deposit_transitions (deposit_id, from_state, to_state, actor, reason) VALUES ($1, 'credit_pending', 'credited', 'watcher', 'x')`, id)
	for _, table := range []string{"journal_entries", "journal_lines", "deposit_transitions", "outbox_events", "outbox_fanned_out", "webhook_attempts"} {
		refused("update "+table, `UPDATE `+table+` SET id = id`)
		refused("delete "+table, `DELETE FROM `+table)
		refused("truncate "+table, `TRUNCATE `+table+` CASCADE`)
	}
	refused("one-sided entry", `
		WITH e AS (INSERT INTO journal_entries (deposit_id, kind, asset, memo, tx_hash) VALUES ($1, 'refund', 'native', 'x', 'x') RETURNING id)
		INSERT INTO journal_lines (entry_id, account, side, amount) SELECT id, 'custody', 'debit', 5 FROM e`, id)
	refused("unbalanced entry", `
		WITH e AS (INSERT INTO journal_entries (deposit_id, kind, asset, memo, tx_hash) VALUES ($1, 'refund', 'native', 'x', 'x') RETURNING id)
		INSERT INTO journal_lines (entry_id, account, side, amount)
		SELECT id, 'custody', 'debit', 5 FROM e UNION ALL SELECT id, 'quarantine', 'credit', 4 FROM e`, id)
	refused("line added to a posted entry", `INSERT INTO journal_lines (entry_id, account, side, amount) SELECT min(id), 'custody', 'debit', 1 FROM journal_entries`)
	refused("second credit entry", `
		WITH e AS (INSERT INTO journal_entries (deposit_id, kind, asset, memo, tx_hash) VALUES ($1, 'credit', 'native', 'x', 'x') RETURNING id)
		INSERT INTO journal_lines (entry_id, account, side, amount)
		SELECT id, 'custody', 'debit', 5 FROM e UNION ALL SELECT id, 'customer:x', 'credit', 5 FROM e`, id)

	entries, err := p.Entries(ctx, 0)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries after the refused writes: %d %v", len(entries), err)
	}
	bal, _ := p.AccountBalances(ctx)
	if want := Project(entries); fmt.Sprint(bal) != fmt.Sprint(want) {
		t.Fatalf("projection %v, journal %v", bal, want)
	}
}

// Migration 003 brings deposits recorded before the lifecycle in with opening entries
// that reproduce the old balances exactly, and refuses to run if they would not.
func TestMigrationOpeningEntries(t *testing.T) {
	ctx := context.Background()
	legacy := func(t *testing.T, conn *pgx.Conn, balances string) {
		t.Helper()
		_, err := conn.Exec(ctx, `
			INSERT INTO deposits (tx_hash, event_index, event_id, ledger, closed_at, contract, asset, asset_contract,
			                      from_address, user_id, amount, verdict, reasons) VALUES
			('t1', 0, 'e1', 1, now(), 'C', 'native', 'C', 'G', 3002, 100, 'credit', '["allow list"]'),
			('t2', 0, 'e2', 2, now(), 'C', 'USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5', 'C', 'G', 3002, 250, 'credit', '["allow list"]'),
			('t3', 0, 'e3', 3, now(), 'C', 'TRAP:G', 'C', 'G', 3002, 5, 'quarantine', '["clawback"]'),
			('t4', 0, 'e4', 4, now(), 'C', 'GOLD:G', 'C', 'G', 3003, 7, 'hold', '["no assay"]'),
			('t5', 0, 'e5', 5, now(), 'C', 'native', 'C', 'G', NULL, 9, 'hold', '["no user id"]'),
			('t6', 1, 'e6', 6, now(), 'C', 'native', 'C', 'G', 3003, 40, 'credit', '["allow list"]'),
			('t7', 0, 'e7', 7, now(), 'C', 'native', 'C', 'G', 3003, 0, 'hold', '["amount 0"]')`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO balances (user_id, asset, amount) VALUES `+balances); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("matching balances", func(t *testing.T) {
		p, conn := testSchema(t, 2)
		legacy(t, conn, `(3002, 'native', 100), (3002, 'USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5', 250), (3003, 'native', 40)`)
		if err := migrate(ctx, p.pool, 3); err != nil {
			t.Fatal(err)
		}
		ds, err := p.Deposits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := []lifecycle.State{lifecycle.Credited, lifecycle.Credited, lifecycle.Quarantined, lifecycle.Held,
			lifecycle.Unattributed, lifecycle.Credited, lifecycle.Held}
		for i, d := range ds {
			if d.State != want[i] {
				t.Errorf("deposit %s: %s, want %s", d.TxHash, d.State, want[i])
			}
			hist, _ := p.Transitions(ctx, d.ID)
			if len(hist) != 1 || hist[0].Actor != lifecycle.Migration {
				t.Errorf("deposit %s history %+v", d.TxHash, hist)
			}
		}
		entries, _ := p.Entries(ctx, 0)
		if len(entries) != 6 { // the zero-amount deposit moves nothing
			t.Fatalf("%d opening entries, want 6", len(entries))
		}
		for _, e := range entries {
			if err := e.Balanced(); err != nil || e.Memo != "opening entry (migration 003)" {
				t.Errorf("entry %+v: %v", e, err)
			}
		}
		b, _ := p.Balances(ctx, "3002")
		if b["native"].Int64() != 100 || b["USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"].Int64() != 250 || b["TRAP:G"] != nil {
			t.Errorf("3002 balances %v", b)
		}
		var exists bool
		_ = conn.QueryRow(ctx, `SELECT to_regclass('balances') IS NOT NULL`).Scan(&exists)
		if exists {
			t.Error("the old balances table is still there")
		}
		// Running the migrations again changes nothing.
		if err := migrate(ctx, p.pool, 3); err != nil {
			t.Fatal(err)
		}
		if again, _ := p.Entries(ctx, 0); len(again) != 6 {
			t.Errorf("%d entries after a second run", len(again))
		}
	})

	t.Run("mismatched balances abort", func(t *testing.T) {
		p, conn := testSchema(t, 2)
		legacy(t, conn, `(3002, 'native', 101), (3002, 'USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5', 250), (3003, 'native', 40)`)
		err := migrate(ctx, p.pool, 3)
		if err == nil || !strings.Contains(err.Error(), "do not match the old balances") || !strings.Contains(err.Error(), "3002 native") {
			t.Fatalf("migration with a mismatch: %v", err)
		}
		var version int
		_ = conn.QueryRow(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&version)
		if version != 2 {
			t.Fatalf("schema at version %d after a failed migration, want 2", version)
		}
	})
}
