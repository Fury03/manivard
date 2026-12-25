package events_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/webhook"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"

var quiet = slog.New(slog.DiscardHandler)

// clock is a settable time shared by a test's dispatchers.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// credit observes n USDC deposits for customers 10001 to 10003 and returns them,
// credited. Each writes five events (detected to credited).
func credit(t *testing.T, st ledger.Store, n int) []lifecycle.Deposit {
	t.Helper()
	ctx := context.Background()
	p, err := umbra.LoadPolicy("manivard-testnet", 1)
	if err != nil {
		t.Fatal(err)
	}
	m := &lifecycle.Machine{Store: st, Umbra: umbra.New(p, nil, nil), Log: quiet}
	for range 3 {
		if _, err := st.NewUser(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var out []lifecycle.Deposit
	for i := range n {
		mux := uint64(10001 + i%3)
		l := uint32(5000 + i)
		d := lifecycle.Deposit{TxHash: fmt.Sprintf("%064x", 7000+i), EventID: fmt.Sprintf("%019d-%010d", int64(l)<<32, 0),
			Ledger: l, ClosedAt: time.Now().UTC(), Contract: "CCE6", Asset: usdc, AssetContract: "CSAC", From: "GAS5",
			Amount: big.NewInt(int64(10_000_000 * (i + 1))), MuxID: &mux}
		got, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: l, EventID: d.EventID})
		if err != nil {
			t.Fatal(err)
		}
		got, err = st.Deposit(ctx, got.ID)
		if err != nil || got.State != lifecycle.Credited {
			t.Fatalf("deposit %d: %s, %v", i, got.State, err)
		}
		out = append(out, got)
	}
	return out
}

type received struct {
	id, typ string
	body    []byte
}

// receiver records every request it gets, verifies its signature, and answers with
// whatever answer returns.
type receiver struct {
	mu     sync.Mutex
	secret string
	got    []received
	bad    int
	answer func(r *http.Request, n int) int
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	if err := webhook.Verify(rc.secret, r.Header.Get(webhook.SignatureHeader), body, time.Now(), 30*24*time.Hour); err != nil {
		rc.bad++
	}
	rc.got = append(rc.got, received{r.Header.Get(webhook.EventIDHeader), r.Header.Get(webhook.EventTypeHeader), body})
	n := len(rc.got)
	rc.mu.Unlock()
	code := http.StatusNoContent
	if rc.answer != nil {
		code = rc.answer(r, n)
	}
	w.WriteHeader(code)
}

func subscribe(t *testing.T, st ledger.Store, url string, types ...string) events.Subscription {
	t.Helper()
	s, err := events.NewSubscription(url, types, webhook.NewSecret(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err = st.CreateSubscription(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// drain runs rounds, moving the clock on, until a round finds nothing to send and nothing
// is pending (so events written by the last round are fanned out too).
func drain(t *testing.T, st ledger.Store, d *events.Dispatcher, c *clock) {
	t.Helper()
	for range 200 {
		n, err := d.Round(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		pending, err := st.Deliveries(context.Background(), events.Filter{Status: events.Pending})
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 && len(pending) == 0 {
			return
		}
		c.add(time.Minute)
	}
	t.Fatal("deliveries still pending after 200 rounds")
}

// crashingStore fails the first Finish calls it is told to, as if the process died after
// the receiver answered and before the result was written.
type crashingStore struct {
	ledger.Store
	mu    sync.Mutex
	crash int
}

func (c *crashingStore) Finish(ctx context.Context, a events.Attempt, o events.Outcome) error {
	c.mu.Lock()
	crash := c.crash > 0
	if crash {
		c.crash--
	}
	c.mu.Unlock()
	if crash {
		return errors.New("process killed")
	}
	return c.Store.Finish(ctx, a, o)
}

// TestKillDispatcherMidDelivery kills a dispatcher while requests are in flight, and
// another after a receiver answered but before the result was stored, then restarts:
// every event is delivered, none is lost, and a receiver sees a duplicate only as the
// same event id with the same body.
func TestKillDispatcherMidDelivery(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			hung := make(chan struct{})
			var once sync.Once
			rc := &receiver{answer: func(r *http.Request, n int) int {
				if n == 3 { // the third request hangs until its sender dies
					once.Do(func() { close(hung) })
					<-r.Context().Done()
				}
				return http.StatusOK
			}}
			srv := httptest.NewServer(rc)
			defer srv.Close()
			sub := subscribe(t, st, srv.URL)
			rc.secret = sub.Secret
			credit(t, st, 8)
			outbox, err := st.Events(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(outbox) != 40 {
				t.Fatalf("%d events in the outbox, want 40", len(outbox))
			}

			c := &clock{t: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}
			newDispatcher := func(s events.Store) *events.Dispatcher {
				return &events.Dispatcher{Store: s, Client: srv.Client(), Log: quiet, Now: c.now, Lease: 30 * time.Second, Batch: 5}
			}

			// First dispatcher: killed while the third request hangs.
			runCtx, kill := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				newDispatcher(st).Run(runCtx, nil)
			}()
			<-hung
			kill()
			<-done

			// Second dispatcher: dies twice after the receiver answered.
			crashing := &crashingStore{Store: st, crash: 2}
			if _, err := newDispatcher(crashing).Round(ctx); err == nil {
				t.Fatal("expected the crashing round to report the lost writes")
			}

			// Restart after the leases ran out.
			c.add(time.Minute)
			drain(t, st, newDispatcher(st), c)

			ds, err := st.Deliveries(ctx, events.Filter{SubscriptionID: sub.ID})
			if err != nil {
				t.Fatal(err)
			}
			if len(ds) != len(outbox) {
				t.Fatalf("%d deliveries for %d events", len(ds), len(outbox))
			}
			for _, d := range ds {
				if d.Status != events.Delivered {
					t.Errorf("delivery %d of %s is %s", d.ID, d.EventID, d.Status)
				}
			}
			rc.mu.Lock()
			defer rc.mu.Unlock()
			if rc.bad != 0 {
				t.Errorf("%d requests failed signature verification", rc.bad)
			}
			first := map[string][]byte{}
			dups := 0
			for _, r := range rc.got {
				if b, ok := first[r.id]; ok {
					dups++
					if !bytes.Equal(b, r.body) {
						t.Errorf("event %s redelivered with a different body", r.id)
					}
					continue
				}
				first[r.id] = r.body
			}
			for _, ev := range outbox {
				b, ok := first[ev.ID]
				if !ok {
					t.Errorf("event %s (%s) never reached the receiver", ev.ID, ev.Type)
					continue
				}
				if !bytes.Equal(b, events.Payload(ev)) {
					t.Errorf("event %s body %s, want %s", ev.ID, b, events.Payload(ev))
				}
			}
			if len(first) != len(outbox) {
				t.Errorf("receiver saw %d distinct ids, want %d", len(first), len(outbox))
			}
			// The hung request and the two lost writes were each sent again.
			if dups < 3 {
				t.Errorf("%d duplicates, want at least 3 (the kill and the two crashes)", dups)
			}
		})
	}
}

// TestDeadEndpointKeepsCredit: deliveries to an endpoint that always fails are retried,
// recorded and finally failed, with a task and a webhook.delivery_failed event; the
// credit stands. A manual retry after the endpoint recovers delivers.
func TestDeadEndpointKeepsCredit(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			var mu sync.Mutex
			up := false
			rc := &receiver{answer: func(*http.Request, int) int {
				mu.Lock()
				defer mu.Unlock()
				if up {
					return http.StatusOK
				}
				return http.StatusServiceUnavailable
			}}
			srv := httptest.NewServer(rc)
			defer srv.Close()
			dead := subscribe(t, st, srv.URL, lifecycle.EventCredited)
			rc.secret = dead.Secret
			// A second subscriber hears about the failures, and only about them.
			wr := &receiver{}
			watch := httptest.NewServer(wr)
			defer watch.Close()
			watcher := subscribe(t, st, watch.URL, events.EventDeliveryFailed)
			wr.secret = watcher.Secret

			deps := credit(t, st, 2)
			c := &clock{t: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}
			d := &events.Dispatcher{Store: st, Client: srv.Client(), Log: quiet, Now: c.now, MaxAttempts: 3,
				Backoff: func(int) time.Duration { return 30 * time.Second }}
			drain(t, st, d, c)

			for _, dep := range deps {
				got, err := st.Deposit(ctx, dep.ID)
				if err != nil || got.State != lifecycle.Credited {
					t.Fatalf("deposit %d is %s (%v) after the webhook failed, want credited", dep.ID, got.State, err)
				}
			}
			if b, _ := st.Balances(ctx, "10001"); b[usdc] == nil || b[usdc].Int64() != 10_000_000 {
				t.Errorf("balance %v after the webhook failed", b)
			}

			failed, err := st.Deliveries(ctx, events.Filter{SubscriptionID: dead.ID})
			if err != nil {
				t.Fatal(err)
			}
			if len(failed) != 2 {
				t.Fatalf("%d deliveries, want 2 (deposit.credited only)", len(failed))
			}
			for _, f := range failed {
				if f.Status != events.Failed || f.Attempts != 3 || f.LastError != "HTTP 503" || f.EventType != lifecycle.EventCredited {
					t.Errorf("delivery %+v, want failed after 3 attempts with HTTP 503", f)
				}
				as, err := st.Attempts(ctx, f.ID)
				if err != nil {
					t.Fatal(err)
				}
				if len(as) != 3 || as[2].N != 3 || as[2].StatusCode != 503 {
					t.Errorf("attempts %+v, want 3 recorded", as)
				}
			}
			tasks, _ := st.Tasks(ctx)
			n := 0
			for _, tk := range tasks {
				if tk.Type == events.TaskDeliveryFailed {
					n++
				}
			}
			if n != 2 {
				t.Errorf("%d %s tasks, want 2", n, events.TaskDeliveryFailed)
			}
			wr.mu.Lock()
			if len(wr.got) != 2 || wr.got[0].typ != events.EventDeliveryFailed {
				t.Errorf("watcher got %d requests (%v), want 2 webhook.delivery_failed", len(wr.got), wr.got)
			}
			wr.mu.Unlock()
			if mine, _ := st.Deliveries(ctx, events.Filter{SubscriptionID: dead.ID, Status: events.Pending}); len(mine) != 0 {
				t.Errorf("the failing subscription was sent its own failure events: %v", mine)
			}

			// Recovery: the endpoint comes back and an operator retries.
			mu.Lock()
			up = true
			mu.Unlock()
			if _, err := st.Retry(ctx, failed[0].ID, c.now()); err != nil {
				t.Fatal(err)
			}
			if _, err := st.Retry(ctx, failed[0].ID, c.now()); !errors.Is(err, events.ErrConflict) {
				t.Errorf("second retry: %v, want ErrConflict", err)
			}
			drain(t, st, d, c)
			again, _ := st.Deliveries(ctx, events.Filter{EventID: failed[0].EventID, SubscriptionID: dead.ID})
			if len(again) != 1 || again[0].Status != events.Delivered || again[0].Attempts != 4 {
				t.Errorf("after retry %+v, want delivered on the 4th attempt", again)
			}
		})
	}
}

// TestSubscriptionScope: a subscription receives only the types it asked for, only
// events written after it was made, and nothing once disabled.
func TestSubscriptionScope(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			rc := &receiver{}
			srv := httptest.NewServer(rc)
			defer srv.Close()
			credit(t, st, 1) // before any subscription
			late := subscribe(t, st, srv.URL, lifecycle.EventCredited, lifecycle.EventIntentPaid)
			off := subscribe(t, st, srv.URL)
			if err := st.DisableSubscription(ctx, off.ID); err != nil {
				t.Fatal(err)
			}
			if err := st.DisableSubscription(ctx, "whs_nope"); !errors.Is(err, events.ErrNotFound) {
				t.Errorf("disable unknown: %v", err)
			}
			rc.secret = late.Secret
			c := &clock{t: time.Now()}
			d := &events.Dispatcher{Store: st, Client: srv.Client(), Log: quiet, Now: c.now}
			drain(t, st, d, c)
			if n := len(rc.got); n != 0 {
				t.Fatalf("%d requests for events written before the subscription", n)
			}
			// Three more deposits, after it.
			p, _ := umbra.LoadPolicy("manivard-testnet", 1)
			m := &lifecycle.Machine{Store: st, Umbra: umbra.New(p, nil, nil), Log: quiet}
			for i := range 3 {
				mux := uint64(10001)
				l := uint32(9000 + i)
				dep := lifecycle.Deposit{TxHash: fmt.Sprintf("%064x", 9000+i), EventID: fmt.Sprintf("%019d-%010d", int64(l)<<32, 0),
					Ledger: l, ClosedAt: time.Now().UTC(), Contract: "CCE6", Asset: usdc, AssetContract: "CSAC", From: "GAS5",
					Amount: big.NewInt(1), MuxID: &mux}
				if _, _, err := m.Observe(ctx, dep, cursor.Cursor{Ledger: l, EventID: dep.EventID}); err != nil {
					t.Fatal(err)
				}
			}
			drain(t, st, d, c)
			rc.mu.Lock()
			defer rc.mu.Unlock()
			if len(rc.got) != 3 || rc.bad != 0 {
				t.Fatalf("%d requests (%d bad signatures), want 3", len(rc.got), rc.bad)
			}
			for _, r := range rc.got {
				if r.typ != lifecycle.EventCredited {
					t.Errorf("got a %s event", r.typ)
				}
			}
		})
	}
}

func TestNewSubscription(t *testing.T) {
	for _, tc := range []struct {
		url   string
		types []string
		ok    bool
	}{
		{"https://shop.example/hooks", nil, true},
		{"http://shop.example:8081/hooks", []string{"deposit.credited", "payment_intent.paid"}, true},
		{"ftp://shop.example/hooks", nil, false},
		{"/hooks", nil, false},
		{"https://user:pw@shop.example/hooks", nil, false},
		{"https://shop.example/hooks", []string{"deposit.made"}, false},
		{"https://shop.example/hooks", []string{"deposit.credited", "deposit.credited"}, false},
	} {
		s, err := events.NewSubscription(tc.url, tc.types, "whsec_x", time.Now())
		if (err == nil) != tc.ok {
			t.Errorf("NewSubscription(%q, %v) = %v", tc.url, tc.types, err)
		}
		if err != nil && !errors.Is(err, events.ErrInvalid) {
			t.Errorf("error %v is not ErrInvalid", err)
		}
		if err == nil && (len(s.ID) != 36 || s.ID[:4] != "whs_") {
			t.Errorf("id %q", s.ID)
		}
	}
}

func TestPublicAddresses(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700:4700::1111": true, "93.184.215.14": true,
		"127.0.0.1": false, "::1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false,
		"169.254.169.254": false, "fdaa:0:1::3": false, "fe80::1": false, "0.0.0.0": false, "::": false,
		"100.64.0.1": false, "::ffff:127.0.0.1": false, "::ffff:10.0.0.1": false, "224.0.0.1": false,
		"64:ff9b::a00:1": false,
	} {
		if got := events.Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
	// The default client will not call a loopback receiver.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("request reached a loopback server") }))
	defer srv.Close()
	_, err := events.PublicClient(2 * time.Second).Get(srv.URL)
	if !errors.Is(err, events.ErrPrivateAddress) {
		t.Errorf("GET %s: %v, want ErrPrivateAddress", srv.URL, err)
	}
}

func TestDefaultBackoff(t *testing.T) {
	var got []time.Duration
	for n := 1; n <= 9; n++ {
		got = append(got, events.DefaultBackoff(n))
	}
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second,
		320 * time.Second, 640 * time.Second, 1280 * time.Second, 2560 * time.Second}
	if !slices.Equal(got, want) {
		t.Errorf("backoff %v, want %v", got, want)
	}
	if events.DefaultBackoff(30) != time.Hour {
		t.Errorf("backoff is not capped at 1 h")
	}
}

// TestFailureNoticesDoNotMultiply: two subscriptions to every event type, both dead, used to
// feed each other: each one's failure notice failed on the other and made a new notice, without
// end. A notice that cannot be delivered is now recorded as failed and not reported again.
func TestFailureNoticesDoNotMultiply(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
			defer dead.Close()
			subscribe(t, st, dead.URL)
			subscribe(t, st, dead.URL)
			credit(t, st, 1)
			c := &clock{t: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}
			d := &events.Dispatcher{Store: st, Client: dead.Client(), Log: quiet, Now: c.now, MaxAttempts: 2,
				Backoff: func(int) time.Duration { return 30 * time.Second }}
			drain(t, st, d, c)
			tasks, _ := st.Tasks(ctx)
			if len(tasks) > 20 {
				t.Fatalf("%d tasks after one credit with two dead subscriptions: failure notices are multiplying", len(tasks))
			}
		})
	}
}

func TestDeliveryFilterTypeAndLimit(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := open(t)
			ctx := context.Background()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
			defer srv.Close()
			subscribe(t, st, srv.URL)
			credit(t, st, 8)
			c := &clock{t: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)}
			drain(t, st, &events.Dispatcher{Store: st, Client: srv.Client(), Log: quiet, Now: c.now, Batch: 50}, c)
			all, err := st.Deliveries(ctx, events.Filter{})
			if err != nil || len(all) != 40 {
				t.Fatalf("all deliveries: %d, %v (want 40: five events for each of eight deposits)", len(all), err)
			}
			if got, _ := st.Deliveries(ctx, events.Filter{Limit: 5}); len(got) != 5 || got[0].ID != all[0].ID {
				t.Errorf("limit 5 gave %d, oldest first: %+v", len(got), got)
			}
			credited, err := st.Deliveries(ctx, events.Filter{Type: lifecycle.EventCredited})
			if err != nil || len(credited) != 8 {
				t.Errorf("credited deliveries: %d, %v (want 8, one per deposit)", len(credited), err)
			}
		})
	}
}
