package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/intelligence"
	"github.com/Fury03/manivard/internal/intelligence/tools"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/umbra"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"

func seeded(t *testing.T) (*ledger.Memory, lifecycle.Deposit) {
	t.Helper()
	st := ledger.NewMemory()
	ctx := context.Background()
	if _, err := st.NewUser(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := umbra.LoadPolicy("manivard-testnet", 2)
	if err != nil {
		t.Fatal(err)
	}
	m := &lifecycle.Machine{Store: st, Umbra: umbra.New(p, nil, nil), Log: slog.New(slog.DiscardHandler)}
	mux := uint64(10001)
	d := lifecycle.Deposit{TxHash: fmt.Sprintf("%064x", 77), EventID: fmt.Sprintf("%019d-%010d", int64(9900)<<32, 0), Ledger: 9900,
		ClosedAt: time.Now().UTC(), Contract: "CCE6", Asset: usdc, AssetContract: "CSAC", From: "GAS5QWERTYUIOP", Amount: big.NewInt(10_000_000), MuxID: &mux}
	got, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID})
	if err != nil {
		t.Fatal(err)
	}
	return st, got
}

// snapshot is everything a write could change.
func snapshot(t *testing.T, st *ledger.Memory) string {
	t.Helper()
	ctx := context.Background()
	deps, _ := st.Deposits(ctx)
	ents, _ := st.Entries(ctx, 0)
	evs, _ := st.Events(ctx)
	tasks, _ := st.Tasks(ctx)
	bals, _ := st.AccountBalances(ctx)
	b, _ := json.Marshal([]any{deps, ents, evs, tasks, bals})
	return string(b)
}

func TestNoToolWrites(t *testing.T) {
	st, d := seeded(t)
	cat := &tools.Catalogue{R: st}
	before := snapshot(t, st)
	inputs := map[string]string{
		"list_deposits":             `{"limit":5}`,
		"explain_deposit":           fmt.Sprintf(`{"deposit_id":%d}`, d.ID),
		"list_intents":              `{}`,
		"get_intent":                `{"intent_id":"missing"}`,
		"list_deliveries":           `{}`,
		"list_reconciliation_tasks": `{}`,
		"list_anomalies":            `{}`,
		"get_balances":              `{}`,
	}
	for _, tl := range tools.List() {
		in, ok := inputs[tl.Name]
		if !ok {
			t.Fatalf("tool %s has no test input", tl.Name)
		}
		if _, err := cat.Call(context.Background(), tl.Name, json.RawMessage(in)); err != nil {
			t.Errorf("%s: %v", tl.Name, err)
		}
	}
	if after := snapshot(t, st); after != before {
		t.Error("a tool changed the store")
	}
}

// TestReaderHasNoWriter checks the type: every method of intelligence.Reader is a read.
func TestReaderHasNoWriter(t *testing.T) {
	rt := reflect.TypeFor[intelligence.Reader]()
	for i := range rt.NumMethod() {
		name := rt.Method(i).Name
		for _, w := range []string{"Apply", "Observe", "Create", "Record", "Open", "Close", "Retry", "Advance", "Rewind", "Disable", "Expire", "New", "Finish", "Claim", "FanOut"} {
			if strings.HasPrefix(name, w) {
				t.Errorf("Reader has %s, which looks like a write", name)
			}
		}
	}
}

func TestCitesExistAndInputsAreChecked(t *testing.T) {
	st, d := seeded(t)
	cat := &tools.Catalogue{R: st}
	res, err := cat.Call(context.Background(), "explain_deposit", json.RawMessage(fmt.Sprintf(`{"deposit_id":%d}`, d.ID)))
	if err != nil || len(res.Cites) == 0 {
		t.Fatalf("explain: %v, %d cites", err, len(res.Cites))
	}
	res, _ = cat.Call(context.Background(), "list_deposits", nil)
	if len(res.Cites) != 1 || res.Cites[0] != fmt.Sprintf("deposit:%d", d.ID) {
		t.Errorf("list_deposits cites %v", res.Cites)
	}
	for _, bad := range []struct{ name, in string }{
		{"list_deposits", `{"state":"nope","extra":1}`},
		{"explain_deposit", `{"deposit_id":0}`},
		{"get_intent", `{}`},
		{"list_deliveries", `{"status":"sent"}`},
	} {
		if _, err := cat.Call(context.Background(), bad.name, json.RawMessage(bad.in)); !errors.Is(err, tools.ErrInput) {
			t.Errorf("%s %s: %v, want ErrInput", bad.name, bad.in, err)
		}
	}
	if _, err := cat.Call(context.Background(), "run_sql", json.RawMessage(`{"q":"select 1"}`)); !errors.Is(err, tools.ErrUnknown) {
		t.Errorf("an unknown tool: %v, want ErrUnknown", err)
	}
	res, err = cat.Call(context.Background(), "explain_deposit", json.RawMessage(`{"deposit_id":4040}`))
	if err != nil || len(res.Cites) != 0 {
		t.Errorf("a missing deposit should answer with no cites: %v, %v", res, err)
	}
}
