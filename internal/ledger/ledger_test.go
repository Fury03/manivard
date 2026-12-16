package ledger_test

import (
	"context"
	"fmt"
	"math/big"
	"testing"
	"time"

	. "github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/umbra"
)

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
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			t.Run("credits once per event", func(t *testing.T) { testCreditsOnce(t, open(t)) })
			t.Run("hold does not credit", func(t *testing.T) { testHoldDoesNotCredit(t, open(t)) })
			t.Run("cursor only moves forward", func(t *testing.T) { testCursor(t, open(t)) })
			t.Run("round trip", func(t *testing.T) { testRoundTrip(t, open(t)) })
			t.Run("big amounts", func(t *testing.T) { testBigAmounts(t, open(t)) })
			t.Run("users and balances", func(t *testing.T) { testUsers(t, open(t)) })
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

func testUsers(t *testing.T, s Store) {
	ctx := context.Background()
	a, err := s.NewUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.NewUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a < 10001 || b <= a {
		t.Fatalf("ids %d, %d: want increasing from 10001", a, b)
	}
	if ok, err := s.UserExists(ctx, a); !ok || err != nil {
		t.Fatalf("user %d exists: %v %v", a, ok, err)
	}
	if ok, _ := s.UserExists(ctx, 3001); ok {
		t.Fatal("an id NewUser never made exists")
	}
	for i, d := range []Deposit{
		dep("u1", 0, 100, a, 40, umbra.Credit),
		dep("u2", 0, 101, a, 2, umbra.Credit),
		dep("u3", 0, 102, a, 9, umbra.Quarantine),
		dep("u4", 0, 103, b, 5, umbra.Credit),
	} {
		if i == 1 {
			d.Asset = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
		}
		if _, err := s.Record(ctx, d, cur(d)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Balances(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["native"].Int64() != 40 || got["USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"].Int64() != 2 {
		t.Fatalf("balances of %d: %v", a, got)
	}
	if none, _ := s.Balances(ctx, 999); len(none) != 0 {
		t.Fatalf("balances of an unknown user: %v", none)
	}
}
