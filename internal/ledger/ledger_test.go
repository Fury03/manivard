package ledger_test

import (
	"context"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	. "github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/umbra"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"

func dep(tx string, index uint32, ledger uint32, mux uint64, amount int64) Deposit {
	id := fmt.Sprintf("%019d-%010d", int64(ledger)<<32, index)
	return Deposit{
		TxHash: tx, EventIndex: index, EventID: id, Ledger: ledger,
		ClosedAt: time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC),
		Contract: "CCE6", Asset: "native", AssetContract: "CDLZ", From: "GAS5",
		MuxID: &mux, Amount: big.NewInt(amount),
	}
}

func cur(d Deposit) Cursor { return Cursor{Ledger: d.Ledger, EventID: d.EventID} }

// machine credits XLM and USDC and holds everything else.
func machine(s Store) *lifecycle.Machine {
	usdcAsset, _ := asset.Parse(usdc)
	return &lifecycle.Machine{Store: s, Umbra: umbra.New(umbra.Policy{ID: "test", Version: 1, Allow: []asset.Asset{asset.Native, usdcAsset}}, nil, nil)}
}

func TestStores(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			t.Run("cursor only moves forward", func(t *testing.T) { testCursor(t, open(t)) })
			t.Run("round trip", func(t *testing.T) { testRoundTrip(t, open(t)) })
			t.Run("big amounts", func(t *testing.T) { testBigAmounts(t, open(t)) })
			t.Run("users and balances", func(t *testing.T) { testUsers(t, open(t)) })
		})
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
	d := dep("cc", 0, 120, 1, 1)
	if _, _, err := machine(s).Observe(ctx, d, cur(d)); err != nil {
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
	id, err := s.NewUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d := dep("dd", 4, 300, id, 9)
	got, inserted, err := machine(s).Observe(ctx, d, cur(d))
	if err != nil || !inserted {
		t.Fatalf("observe: %v %v", inserted, err)
	}
	ds, err := s.Deposits(ctx)
	if err != nil || len(ds) != 1 {
		t.Fatalf("%v %v", ds, err)
	}
	g := ds[0]
	if g.ID != got.ID || g.TxHash != d.TxHash || g.EventIndex != 4 || g.EventID != d.EventID || g.Ledger != 300 ||
		!g.ClosedAt.Equal(d.ClosedAt) || *g.MuxID != id || g.Amount.Int64() != 9 || g.Asset != "native" ||
		g.State != lifecycle.Credited || g.Verdict != umbra.Credit || len(g.Reasons) != 1 || len(g.ReasonCodes) != 1 ||
		g.CustomerID != fmt.Sprint(id) || g.Holding != lifecycle.CustomerAccount(fmt.Sprint(id)) || g.PolicyID != "test" ||
		g.PolicyVersion != 1 || g.DecisionID == 0 || g.DecidedAt.IsZero() || g.Match != "top_up" {
		t.Fatalf("round trip: got %+v", g)
	}
	// The largest mux id fits, and is unattributed.
	big := dep("de", 0, 301, ^uint64(0), 1)
	if got, _, err := machine(s).Observe(ctx, big, cur(big)); err != nil || *got.MuxID != ^uint64(0) || got.State != lifecycle.Unattributed {
		t.Fatalf("max mux id: %+v %v", got, err)
	}
	hist, err := s.Transitions(ctx, g.ID)
	if err != nil || len(hist) != 6 || hist[0].From != lifecycle.New || hist[5].To != lifecycle.Credited {
		t.Fatalf("history %+v %v", hist, err)
	}
}

func testBigAmounts(t *testing.T, s Store) {
	ctx := context.Background()
	id, _ := s.NewUser(ctx)
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 126), big.NewInt(1))
	for i := uint32(0); i < 2; i++ {
		d := dep("ee", i, 400, id, 0)
		d.Amount = max
		if _, _, err := machine(s).Observe(ctx, d, cur(d)); err != nil {
			t.Fatal(err)
		}
	}
	want := new(big.Int).Add(max, max)
	if b, _ := s.Balances(ctx, fmt.Sprint(id)); b["native"].Cmp(want) != 0 {
		t.Fatalf("balance %v, want %v", b["native"], want)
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
	m := machine(s)
	for i, d := range []Deposit{dep("u1", 0, 100, a, 40), dep("u2", 0, 101, a, 2), dep("u3", 0, 102, a, 9), dep("u4", 0, 103, b, 5)} {
		switch i {
		case 1:
			d.Asset = usdc
		case 2:
			d.Asset = "GOLD:GAG5TPMUQZDZBI67LDYKXPAAWRGQNKI5IIRKPYFSJTWC3QCKDZZNLXZP" // held: no Assay
		}
		if _, _, err := m.Observe(ctx, d, cur(d)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Balances(ctx, fmt.Sprint(a))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["native"].Int64() != 40 || got[usdc].Int64() != 2 {
		t.Fatalf("balances of %d: %v", a, got)
	}
	if none, _ := s.Balances(ctx, "999"); len(none) != 0 {
		t.Fatalf("balances of an unknown customer: %v", none)
	}
}
