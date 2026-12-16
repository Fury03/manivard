package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/umbra"
)

func TestWebhookAPI(t *testing.T) {
	s, srv := newServer(t)
	ctx := context.Background()

	var sub Subscription
	postJSON(t, srv.URL+"/v1/webhook-subscriptions", `{"url":"https://shop.example/hooks","event_types":["deposit.credited"]}`,
		http.StatusCreated, &sub)
	if !strings.HasPrefix(sub.ID, "whs_") || !strings.HasPrefix(sub.Secret, "whsec_") || sub.URL != "https://shop.example/hooks" ||
		len(sub.EventTypes) != 1 || sub.Disabled {
		t.Fatalf("created %+v", sub)
	}
	for _, bad := range []struct{ body, msg string }{
		{`{"url":"ftp://shop.example"}`, "http or https"},
		{`{"url":"https://shop.example","event_types":["deposit.made"]}`, "unknown event type"},
		{`{"url":"https://shop.example","extra":1}`, "extra"},
	} {
		var e struct{ Error string }
		postJSON(t, srv.URL+"/v1/webhook-subscriptions", bad.body, http.StatusBadRequest, &e)
		if !strings.Contains(e.Error, bad.msg) {
			t.Errorf("%s: error %q, want it to mention %q", bad.body, e.Error, bad.msg)
		}
	}
	var list struct{ Subscriptions []Subscription }
	getJSON(t, srv.URL+"/v1/webhook-subscriptions", http.StatusOK, &list)
	if len(list.Subscriptions) != 1 || list.Subscriptions[0].Secret != "" {
		t.Fatalf("list %+v: want one subscription and no secret", list)
	}

	// The shop's endpoint is down: the credit stands and the delivery fails.
	user, _ := s.Store.NewUser(ctx)
	dep := record(t, s, strings.Repeat("c", 64), user, usdcID, 10_000_000, umbra.Credit, "on the allow list")
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer down.Close()
	// The first subscription names a host the test cannot reach: disable it, and
	// subscribe the dead endpoint instead. It hears only about later deposits.
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/v1/webhook-subscriptions/"+sub.ID, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: %v %v", resp, err)
	}
	resp.Body.Close()
	var got Subscription
	getJSON(t, srv.URL+"/v1/webhook-subscriptions/"+sub.ID, http.StatusOK, &got)
	if !got.Disabled || got.Secret != "" {
		t.Errorf("after DELETE %+v", got)
	}
	var dead Subscription
	postJSON(t, srv.URL+"/v1/webhook-subscriptions", `{"url":"`+down.URL+`","event_types":["deposit.credited"]}`, http.StatusCreated, &dead)
	dep2 := record(t, s, strings.Repeat("d", 64), user, usdcID, 20_000_000, umbra.Credit, "on the allow list")
	d := &events.Dispatcher{Store: s.Store, Client: down.Client(), MaxAttempts: 1}
	for range 3 {
		if _, err := d.Round(ctx); err != nil {
			t.Fatal(err)
		}
	}

	var detail depositDetail
	getJSON(t, srv.URL+"/v1/deposits/"+itoa(dep2.ID), http.StatusOK, &detail)
	if detail.Deposit.State != "credited" {
		t.Fatalf("deposit state %s after a failed webhook", detail.Deposit.State)
	}
	var mine *Delivery
	for i, wd := range detail.Webhooks {
		if wd.SubscriptionID == dead.ID {
			mine = &detail.Webhooks[i]
		}
	}
	if mine == nil || mine.Status != "failed" || mine.Attempts != 1 || mine.LastError != "HTTP 502" || mine.EventType != "deposit.credited" {
		t.Fatalf("webhooks on the deposit %+v", detail.Webhooks)
	}
	getJSON(t, srv.URL+"/v1/deposits/"+itoa(dep.ID), http.StatusOK, &detail)
	for _, wd := range detail.Webhooks {
		if wd.SubscriptionID == dead.ID {
			t.Errorf("a subscription made after deposit %d got its events: %+v", dep.ID, wd)
		}
	}

	var one deliveryDetail
	getJSON(t, srv.URL+"/v1/webhook-deliveries/"+itoa(mine.ID), http.StatusOK, &one)
	if len(one.AttemptLog) != 1 || one.AttemptLog[0].StatusCode != 502 || one.AttemptLog[0].N != 1 {
		t.Errorf("attempt log %+v", one.AttemptLog)
	}
	var failed struct{ Deliveries []Delivery }
	getJSON(t, srv.URL+"/v1/webhook-deliveries?status=failed&subscription_id="+dead.ID, http.StatusOK, &failed)
	if len(failed.Deliveries) != 1 {
		t.Errorf("failed deliveries %+v", failed)
	}
	getJSON(t, srv.URL+"/v1/webhook-deliveries?status=lost", http.StatusBadRequest, nil)
	getJSON(t, srv.URL+"/v1/webhook-deliveries/999", http.StatusNotFound, nil)
	getJSON(t, srv.URL+"/v1/webhook-deliveries/x", http.StatusBadRequest, nil)

	woken := 0
	s.WakeDispatcher = func() { woken++ }
	var retried Delivery
	postJSON(t, srv.URL+"/v1/webhook-deliveries/"+itoa(mine.ID)+"/retry", ``, http.StatusOK, &retried)
	if retried.Status != "pending" || retried.NextAttemptAt == nil || woken != 1 {
		t.Errorf("retried %+v, woken %d", retried, woken)
	}
	postJSON(t, srv.URL+"/v1/webhook-deliveries/"+itoa(mine.ID)+"/retry", ``, http.StatusConflict, nil)
	getJSON(t, srv.URL+"/v1/webhook-subscriptions/whs_nope", http.StatusNotFound, nil)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
