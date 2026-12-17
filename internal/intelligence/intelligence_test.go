package intelligence_test

import (
	"context"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/intelligence"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/webhook"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
const trap = "TRAP:GA5ZSEJYB37JRC5AVCIA5MOP4RHTM335X2KGX3IHOJAPP5RE34K4KZVN"

var quiet = slog.New(slog.DiscardHandler)

func machine(t *testing.T, st ledger.Store) *lifecycle.Machine {
	t.Helper()
	p, err := umbra.LoadPolicy("manivard-testnet", 2)
	if err != nil {
		t.Fatal(err)
	}
	return &lifecycle.Machine{Store: st, Umbra: umbra.New(p, nil, nil), Log: quiet}
}

func deposit(i int, mux uint64, asset string) lifecycle.Deposit {
	l := uint32(9500 + i)
	return lifecycle.Deposit{TxHash: fmt.Sprintf("%064x", 9600+i), EventID: fmt.Sprintf("%019d-%010d", int64(l)<<32, 0),
		Ledger: l, ClosedAt: time.Now().UTC(), Contract: "CCE6", Asset: asset, AssetContract: "CSAC", From: "GAS5QWERTYUIOP",
		Amount: big.NewInt(25_000_000), MuxID: &mux}
}

// seed credits one USDC deposit and holds one unknown asset, and makes a webhook
// subscription whose endpoint is down so the credit's delivery fails for good.
func seed(t *testing.T, st ledger.Store) (credited, held lifecycle.Deposit, failedDelivery events.Delivery) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.NewUser(ctx); err != nil {
		t.Fatal(err)
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Cleanup(down.Close)
	sub, err := events.NewSubscription(down.URL, []string{lifecycle.EventCredited}, webhook.NewSecret(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	m := machine(t, st)
	a := deposit(1, 10001, usdc)
	if credited, _, err = m.Observe(ctx, a, cursor.Cursor{Ledger: a.Ledger, EventID: a.EventID}); err != nil {
		t.Fatal(err)
	}
	b := deposit(2, 10001, trap)
	if held, _, err = m.Observe(ctx, b, cursor.Cursor{Ledger: b.Ledger, EventID: b.EventID}); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().Add(time.Minute)
	disp := &events.Dispatcher{Store: st, Client: down.Client(), Log: quiet, Now: func() time.Time { return clock }, MaxAttempts: 2,
		Backoff: func(int) time.Duration { return time.Second }}
	for range 20 {
		if _, err := disp.Round(ctx); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(2 * time.Second)
	}
	ds, _ := st.Deliveries(ctx, events.Filter{Status: events.Failed})
	if len(ds) != 1 {
		t.Fatalf("want one failed delivery, got %+v", ds)
	}
	credited, _ = st.Deposit(ctx, credited.ID)
	held, _ = st.Deposit(ctx, held.ID)
	return credited, held, ds[0]
}

// TestWebhookAnomaly is the M8 criterion for demo case 3: a delivery that gave up raises
// the webhook rule with the right count and links to the delivery and its deposit.
func TestWebhookAnomaly(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			credited, _, failed := seed(t, st)
			as, err := intelligence.Detect(context.Background(), st, intelligence.Config{}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			var got *intelligence.Anomaly
			for i := range as {
				if as[i].Rule == intelligence.RuleWebhookFailures {
					got = &as[i]
				}
			}
			if got == nil {
				t.Fatalf("no webhook anomaly in %+v", as)
			}
			if got.Count != 1 || got.Severity != "high" {
				t.Errorf("count %d severity %s, want 1 and high (the only delivery failed)", got.Count, got.Severity)
			}
			want := map[string]bool{fmt.Sprintf("delivery:%d", failed.ID): false, fmt.Sprintf("deposit:%d", credited.ID): false}
			for _, e := range got.Evidence {
				if _, ok := want[e.String()]; ok {
					want[e.String()] = true
				}
			}
			for ref, seen := range want {
				if !seen {
					t.Errorf("evidence is missing %s: %+v", ref, got.Evidence)
				}
			}
			// A quiet system has no anomalies of this rule.
			later, _ := intelligence.Detect(context.Background(), st, intelligence.Config{Window: time.Second}, time.Now().Add(time.Hour))
			for _, a := range later {
				if a.Rule == intelligence.RuleWebhookFailures {
					t.Errorf("the rule fired outside its window: %+v", a)
				}
			}
		})
	}
}

func TestRules(t *testing.T) {
	st := ledger.NewMemory()
	ctx := context.Background()
	if _, err := st.NewUser(ctx); err != nil {
		t.Fatal(err)
	}
	m := machine(t, st)
	for i := 1; i <= 3; i++ { // three unknown-asset deposits are held, not quarantined
		d := deposit(10+i, 10001, trap)
		if _, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID}); err != nil {
			t.Fatal(err)
		}
	}
	// Plant a deposit left between detection and credit.
	d := deposit(20, 10001, usdc)
	d.CustomerID = "10001"
	got, _, err := st.Observe(ctx, d, []lifecycle.Change{{From: lifecycle.New, To: lifecycle.Detected, Actor: lifecycle.Watcher, Reason: "test", Events: []string{lifecycle.EventDetected}}},
		cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID})
	if err != nil {
		t.Fatal(err)
	}
	as, err := intelligence.Detect(ctx, st, intelligence.Config{PendingAfter: time.Minute}, time.Now().Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	var stuck *intelligence.Anomaly
	for i := range as {
		if as[i].Rule == intelligence.RuleVerificationStuck {
			stuck = &as[i]
		}
	}
	if stuck == nil || stuck.Count != 1 || stuck.Evidence[0].String() != fmt.Sprintf("deposit:%d", got.ID) {
		t.Fatalf("stuck rule: %+v", as)
	}
	// Not old enough yet: nothing.
	as, _ = intelligence.Detect(ctx, st, intelligence.Config{PendingAfter: time.Hour}, time.Now())
	for _, a := range as {
		if a.Rule == intelligence.RuleVerificationStuck {
			t.Errorf("fired before PendingAfter: %+v", a)
		}
	}
}

func TestExplainCitesRealRecords(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			credited, _, failed := seed(t, st)
			ctx := context.Background()
			ex, err := intelligence.Explain(ctx, st, credited.ID)
			if err != nil {
				t.Fatal(err)
			}
			text := ex.Text
			for _, must := range []string{"manivard-testnet", "version 2", "CREDIT", "evidence hash", "Journal entry", fmt.Sprintf("Webhook delivery %d", failed.ID), "failed"} {
				if !strings.Contains(text, must) {
					t.Errorf("explanation lacks %q:\n%s", must, text)
				}
			}
			// Every cited id is a record that exists.
			entries, _ := st.Entries(ctx, credited.ID)
			decs, _ := st.Decisions(ctx, credited.ID)
			exists := map[string]bool{fmt.Sprintf("deposit:%d", credited.ID): true, fmt.Sprintf("delivery:%d", failed.ID): true}
			for _, e := range entries {
				exists[fmt.Sprintf("entry:%d", e.ID)] = true
			}
			for _, d := range decs {
				exists[fmt.Sprintf("decision:%d", d.ID)] = true
			}
			for _, c := range append(ex.Cites, intelligence.Citations(text)...) {
				if strings.HasPrefix(c, "intent:") {
					continue
				}
				if !exists[c] {
					t.Errorf("cites %s, which is not one of the deposit's records", c)
				}
			}
			if len(ex.Cites) < 4 {
				t.Errorf("only %d citations: %v", len(ex.Cites), ex.Cites)
			}
			if _, err := intelligence.Explain(ctx, st, 99999); err == nil {
				t.Error("explaining a deposit that does not exist succeeded")
			}
		})
	}
}
