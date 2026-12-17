package reconciliation_test

import (
	"context"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/reconciliation"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/webhook"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"

var quiet = slog.New(slog.DiscardHandler)

func machine(t *testing.T, st ledger.Store) *lifecycle.Machine {
	t.Helper()
	p, err := umbra.LoadPolicy("manivard-testnet", 1)
	if err != nil {
		t.Fatal(err)
	}
	return &lifecycle.Machine{Store: st, Umbra: umbra.New(p, nil, nil), Log: quiet}
}

func deposit(i int, mux uint64) lifecycle.Deposit {
	l := uint32(9000 + i)
	return lifecycle.Deposit{TxHash: fmt.Sprintf("%064x", 9100+i), EventID: fmt.Sprintf("%019d-%010d", int64(l)<<32, 0),
		Ledger: l, ClosedAt: time.Now().UTC(), Contract: "CCE6", Asset: usdc, AssetContract: "CSAC", From: "GAS5",
		Amount: big.NewInt(10_000_000), MuxID: &mux}
}

func tasksOf(t *testing.T, st ledger.Store, typ string) []lifecycle.Task {
	t.Helper()
	all, err := st.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []lifecycle.Task
	for _, x := range all {
		if x.Type == typ {
			out = append(out, x)
		}
	}
	return out
}

// TestVerifiedNotCredited plants a deposit that Umbra cleared but nothing credited, and
// checks that a pass finds it, credits it through the lifecycle exactly once, and closes
// the task; a second pass changes nothing.
func TestVerifiedNotCredited(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			if _, err := st.NewUser(ctx); err != nil {
				t.Fatal(err)
			}
			m := machine(t, st)
			// Observe, then clear the deposit by hand and stop before the credit.
			d := deposit(1, 10001)
			d.State, d.CustomerID = lifecycle.New, "10001"
			first := []lifecycle.Change{
				{From: lifecycle.New, To: lifecycle.Detected, Actor: lifecycle.Watcher, Reason: "test", Events: []string{lifecycle.EventDetected}},
				{From: lifecycle.Detected, To: lifecycle.Attributed, Actor: lifecycle.Watcher, Reason: "test", Events: []string{lifecycle.EventAttributed}},
			}
			got, _, err := st.Observe(ctx, d, first, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID})
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []lifecycle.Change{
				{From: lifecycle.Attributed, To: lifecycle.VerificationPending, Actor: lifecycle.Umbra, Reason: "test"},
				{From: lifecycle.VerificationPending, To: lifecycle.Verified, Actor: lifecycle.Umbra, Reason: "test"},
			} {
				c.DepositID = got.ID
				if _, err := st.Apply(ctx, c); err != nil {
					t.Fatalf("plant %s -> %s: %v", c.From, c.To, err)
				}
			}
			now := time.Now().Add(10 * time.Minute)
			r := &reconciliation.Reconciler{Store: st, Machine: m, Log: quiet, Now: func() time.Time { return now }}

			// Too young to count: nothing happens.
			young := &reconciliation.Reconciler{Store: st, Machine: m, Log: quiet, StuckAfter: time.Hour}
			if rep, err := young.Pass(ctx); err != nil || rep.Opened != 0 || rep.Redriven != 0 {
				t.Fatalf("young deposit: %+v, %v", rep, err)
			}

			rep, err := r.Pass(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if rep.Redriven != 1 || rep.Opened != 1 || rep.Closed != 1 || rep.Open != 0 {
				t.Errorf("report %+v, want 1 redriven, opened and closed, 0 open", rep)
			}
			after, _ := st.Deposit(ctx, got.ID)
			if after.State != lifecycle.Credited {
				t.Fatalf("deposit is %s, want credited", after.State)
			}
			ts := tasksOf(t, st, lifecycle.TaskVerifiedNotCredited)
			if len(ts) != 1 || ts[0].Status != lifecycle.TaskClosed || ts[0].Resolution == "" {
				t.Errorf("tasks %+v, want one closed with a resolution", ts)
			}
			b, _ := st.Balances(ctx, "10001")
			if b[usdc] == nil || b[usdc].Int64() != 10_000_000 {
				t.Errorf("balance %v, want 1 USDC credited once", b)
			}
			// Idempotent: another pass does nothing and the balance stays.
			rep, err = r.Pass(ctx)
			if err != nil || rep.Opened != 0 || rep.Redriven != 0 || rep.Closed != 0 {
				t.Errorf("second pass %+v, %v, want nothing", rep, err)
			}
			if b, _ := st.Balances(ctx, "10001"); b[usdc].Int64() != 10_000_000 {
				t.Errorf("balance %v after a second pass", b)
			}
		})
	}
}

// TestCreditedNotDelivered plants a credit whose webhook never got through, and checks
// that a pass opens a task and re-drives the delivery, that the credit and the balance
// stand throughout, and that the task closes once the endpoint has it.
func TestCreditedNotDelivered(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			if _, err := st.NewUser(ctx); err != nil {
				t.Fatal(err)
			}
			var up atomic.Bool
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if !up.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()
			sub, err := events.NewSubscription(srv.URL, []string{lifecycle.EventCredited}, webhook.NewSecret(), time.Now().Add(-time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if sub, err = st.CreateSubscription(ctx, sub); err != nil {
				t.Fatal(err)
			}
			m := machine(t, st)
			d := deposit(2, 10001)
			got, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID})
			if err != nil {
				t.Fatal(err)
			}
			if got, _ = st.Deposit(ctx, got.ID); got.State != lifecycle.Credited {
				t.Fatalf("deposit is %s, want credited", got.State)
			}

			clock := time.Now().Add(time.Minute)
			now := func() time.Time { return clock }
			disp := &events.Dispatcher{Store: st, Client: srv.Client(), Log: quiet, Now: now, MaxAttempts: 2,
				Backoff: func(int) time.Duration { return time.Second }}
			round := func() {
				for range 20 {
					if _, err := disp.Round(ctx); err != nil {
						t.Fatal(err)
					}
					clock = clock.Add(2 * time.Second)
				}
			}
			round() // endpoint down: the delivery fails for good
			dels, _ := st.Deliveries(ctx, events.Filter{SubscriptionID: sub.ID})
			if len(dels) != 1 || dels[0].Status != events.Failed {
				t.Fatalf("deliveries %+v, want one failed", dels)
			}

			r := &reconciliation.Reconciler{Store: st, Machine: m, Log: quiet, Now: now, RedriveAfter: time.Minute}
			rep, err := r.Pass(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if rep.Opened != 1 || rep.Redriven != 1 || rep.Open != 1 {
				t.Errorf("report %+v, want 1 opened, 1 redriven, 1 open", rep)
			}
			ts := tasksOf(t, st, lifecycle.TaskCreditedNotDelivered)
			if len(ts) != 1 || ts[0].Status != lifecycle.TaskOpen || ts[0].DepositID != got.ID {
				t.Fatalf("tasks %+v, want one open for deposit %d", ts, got.ID)
			}

			// Queued again but still undelivered: the task stays open, and a pass right
			// after re-drives nothing more.
			rep, err = r.Pass(ctx)
			if err != nil || rep.Opened != 0 || rep.Redriven != 0 || rep.Closed != 0 || rep.Open != 1 {
				t.Errorf("pass while queued: %+v, %v, want task still open and nothing redriven", rep, err)
			}

			up.Store(true)
			round() // the retry now succeeds
			clock = clock.Add(time.Minute)
			rep, err = r.Pass(ctx)
			if err != nil || rep.Closed != 2 || rep.Open != 0 { // the undelivered task and the failed-delivery task
				t.Errorf("pass after recovery: %+v, %v, want the task closed", rep, err)
			}
			ts = tasksOf(t, st, lifecycle.TaskCreditedNotDelivered)
			if len(ts) != 1 || ts[0].Status != lifecycle.TaskClosed {
				t.Errorf("tasks %+v, want one closed", ts)
			}
			for _, ft := range tasksOf(t, st, events.TaskDeliveryFailed) {
				if ft.Status != lifecycle.TaskClosed {
					t.Errorf("the failed-delivery task %d is %s after the delivery succeeded, want closed", ft.ID, ft.Status)
				}
			}
			if after, _ := st.Deposit(ctx, got.ID); after.State != lifecycle.Credited {
				t.Errorf("deposit is %s, want credited throughout", after.State)
			}
			if b, _ := st.Balances(ctx, "10001"); b[usdc] == nil || b[usdc].Int64() != 10_000_000 {
				t.Errorf("balance %v, want 1 USDC", b)
			}
		})
	}
}

type fakeChain struct{ held *big.Int }

func (f *fakeChain) Balance(context.Context, string, string) (*big.Int, error) { return f.held, nil }

// TestChainBalanceMismatch checks that a contract balance that differs from the journal is
// flagged only when the same difference is seen again after StuckAfter, that matching
// balances raise nothing, and that the task closes when the balances agree again.
func TestChainBalanceMismatch(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			if _, err := st.NewUser(ctx); err != nil {
				t.Fatal(err)
			}
			clock := time.Now().UTC()
			chain := &fakeChain{held: big.NewInt(10_000_000)}
			r := &reconciliation.Reconciler{Store: st, Machine: machine(t, st), Log: quiet, Chain: chain,
				StuckAfter: 2 * time.Minute, Now: func() time.Time { return clock }}
			d := deposit(1, 10001)
			if got, _, err := machine(t, st).Observe(ctx, d, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID}); err != nil || got.State != lifecycle.Credited {
				t.Fatalf("credit: %v %v", got.State, err)
			}
			pass := func() reconciliation.Report {
				t.Helper()
				clock = clock.Add(3 * time.Minute)
				rep, err := r.Pass(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return rep
			}
			if rep := pass(); rep.Opened != 0 || len(tasksOf(t, st, lifecycle.TaskChainBalanceMismatch)) != 0 {
				t.Fatalf("matching balances raised %+v", rep)
			}
			chain.held = big.NewInt(4_000_000) // funds left the contract without the journal knowing
			if pass(); len(tasksOf(t, st, lifecycle.TaskChainBalanceMismatch)) != 0 {
				t.Fatal("a first sighting must not raise a task: it may be a deposit in flight")
			}
			rep := pass()
			ts := tasksOf(t, st, lifecycle.TaskChainBalanceMismatch)
			if rep.Opened != 1 || len(ts) != 1 || ts[0].Status != lifecycle.TaskOpen || ts[0].DepositID != 0 {
				t.Fatalf("second sighting: %+v, tasks %+v, want one open task with no deposit", rep, ts)
			}
			if pass(); len(tasksOf(t, st, lifecycle.TaskChainBalanceMismatch)) != 1 {
				t.Error("the same mismatch must not open a second task")
			}
			chain.held = big.NewInt(10_000_000)
			if rep := pass(); rep.Closed != 1 {
				t.Errorf("after the balances agree: %+v, want the task closed", rep)
			}
			if ts := tasksOf(t, st, lifecycle.TaskChainBalanceMismatch); ts[0].Status != lifecycle.TaskClosed {
				t.Errorf("task %+v, want closed", ts[0])
			}
			if after, _ := st.Deposit(ctx, 1); after.State != lifecycle.Credited {
				t.Errorf("the check must not move a deposit: %s", after.State)
			}
		})
	}
}

// TestDisabledSubscriptionTasksClose: a delivery that gave up on a subscription that was
// disabled afterwards can never succeed, so its task is closed and not re-driven for ever.
func TestDisabledSubscriptionTasksClose(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			if _, err := st.NewUser(ctx); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
			defer srv.Close()
			sub, _ := events.NewSubscription(srv.URL, []string{lifecycle.EventCredited}, webhook.NewSecret(), time.Now().Add(-time.Hour))
			sub, err := st.CreateSubscription(ctx, sub)
			if err != nil {
				t.Fatal(err)
			}
			m := machine(t, st)
			d := deposit(2, 10001)
			if _, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID}); err != nil {
				t.Fatal(err)
			}
			clock := time.Now().Add(time.Minute)
			now := func() time.Time { return clock }
			disp := &events.Dispatcher{Store: st, Client: srv.Client(), Log: quiet, Now: now, MaxAttempts: 2, Backoff: func(int) time.Duration { return time.Second }}
			for range 20 {
				if _, err := disp.Round(ctx); err != nil {
					t.Fatal(err)
				}
				clock = clock.Add(2 * time.Second)
			}
			if open := tasksOf(t, st, events.TaskDeliveryFailed); len(open) != 1 {
				t.Fatalf("%d delivery-failed tasks, want 1", len(open))
			}
			if err := st.DisableSubscription(ctx, sub.ID); err != nil {
				t.Fatal(err)
			}
			r := &reconciliation.Reconciler{Store: st, Machine: m, Log: quiet, Now: now, RedriveAfter: time.Minute}
			if _, err := r.Pass(ctx); err != nil {
				t.Fatal(err)
			}
			for _, tk := range tasksOf(t, st, events.TaskDeliveryFailed) {
				if tk.Status == lifecycle.TaskOpen {
					t.Errorf("task %d is still open although its subscription is disabled", tk.ID)
				}
			}
		})
	}
}
