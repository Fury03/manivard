package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/webhook"
)

type subscriptionRequest struct {
	URL        string   `json:"url"`
	EventTypes []string `json:"event_types"`
}

// Subscription is a webhook subscription as /v1 shows it. Secret is set only in the
// answer to the request that made it.
type Subscription struct {
	ID         string    `json:"id"`
	URL        string    `json:"url"`
	EventTypes []string  `json:"event_types"`
	Disabled   bool      `json:"disabled"`
	Secret     string    `json:"secret,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

func subscriptionOf(s events.Subscription) Subscription {
	types := s.Types
	if types == nil {
		types = []string{}
	}
	return Subscription{ID: s.ID, URL: s.URL, EventTypes: types, Disabled: s.Disabled, CreatedAt: s.CreatedAt}
}

// Delivery is one event's delivery to one subscription.
type Delivery struct {
	ID             int64      `json:"id"`
	EventID        string     `json:"event_id"`
	EventType      string     `json:"event_type"`
	SubscriptionID string     `json:"subscription_id"`
	Status         string     `json:"status"`
	Attempts       int        `json:"attempts"`
	NextAttemptAt  *time.Time `json:"next_attempt_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

func deliveryOf(d events.Delivery) Delivery {
	out := Delivery{ID: d.ID, EventID: d.EventID, EventType: d.EventType, SubscriptionID: d.SubscriptionID,
		Status: d.Status, Attempts: d.Attempts, LastError: d.LastError, DeliveredAt: d.DeliveredAt, CreatedAt: d.CreatedAt}
	if d.Status == events.Pending {
		t := d.NextAttemptAt
		out.NextAttemptAt = &t
	}
	return out
}

type attempt struct {
	N          int       `json:"n"`
	At         time.Time `json:"at"`
	StatusCode int       `json:"status_code,omitempty"`
	Error      string    `json:"error,omitempty"`
	DurationMS int64     `json:"duration_ms"`
}

type deliveryDetail struct {
	Delivery
	AttemptLog []attempt `json:"attempt_log"`
}

// createSubscription is POST /v1/webhook-subscriptions.
func (s *Server) createSubscription(w http.ResponseWriter, r *http.Request) {
	var req subscriptionRequest
	if !readJSON(w, r, &req) {
		return
	}
	sub, err := events.NewSubscription(strings.TrimSpace(req.URL), req.EventTypes, webhook.NewSecret(), time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), events.ErrInvalid.Error()+": "))
		return
	}
	if sub, err = s.Store.CreateSubscription(r.Context(), sub); err != nil {
		s.fail(w, r, "create the webhook subscription", err)
		return
	}
	out := subscriptionOf(sub)
	out.Secret = sub.Secret
	w.Header().Set("Location", "/v1/webhook-subscriptions/"+sub.ID)
	writeJSON(w, http.StatusCreated, out)
}

// listSubscriptions is GET /v1/webhook-subscriptions.
func (s *Server) listSubscriptions(w http.ResponseWriter, r *http.Request) {
	subs, err := s.Store.Subscriptions(r.Context())
	if err != nil {
		s.fail(w, r, "read the webhook subscriptions", err)
		return
	}
	out := []Subscription{}
	for _, sub := range subs {
		out = append(out, subscriptionOf(sub))
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": out})
}

// getSubscription is GET /v1/webhook-subscriptions/{id}.
func (s *Server) getSubscription(w http.ResponseWriter, r *http.Request) {
	sub, err := s.Store.Subscription(r.Context(), r.PathValue("id"))
	if errors.Is(err, events.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no webhook subscription "+r.PathValue("id"))
		return
	}
	if err != nil {
		s.fail(w, r, "read the webhook subscription", err)
		return
	}
	writeJSON(w, http.StatusOK, subscriptionOf(sub))
}

// disableSubscription is DELETE /v1/webhook-subscriptions/{id}. The subscription is
// kept, disabled, so its delivery history stays readable.
func (s *Server) disableSubscription(w http.ResponseWriter, r *http.Request) {
	err := s.Store.DisableSubscription(r.Context(), r.PathValue("id"))
	if errors.Is(err, events.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no webhook subscription "+r.PathValue("id"))
		return
	}
	if err != nil {
		s.fail(w, r, "disable the webhook subscription", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listDeliveries is GET /v1/webhook-deliveries, filtered by subscription_id, event_id,
// deposit_id, intent_id and status.
func (s *Server) listDeliveries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := events.Filter{SubscriptionID: q.Get("subscription_id"), EventID: q.Get("event_id"),
		IntentID: q.Get("intent_id"), Status: q.Get("status")}
	if v := q.Get("deposit_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "deposit_id is a whole number")
			return
		}
		f.DepositID = id
	}
	switch f.Status {
	case "", events.Pending, events.Delivered, events.Failed:
	default:
		writeError(w, http.StatusBadRequest, "status is pending, delivered or failed")
		return
	}
	ds, err := s.Store.Deliveries(r.Context(), f)
	if err != nil {
		s.fail(w, r, "read the webhook deliveries", err)
		return
	}
	out := []Delivery{}
	for _, d := range ds {
		out = append(out, deliveryOf(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": out})
}

func (s *Server) deliveryID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "a delivery id is a whole number")
		return 0, false
	}
	return id, true
}

// getDelivery is GET /v1/webhook-deliveries/{id}: the delivery and every attempt.
func (s *Server) getDelivery(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deliveryID(w, r)
	if !ok {
		return
	}
	ds, err := s.Store.Deliveries(r.Context(), events.Filter{ID: id})
	if err != nil {
		s.fail(w, r, "read the webhook delivery", err)
		return
	}
	if len(ds) == 0 {
		writeError(w, http.StatusNotFound, "there is no webhook delivery "+r.PathValue("id"))
		return
	}
	as, err := s.Store.Attempts(r.Context(), id)
	if err != nil {
		s.fail(w, r, "read the delivery attempts", err)
		return
	}
	out := deliveryDetail{Delivery: deliveryOf(ds[0]), AttemptLog: []attempt{}}
	for _, a := range as {
		out.AttemptLog = append(out.AttemptLog, attempt{N: a.N, At: a.At, StatusCode: a.StatusCode, Error: a.Error, DurationMS: a.Duration.Milliseconds()})
	}
	writeJSON(w, http.StatusOK, out)
}

// retryDelivery is POST /v1/webhook-deliveries/{id}/retry: a failed delivery is sent
// once more, now.
func (s *Server) retryDelivery(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deliveryID(w, r)
	if !ok {
		return
	}
	d, err := s.Store.Retry(r.Context(), id, time.Now())
	switch {
	case errors.Is(err, events.ErrNotFound):
		writeError(w, http.StatusNotFound, "there is no webhook delivery "+r.PathValue("id"))
		return
	case errors.Is(err, events.ErrConflict):
		writeError(w, http.StatusConflict, strings.TrimPrefix(err.Error(), events.ErrConflict.Error()+": "))
		return
	case err != nil:
		s.fail(w, r, "retry the webhook delivery", err)
		return
	}
	if s.WakeDispatcher != nil {
		s.WakeDispatcher()
	}
	writeJSON(w, http.StatusOK, deliveryOf(d))
}
