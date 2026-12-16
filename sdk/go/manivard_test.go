package manivard_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/api"
	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/webhook"
	manivard "github.com/Fury03/manivard/sdk/go"
)

const contract = "CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K"

// TestShopFlow is a shop's whole integration against a real Manivard API and
// dispatcher: create an intent, subscribe a webhook endpoint built with the SDK, get
// paid, and receive and verify the signed webhooks.
func TestShopFlow(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	store := ledger.NewMemory()
	server := httptest.NewServer((&api.Server{Store: store, Contract: contract, Network: "testnet", Hub: api.NewHub(), Log: quiet}).Handler())
	defer server.Close()
	c := manivard.New(server.URL)

	pi, err := c.CreatePaymentIntent(ctx, manivard.PaymentIntentParams{
		CustomerID: "shop-1", OrderID: "A-1001", Asset: manivard.USDCTestnet, Amount: "12.5"})
	if err != nil {
		t.Fatal(err)
	}
	mux, _ := strconv.ParseUint(pi.MuxID, 10, 64)
	if want, _ := manivard.NewAddress(contract, mux); pi.Address != want || !strings.HasPrefix(pi.Address, "W") || pi.Status != "open" {
		t.Fatalf("intent %+v", pi)
	}
	if _, err := c.CreatePaymentIntent(ctx, manivard.PaymentIntentParams{
		CustomerID: "shop-1", OrderID: "A-1001", Asset: manivard.USDCTestnet, Amount: "1"}); !manivard.IsConflict(err) {
		t.Fatalf("second intent for the order: %v, want a conflict", err)
	}
	if _, err := c.GetPaymentIntent(ctx, "pi_nope"); !manivard.IsNotFound(err) {
		t.Fatalf("unknown intent: %v", err)
	}

	// The shop's webhook endpoint, built with the SDK.
	var mu sync.Mutex
	got := map[string]manivard.Event{}
	var secret string
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		s := secret
		mu.Unlock()
		manivard.WebhookHandler(s, func(_ *http.Request, ev manivard.Event) error {
			mu.Lock()
			defer mu.Unlock()
			got[ev.ID] = ev // de-duplicates on the event id
			return nil
		}).ServeHTTP(w, r)
	}))
	defer shop.Close()
	sub, err := c.CreateWebhookSubscription(ctx, shop.URL+"/hooks", manivard.EventPaymentIntentPaid, manivard.EventDepositCredited)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	secret = sub.Secret
	mu.Unlock()

	// The customer pays 12.5 USDC to the intent's W... address.
	p, _ := umbra.LoadPolicy("manivard-testnet", 2)
	m := &lifecycle.Machine{Store: store, Umbra: umbra.New(p, nil, nil), Log: quiet}
	d := lifecycle.Deposit{TxHash: strings.Repeat("e", 64), EventID: fmt.Sprintf("%019d-%010d", int64(7000)<<32, 0), Ledger: 7000,
		ClosedAt: time.Now().UTC(), Contract: contract, Asset: manivard.USDCTestnet, AssetContract: "CBIE", From: "GAG5",
		Amount: big.NewInt(125_000_000), MuxID: &mux}
	dep, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: 7000, EventID: d.EventID})
	if err != nil {
		t.Fatal(err)
	}
	disp := &events.Dispatcher{Store: store, Client: shop.Client(), Log: quiet}
	for range 3 {
		if _, err := disp.Round(ctx); err != nil {
			t.Fatal(err)
		}
	}

	mu.Lock()
	types := map[string]manivard.Event{}
	for _, ev := range got {
		types[ev.Type] = ev
	}
	mu.Unlock()
	if len(types) != 2 {
		t.Fatalf("webhooks received %v, want payment_intent.paid and deposit.credited", types)
	}
	var paid struct {
		IntentID string `json:"intent_id"`
		OrderID  string `json:"order_id"`
		Status   string `json:"status"`
	}
	if err := json.Unmarshal(types[manivard.EventPaymentIntentPaid].Data, &paid); err != nil || paid.IntentID != pi.ID ||
		paid.OrderID != "A-1001" || paid.Status != "paid" {
		t.Errorf("payment_intent.paid data %s (%v)", types[manivard.EventPaymentIntentPaid].Data, err)
	}

	pi, err = c.GetPaymentIntent(ctx, pi.ID)
	if err != nil || pi.Status != "paid" || pi.Received != "125000000" || len(pi.Deposits) != 1 {
		t.Fatalf("intent after payment %+v, %v", pi, err)
	}
	detail, err := c.GetDeposit(ctx, dep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Deposit.State != "credited" || detail.Deposit.IntentMatch != "exact" || len(detail.Entries) != 1 ||
		len(detail.Decisions) != 1 || detail.Decisions[0].PolicyVersion != 2 || len(detail.Transitions) != 6 {
		t.Errorf("deposit detail %+v", detail)
	}
	delivered := 0
	for _, w := range detail.Webhooks {
		if w.Status == "delivered" {
			delivered++
		}
	}
	if delivered != 2 {
		t.Errorf("webhooks on the deposit %+v, want 2 delivered", detail.Webhooks)
	}
}

func TestVerifyWebhook(t *testing.T) {
	secret := webhook.NewSecret()
	body := []byte(`{"id":"evt_1","type":"deposit.credited","created_at":"2026-12-19T09:00:00Z","data":{"deposit_id":7}}`)
	sig := webhook.Sign(secret, time.Now(), body)

	ev, err := manivard.VerifyWebhook(secret, sig, body)
	if err != nil || ev.ID != "evt_1" || ev.Type != manivard.EventDepositCredited {
		t.Fatalf("VerifyWebhook = %+v, %v", ev, err)
	}
	for name, tc := range map[string]struct {
		secret, sig string
		body        []byte
		want        error
	}{
		"other secret": {webhook.NewSecret(), sig, body, manivard.ErrBadSignature},
		"tampered":     {secret, sig, []byte(strings.Replace(string(body), "7", "8", 1)), manivard.ErrBadSignature},
		"old":          {secret, webhook.Sign(secret, time.Now().Add(-10*time.Minute), body), body, manivard.ErrStale},
		"no header":    {secret, "", body, manivard.ErrMalformed},
	} {
		if _, err := manivard.VerifyWebhook(tc.secret, tc.sig, tc.body); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}

	// The handler: 204 for a good request, 400 for a bad one, 500 when the shop fails.
	h := manivard.WebhookHandler(secret, func(_ *http.Request, ev manivard.Event) error {
		if ev.ID == "evt_fail" {
			return errors.New("database down")
		}
		return nil
	})
	post := func(sig string, body []byte) int {
		req := httptest.NewRequest(http.MethodPost, "/hooks", strings.NewReader(string(body)))
		req.Header.Set(manivard.SignatureHeader, sig)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		_, _ = io.Copy(io.Discard, rec.Body)
		return rec.Code
	}
	if code := post(sig, body); code != http.StatusNoContent {
		t.Errorf("good request: %d", code)
	}
	if code := post("t=1,v1=00", body); code != http.StatusBadRequest {
		t.Errorf("bad signature: %d", code)
	}
	failBody := []byte(`{"id":"evt_fail","type":"deposit.credited","created_at":"2026-12-19T09:00:00Z","data":{}}`)
	if code := post(webhook.Sign(secret, time.Now(), failBody), failBody); code != http.StatusInternalServerError {
		t.Errorf("handler error: %d", code)
	}
}
