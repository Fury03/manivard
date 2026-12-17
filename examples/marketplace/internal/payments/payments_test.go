package payments_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	manivard "github.com/Fury03/manivard/sdk/go"

	"github.com/Fury03/manivard/examples/marketplace/internal/payments"
	"github.com/Fury03/manivard/examples/marketplace/internal/store"
	"github.com/Fury03/manivard/examples/marketplace/internal/storetest"
	"github.com/Fury03/manivard/internal/webhook"
)

// fakeManivard answers the three calls the marketplace makes.
type fakeManivard struct {
	paid    map[string]bool
	created []map[string]any
}

func (f *fakeManivard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/payment-intents":
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.created = append(f.created, in)
		id := "pi_" + in["order_id"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "open", "address": "WTESTADDRESS" + id, "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339)})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/webhook-subscriptions":
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "whs_1", "secret": "whsec_test"})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/payment-intents/"):
		id := strings.TrimPrefix(r.URL.Path, "/v1/payment-intents/")
		st := "open"
		if f.paid[id] {
			st = "paid"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": st})
	default:
		http.NotFound(w, r)
	}
}

func gateway(t *testing.T) (*payments.Gateway, *fakeManivard, *store.Store) {
	t.Helper()
	st := storetest.New(t)
	fm := &fakeManivard{paid: map[string]bool{}}
	srv := httptest.NewServer(fm)
	t.Cleanup(srv.Close)
	g := &payments.Gateway{Client: manivard.New(srv.URL), ManivardURL: srv.URL, PublicURL: "https://shop.example", Asset: manivard.Native,
		PerUSD: big.NewRat(1, 1), Window: 30 * time.Minute, Store: st, Log: slog.New(slog.DiscardHandler)}
	g.Up.Store(true)
	return g, fm, st
}

func placeOrder(t *testing.T, g *payments.Gateway, st *store.Store) store.Order {
	t.Helper()
	ctx := context.Background()
	u, _ := st.CreateUser(ctx, "b@example.com", "B", "x", "buyer")
	su, _ := st.CreateUser(ctx, "s@example.com", "S", "x", "seller")
	sl, _ := st.CreateSeller(ctx, store.Seller{UserID: su.ID, Slug: "s", Name: "S", Status: "approved"})
	p, _ := st.CreateProduct(ctx, store.Product{SellerID: sl.ID, Slug: "p", Title: "P", Category: "home", PriceCents: 2500, Status: "published"}, []store.Variant{{Name: "One", Stock: 9}})
	vs, _ := st.Variants(ctx, p.ID)
	_ = st.CartAdd(ctx, "c", vs[0].ID, 1)
	std, _ := store.DeliveryMethodBySlug("standard")
	o, err := st.CreateOrder(ctx, store.NewOrderParams{UserID: u.ID, Email: u.Email, ShipName: "B", Line1: "1", City: "T", Postcode: "1", Country: "NG", Delivery: std, Cart: "c",
		Expires: time.Now().Add(g.Window), Quote: g.Quote})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.CreateIntent(ctx, o); err != nil {
		t.Fatal(err)
	}
	o, _ = st.Order(ctx, o.ID)
	return o
}

func TestQuote(t *testing.T) {
	g := &payments.Gateway{Asset: manivard.Native, PerUSD: big.NewRat(1, 1)}
	for cents, want := range map[int64]string{3100: "31", 1: "0.01", 12345: "123.45"} {
		if _, got, _ := g.Quote(cents); got != want {
			t.Errorf("%d cents: %s, want %s", cents, got, want)
		}
	}
	g.PerUSD = big.NewRat(25, 2) // 12.5 per dollar
	if _, got, _ := g.Quote(1000); got != "125" {
		t.Errorf("at 12.5 per dollar, $10 is %s, want 125", got)
	}
	g.PerUSD = big.NewRat(3, 1)
	if _, got, _ := g.Quote(100); got != "3" {
		t.Errorf("got %s", got)
	}
}

func sign(secret string, body []byte) string { return webhook.Sign(secret, time.Now(), body) }

func post(t *testing.T, h http.Handler, secret string, ev map[string]any) int {
	t.Helper()
	body, _ := json.Marshal(ev)
	req := httptest.NewRequest(http.MethodPost, "/hooks/manivard", bytes.NewReader(body))
	if secret != "" {
		req.Header.Set(manivard.SignatureHeader, sign(secret, body))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// TestOnlyAVerifiedEventPays: a forged or unsigned request never changes an order; a signed
// one does; the same event twice changes nothing more.
func TestOnlyAVerifiedEventPays(t *testing.T) {
	g, fm, st := gateway(t)
	ctx := context.Background()
	if err := g.Subscribe(ctx); err != nil {
		t.Fatal(err)
	}
	o := placeOrder(t, g, st)
	if len(fm.created) != 1 || fm.created[0]["order_id"] != o.ID || fm.created[0]["amount"] != "31" {
		t.Fatalf("intent request %+v, want order %s and 31", fm.created, o.ID)
	}
	if o.IntentID == nil || !strings.HasPrefix(o.PayAddress, "WTEST") {
		t.Fatalf("order %+v has no intent", o)
	}
	h := g.Handler()
	ev := map[string]any{"id": "evt_1", "type": "payment_intent.paid", "created_at": time.Now().Format(time.RFC3339),
		"data": map[string]any{"intent_id": *o.IntentID}}

	if c := post(t, h, "", ev); c != http.StatusBadRequest {
		t.Errorf("unsigned: %d, want 400", c)
	}
	if c := post(t, h, "whsec_wrong", ev); c != http.StatusBadRequest {
		t.Errorf("wrong secret: %d, want 400", c)
	}
	if x, _ := st.Order(ctx, o.ID); x.Status != "pending_payment" {
		t.Fatalf("a forged request changed the order to %s", x.Status)
	}
	if c := post(t, h, "whsec_test", ev); c != http.StatusNoContent {
		t.Errorf("signed: %d, want 204", c)
	}
	if x, _ := st.Order(ctx, o.ID); x.Status != "paid" {
		t.Errorf("order %s, want paid", x.Status)
	}
	if c := post(t, h, "whsec_test", ev); c != http.StatusNoContent {
		t.Errorf("repeat: %d, want 204", c)
	}
	n := 0
	for _, r := range g.Recent() {
		if r.Result == "already applied; ignored" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d repeats noted, want 1: %+v", n, g.Recent())
	}

	// The demo switch: while off, even a valid event is refused with 503 and changes nothing.
	o2 := placeOrder2(t, g, st)
	g.Up.Store(false)
	ev2 := map[string]any{"id": "evt_2", "type": "payment_intent.paid", "created_at": time.Now().Format(time.RFC3339), "data": map[string]any{"intent_id": *o2.IntentID}}
	if c := post(t, h, "whsec_test", ev2); c != http.StatusServiceUnavailable {
		t.Errorf("switched off: %d, want 503", c)
	}
	if x, _ := st.Order(ctx, o2.ID); x.Status != "pending_payment" {
		t.Errorf("order %s while the endpoint was off", x.Status)
	}
	g.Up.Store(true)
	if c := post(t, h, "whsec_test", ev2); c != http.StatusNoContent {
		t.Errorf("after switching on, Manivard's retry: %d", c)
	}
	if x, _ := st.Order(ctx, o2.ID); x.Status != "paid" {
		t.Errorf("order %s after the retry, want paid", x.Status)
	}
}

func placeOrder2(t *testing.T, g *payments.Gateway, st *store.Store) store.Order {
	t.Helper()
	ctx := context.Background()
	u, _ := st.UserByEmail(ctx, "b@example.com")
	vs, _ := st.Variants(ctx, 1)
	_ = st.CartAdd(ctx, "c2", vs[0].ID, 1)
	std, _ := store.DeliveryMethodBySlug("standard")
	o, err := st.CreateOrder(ctx, store.NewOrderParams{UserID: u.ID, Email: u.Email, ShipName: "B", Line1: "1", City: "T", Postcode: "1", Country: "NG", Delivery: std, Cart: "c2",
		Expires: time.Now().Add(g.Window), Quote: g.Quote})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.CreateIntent(ctx, o); err != nil {
		t.Fatal(err)
	}
	o, _ = st.Order(ctx, o.ID)
	return o
}

// TestReconcileAsksManivard: with the webhook lost, an old unpaid order is marked paid only
// when Manivard itself says the intent is paid.
func TestReconcileAsksManivard(t *testing.T) {
	g, fm, st := gateway(t)
	ctx := context.Background()
	o := placeOrder(t, g, st)
	if n := g.ReconcileOnce(ctx, 0); n != 0 {
		t.Errorf("an open intent marked %d orders paid", n)
	}
	if n := g.ReconcileOnce(ctx, time.Hour); n != 0 {
		t.Errorf("a young order was asked about: %d", n)
	}
	fm.paid[*o.IntentID] = true
	if n := g.ReconcileOnce(ctx, time.Hour); n != 0 {
		t.Errorf("an order younger than minAge was marked paid")
	}
	if n := g.ReconcileOnce(ctx, 0); n != 1 {
		t.Fatalf("reconcile marked %d paid, want 1", n)
	}
	x, _ := st.Order(ctx, o.ID)
	evs, _ := st.OrderEvents(ctx, o.ID)
	if x.Status != "paid" || !strings.Contains(evs[len(evs)-1].Text, "asking Manivard directly") {
		t.Errorf("order %s, last event %q", x.Status, evs[len(evs)-1].Text)
	}
	if n := g.ReconcileOnce(ctx, 0); n != 0 {
		t.Errorf("a paid order was marked again: %d", n)
	}
}
