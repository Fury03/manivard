package ledger

import (
	"context"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Fury03/manivard/internal/umbra"
)

// stores returns the stores to test: Memory always, and Postgres when
// MANIVARD_TEST_DATABASE_URL is set (each test gets its own schema).
func stores(t *testing.T) map[string]func(t *testing.T) Store {
	out := map[string]func(t *testing.T) Store{
		"memory": func(*testing.T) Store { return NewMemory() },
	}
	if dsn := os.Getenv("MANIVARD_TEST_DATABASE_URL"); dsn != "" {
		out["postgres"] = func(t *testing.T) Store { return NewTestPostgres(t, dsn) }
	} else {
		t.Log("MANIVARD_TEST_DATABASE_URL not set: Postgres store not tested")
	}
	return out
}

var schemaSeq atomic.Int64

// NewTestPostgres opens a Postgres store in a fresh schema that is dropped after t.
func NewTestPostgres(t testing.TB, dsn string) *Postgres {
	t.Helper()
	ctx := context.Background()
	schemaName := fmt.Sprintf("t_%d_%d", time.Now().UnixNano(), schemaSeq.Add(1))
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	p, err := OpenPostgres(ctx, u.String(), "CTEST")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		p.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schemaName+" CASCADE")
		_ = admin.Close(ctx)
	})
	return p
}

func dep(tx string, index uint32, ledger uint32, user uint64, amount int64, v umbra.Kind) Deposit {
	id := fmt.Sprintf("%019d-%010d", int64(ledger)<<32, index)
	return Deposit{
		TxHash: tx, EventIndex: index, EventID: id, Ledger: ledger,
		ClosedAt: time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC),
		Contract: "CCE6", Asset: "native", AssetContract: "CDLZ", From: "GAS5",
		UserID: &user, Amount: big.NewInt(amount), Verdict: v, Reasons: []string{"test"},
	}
}

func cur(d Deposit) Cursor { return Cursor{Ledger: d.Ledger, EventID: d.EventID} }

func TestStores(t *testing.T) {
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			t.Run("credits once per event", func(t *testing.T) { testCreditsOnce(t, open(t)) })
			t.Run("hold does not credit", func(t *testing.T) { testHoldDoesNotCredit(t, open(t)) })
			t.Run("cursor only moves forward", func(t *testing.T) { testCursor(t, open(t)) })
			t.Run("round trip", func(t *testing.T) { testRoundTrip(t, open(t)) })
			t.Run("big amounts", func(t *testing.T) { testBigAmounts(t, open(t)) })
		})
	}
}

func testCreditsOnce(t *testing.T, s Store) {
	ctx := context.Background()
	d := dep("aa", 0, 100, 7, 50, umbra.Credit)
	for i, want := range []bool{true, false, false} {
		got, err := s.Record(ctx, d, cur(d))
		if err != nil || got != want {
			t.Fatalf("record #%d: inserted %v, err %v; want %v", i, got, err, want)
		}
	}
	// Same tx, another event: a different deposit.
	d2 := dep("aa", 1, 100, 7, 25, umbra.Credit)
	if ok, err := s.Record(ctx, d2, cur(d2)); !ok || err != nil {
		t.Fatalf("second event: %v %v", ok, err)
	}
	if b, _ := s.Balance(ctx, 7, "native"); b.Int64() != 75 {
		t.Fatalf("balance %v, want 75", b)
	}
	if ds, _ := s.Deposits(ctx); len(ds) != 2 {
		t.Fatalf("%d deposits, want 2", len(ds))
	}
}

func testHoldDoesNotCredit(t *testing.T, s Store) {
	ctx := context.Background()
	d := dep("bb", 0, 100, 8, 50, umbra.Hold)
	if _, err := s.Record(ctx, d, cur(d)); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Balance(ctx, 8, "native"); b.Sign() != 0 {
		t.Fatalf("held deposit credited: %v", b)
	}
	noUser := dep("bc", 0, 100, 0, 50, umbra.Credit)
	noUser.UserID = nil
	if _, err := s.Record(ctx, noUser, cur(noUser)); err != nil {
		t.Fatal(err)
	}
	ds, _ := s.Deposits(ctx)
	if len(ds) != 2 || ds[1].UserID != nil {
		t.Fatalf("deposits %+v", ds)
	}
}

func testCursor(t *testing.T, s Store) {
	ctx := context.Background()
	if _, ok, err := s.Cursor(ctx); ok || err != nil {
		t.Fatalf("fresh store has a cursor: %v %v", ok, err)
	}
	late := Cursor{Ledger: 200, EventID: fmt.Sprintf("%019d-%010d", int64(200)<<32, 3)}
	early := Cursor{Ledger: 150}
	if err := s.Advance(ctx, late); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance(ctx, early); err != nil {
		t.Fatal(err)
	}
	d := dep("cc", 0, 120, 1, 1, umbra.Credit)
	if _, err := s.Record(ctx, d, cur(d)); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := s.Cursor(ctx); c != late {
		t.Fatalf("cursor moved back to %+v", c)
	}
	if err := s.Rewind(ctx, early); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := s.Cursor(ctx); c != early {
		t.Fatalf("rewind gave %+v", c)
	}
	// Same ledger: an event id sorts after the bare ledger start.
	sameLedger := Cursor{Ledger: 150, EventID: fmt.Sprintf("%019d-%010d", int64(150)<<32, 0)}
	if err := s.Advance(ctx, sameLedger); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := s.Cursor(ctx); c != sameLedger {
		t.Fatalf("cursor %+v, want %+v", c, sameLedger)
	}
}

func testRoundTrip(t *testing.T, s Store) {
	ctx := context.Background()
	d := dep("dd", 4, 300, ^uint64(0), 9, umbra.Credit)
	d.Reasons = []string{"one", "two"}
	if _, err := s.Record(ctx, d, cur(d)); err != nil {
		t.Fatal(err)
	}
	ds, err := s.Deposits(ctx)
	if err != nil || len(ds) != 1 {
		t.Fatalf("%v %v", ds, err)
	}
	g := ds[0]
	if g.TxHash != d.TxHash || g.EventIndex != 4 || g.EventID != d.EventID || g.Ledger != 300 ||
		!g.ClosedAt.Equal(d.ClosedAt) || *g.UserID != ^uint64(0) || g.Amount.Int64() != 9 ||
		g.Verdict != umbra.Credit || len(g.Reasons) != 2 || g.Asset != "native" {
		t.Fatalf("round trip: got %+v, want %+v", g, d)
	}
	if b, _ := s.Balance(ctx, ^uint64(0), "native"); b.Int64() != 9 {
		t.Fatalf("max user id balance %v", b)
	}
}

func testBigAmounts(t *testing.T, s Store) {
	ctx := context.Background()
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 126), big.NewInt(1))
	d := dep("ee", 0, 400, 3, 0, umbra.Credit)
	d.Amount = max
	d2 := dep("ee", 1, 400, 3, 0, umbra.Credit)
	d2.Amount = max
	for _, x := range []Deposit{d, d2} {
		if _, err := s.Record(ctx, x, cur(x)); err != nil {
			t.Fatal(err)
		}
	}
	want := new(big.Int).Add(max, max)
	if b, _ := s.Balance(ctx, 3, "native"); b.Cmp(want) != 0 {
		t.Fatalf("balance %v, want %v", b, want)
	}
}

func TestParseEventID(t *testing.T) {
	l, i, err := ParseEventID("0026957723010658304-0000000000")
	if err != nil || l != 6276584 || i != 0 { // ledger of tx 2fdc08d6, per getTransaction
		t.Fatalf("got ledger %d index %d err %v", l, i, err)
	}
	for _, bad := range []string{"", "1-2", "0026957723010658304", "002695772301065830x-0000000000"} {
		if _, _, err := ParseEventID(bad); err == nil {
			t.Errorf("ParseEventID(%q) accepted", bad)
		}
	}
}
