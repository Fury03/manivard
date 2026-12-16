package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/address"
	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/umbra"
)

func postJSON(t *testing.T, url, body string, want int, out any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("POST %s %s: %d %s, want %d", url, body, resp.StatusCode, b, want)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPaymentIntents(t *testing.T) {
	s, srv := newServer(t)
	expires := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	var in Intent
	postJSON(t, srv.URL+"/v1/payment-intents",
		`{"customer_id":"shop-7","order_id":"A-1001","asset":"`+usdcID+`","amount":"12.5","expires_at":"`+expires+`"}`,
		http.StatusCreated, &in)
	mux, _ := strconv.ParseUint(in.MuxID, 10, 64)
	want, _ := address.Derive(contract, mux)
	if !strings.HasPrefix(in.ID, "pi_") || in.Status != "open" || in.Amount != "125000000" || in.Display != "12.5" ||
		!intents.IsIntentMux(mux) || in.Address != want || !strings.HasPrefix(in.Address, "W") || in.Asset.Code != "USDC" ||
		in.ExpiresAt.Format(time.RFC3339) != expires || len(in.Deposits) != 0 {
		t.Fatalf("created %+v", in)
	}

	var listed struct {
		Intents []Intent `json:"payment_intents"`
	}
	getJSON(t, srv.URL+"/v1/payment-intents", http.StatusOK, &listed)
	if len(listed.Intents) != 1 || listed.Intents[0].ID != in.ID || listed.Intents[0].Address != in.Address {
		t.Fatalf("list %+v, want the one intent", listed)
	}

	for _, bad := range []struct {
		body string
		code int
		msg  string
	}{
		{`{"customer_id":"shop-7","order_id":"A-1001","asset":"` + usdcID + `","amount":"1"}`, http.StatusConflict, "order_id"},
		{`{"customer_id":"shop-7","asset":"USDC","amount":"1"}`, http.StatusBadRequest, "CODE:ISSUER"},
		{`{"customer_id":"shop-7","asset":"native","amount":"0"}`, http.StatusBadRequest, "positive"},
		{`{"asset":"native","amount":"1"}`, http.StatusBadRequest, "customer_id"},
		{`{"customer_id":"c","asset":"native","amount":"1","expires_at":"tomorrow"}`, http.StatusBadRequest, "RFC 3339"},
		{`{"customer_id":"c","asset":"native","amount":"1","tip":"5"}`, http.StatusBadRequest, "JSON"},
	} {
		resp, err := http.Post(srv.URL+"/v1/payment-intents", "application/json", strings.NewReader(bad.body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != bad.code || !strings.Contains(string(b), bad.msg) {
			t.Errorf("%s: %d %s, want %d mentioning %q", bad.body, resp.StatusCode, b, bad.code, bad.msg)
		}
	}

	// Paid in two parts, the second one over: partially paid, then paid.
	record(t, s, strings.Repeat("e", 64), mux, usdcID, 50_000_000, umbra.Credit, "allow list")
	var got Intent
	getJSON(t, srv.URL+"/v1/payment-intents/"+in.ID, http.StatusOK, &got)
	if got.Status != "partially_paid" || got.ReceivedDisplay != "5" || len(got.Deposits) != 1 || got.Deposits[0].IntentMatch != "under" {
		t.Fatalf("after 5: %+v", got)
	}
	d := record(t, s, strings.Repeat("f", 64), mux, usdcID, 80_000_000, umbra.Credit, "allow list")
	getJSON(t, srv.URL+"/v1/payment-intents/"+in.ID, http.StatusOK, &got)
	if got.Status != "paid" || got.Received != "130000000" || got.PaidAt == nil || len(got.Deposits) != 2 ||
		got.Deposits[1].IntentMatch != "over" || got.Deposits[1].CustomerID != "shop-7" {
		t.Fatalf("after 13: %+v", got)
	}
	getJSON(t, srv.URL+"/v1/payment-intents/pi_nope", http.StatusNotFound, nil)

	var detail depositDetail
	getJSON(t, srv.URL+"/v1/deposits/"+strconv.FormatInt(d.ID, 10), http.StatusOK, &detail)
	if detail.Deposit.State != "credited" || detail.Deposit.IntentID != in.ID || len(detail.Transitions) != 6 ||
		detail.Transitions[5].To != "credited" || detail.Transitions[5].Actor != "ledger" || len(detail.Decisions) != 1 ||
		detail.Decisions[0].Kind != umbra.Credit || len(detail.Entries) != 1 {
		t.Fatalf("detail %+v", detail)
	}
	e := detail.Entries[0]
	if e.Kind != "credit" || len(e.Lines) != 2 || e.Lines[0].Account != "custody" || e.Lines[0].Side != "debit" ||
		e.Lines[1].Account != "customer:shop-7" || e.Lines[1].Amount != "80000000" || e.DecisionID != detail.Decisions[0].ID {
		t.Fatalf("entry %+v", e)
	}
	getJSON(t, srv.URL+"/v1/deposits/999", http.StatusNotFound, nil)
	getJSON(t, srv.URL+"/v1/deposits/x", http.StatusBadRequest, nil)
}
