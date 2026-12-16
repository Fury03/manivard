package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/webhook"
	manivard "github.com/Fury03/manivard/sdk/go"
)

// fakeManivard answers the three calls the shop makes.
func fakeManivard(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"allow":[{"id":"native","sac":"CSAC"}]}`)
	})
	mux.HandleFunc("POST /v1/webhook-subscriptions", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"whs_1","secret":"whsec_test"}`)
	})
	mux.HandleFunc("POST /v1/payment-intents", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"pi_1","status":"open","display":"2","address":"WTEST","expires_at":"2030-01-01T00:00:00Z"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newShop(t *testing.T) (*shop, http.Handler) {
	t.Helper()
	m := fakeManivard(t)
	s := &shop{client: manivard.New(m.URL), assetID: manivard.Native, assetCode: "XLM", manivard: m.URL, publicURL: "http://shop.test",
		orders: map[string]*order{}, byIntent: map[string]*order{}, seen: map[string]bool{}}
	s.up.Store(true)
	s.loadTemplates()
	if err := s.learnAsset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.subscribe(context.Background(), filepath.Join(t.TempDir(), "state.json"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if s.secret != "whsec_test" || s.sac != "CSAC" {
		t.Fatalf("secret %q, sac %q", s.secret, s.sac)
	}
	return s, routes(s)
}

func send(t *testing.T, h http.Handler, secret, typ, id string, data any) *httptest.ResponseRecorder {
	t.Helper()
	d, _ := json.Marshal(data)
	body, _ := json.Marshal(map[string]any{"id": id, "type": typ, "created_at": time.Now().UTC(), "data": json.RawMessage(d)})
	req := httptest.NewRequest(http.MethodPost, "/hooks/manivard", strings.NewReader(string(body)))
	req.Header.Set(webhook.SignatureHeader, webhook.Sign(secret, time.Now(), body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func place(t *testing.T, h http.Handler) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader(url.Values{"product": {"mug"}, "customer": {"ada"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("checkout: %d %s", rec.Code, rec.Body)
	}
	return strings.TrimPrefix(rec.Header().Get("Location"), "/orders/")
}

func TestOrderLifecycle(t *testing.T) {
	s, h := newShop(t)
	id := place(t, h)
	o, _ := s.find(id)
	if o.Status != "awaiting payment" || o.Address != "WTEST" {
		t.Fatalf("new order %+v", o)
	}

	// A bad signature changes nothing.
	if rec := send(t, h, "wrong", manivard.EventPaymentIntentPaid, "evt_x", map[string]any{"intent_id": "pi_1"}); rec.Code != http.StatusBadRequest {
		t.Errorf("bad signature: %d, want 400", rec.Code)
	}
	if o.Status != "awaiting payment" {
		t.Fatal("an unsigned event changed the order")
	}

	// A quarantined deposit puts the order under review; a paid event then pays it, and a
	// repeat of the same event changes nothing.
	send(t, h, s.secret, manivard.EventDepositQuarantined, "evt_1", map[string]any{"intent_id": "pi_1"})
	if o.Status != "under review" {
		t.Errorf("after quarantine: %s", o.Status)
	}
	send(t, h, s.secret, manivard.EventPaymentIntentPaid, "evt_2", map[string]any{"intent_id": "pi_1"})
	lines := len(o.Log)
	rec := send(t, h, s.secret, manivard.EventPaymentIntentPaid, "evt_2", map[string]any{"intent_id": "pi_1"})
	if rec.Code != http.StatusNoContent || o.Status != "paid" || len(o.Log) != lines {
		t.Errorf("after a repeat: %d, %s, %d log lines (was %d)", rec.Code, o.Status, len(o.Log), lines)
	}
}

func TestEndpointSwitch(t *testing.T) {
	s, h := newShop(t)
	id := place(t, h)
	o, _ := s.find(id)

	req := httptest.NewRequest(http.MethodPost, "/demo/endpoint", strings.NewReader("state=down"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if rec := send(t, h, s.secret, manivard.EventPaymentIntentPaid, "evt_1", map[string]any{"intent_id": "pi_1"}); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("switched off: %d, want 503", rec.Code)
	}
	if o.Status != "awaiting payment" {
		t.Errorf("an event the shop refused changed the order: %s", o.Status)
	}
	req = httptest.NewRequest(http.MethodPost, "/demo/endpoint", strings.NewReader("state=up"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(httptest.NewRecorder(), req)
	// The same event, redelivered (as Manivard does), now lands.
	if rec := send(t, h, s.secret, manivard.EventPaymentIntentPaid, "evt_1", map[string]any{"intent_id": "pi_1"}); rec.Code != http.StatusNoContent || o.Status != "paid" {
		t.Errorf("after recovery: %d, %s", rec.Code, o.Status)
	}
}

func TestPagesRender(t *testing.T) {
	_, h := newShop(t)
	id := place(t, h)
	for _, p := range []string{"/", "/orders", "/orders/" + id, "/demo", "/orders/" + id + "/status"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: %d", p, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orders/KK-0000", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown order: %d, want 404", rec.Code)
	}
}
