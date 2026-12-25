// Package events delivers the outbox as signed webhooks.
//
// Every state change writes its events to the outbox in the same transaction
// (internal/ledger). The dispatcher here fans each event out to the subscriptions that
// want it, one delivery per (event, subscription), and sends them. A delivery is claimed
// with a lease: if the dispatcher dies mid-request, the lease runs out and the same
// event, with the same id and body, is sent again, so receivers see at-least-once
// delivery and de-duplicate on the event id. Every attempt is recorded. After
// MaxAttempts failures the delivery is marked failed and, in the same transaction, a
// reconciliation task and a webhook.delivery_failed event are written. Nothing here
// changes a deposit: a webhook failure never reverses a credit.
package events

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

// EventDeliveryFailed is written when a delivery gives up. It is not sent to the
// subscription whose delivery failed.
const EventDeliveryFailed = "webhook.delivery_failed"

// TaskDeliveryFailed is the reconciliation task a failed delivery opens.
const TaskDeliveryFailed = "webhook_delivery_failed"

// Types lists the event types a subscription can ask for.
var Types = []string{
	lifecycle.EventDetected, lifecycle.EventAttributed, lifecycle.EventVerificationStarted,
	lifecycle.EventVerified, lifecycle.EventHeld, lifecycle.EventQuarantined, lifecycle.EventCredited,
	lifecycle.EventRefunded, lifecycle.EventReconciliationRequired, lifecycle.EventIntentPaid,
	lifecycle.EventIntentExpired, lifecycle.EventSwept, EventDeliveryFailed,
}

// Delivery statuses.
const (
	Pending   = "pending"
	Delivered = "delivered"
	Failed    = "failed"
)

// Errors.
var (
	ErrInvalid  = errors.New("invalid")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Subscription is a receiver of webhooks.
type Subscription struct {
	ID  string
	URL string
	// Secret signs every request; it is shown once, when the subscription is made.
	Secret string
	// Types are the event types it receives; empty means all.
	Types     []string
	Disabled  bool
	CreatedAt time.Time
	// AfterSeq is the outbox position when it was made: it receives only later events.
	AfterSeq int64
}

// Wants reports whether s receives ev.
func (s Subscription) Wants(ev lifecycle.Event) bool {
	if s.Disabled {
		return false
	}
	if ev.Type == EventDeliveryFailed {
		var d struct {
			SubscriptionID string `json:"subscription_id"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.SubscriptionID == s.ID {
			return false
		}
	}
	return len(s.Types) == 0 || slices.Contains(s.Types, ev.Type)
}

// NewSubscription validates a request for a subscription.
func NewSubscription(rawURL string, types []string, secret string, now time.Time) (Subscription, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return Subscription{}, fmt.Errorf("%w: url must be an absolute http or https URL without credentials", ErrInvalid)
	}
	if len(rawURL) > 2048 {
		return Subscription{}, fmt.Errorf("%w: url is longer than 2048 characters", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, t := range types {
		if !slices.Contains(Types, t) {
			return Subscription{}, fmt.Errorf("%w: unknown event type %q; known: %s", ErrInvalid, t, strings.Join(Types, ", "))
		}
		if seen[t] {
			return Subscription{}, fmt.Errorf("%w: event type %q listed twice", ErrInvalid, t)
		}
		seen[t] = true
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return Subscription{ID: "whs_" + hex.EncodeToString(b), URL: rawURL, Secret: secret, Types: types,
		CreatedAt: now.UTC().Truncate(time.Microsecond)}, nil
}

// Delivery is one event on its way to one subscription.
type Delivery struct {
	ID             int64
	EventID        string
	EventType      string
	SubscriptionID string
	Status         string
	Attempts       int
	NextAttemptAt  time.Time
	LastError      string
	DeliveredAt    *time.Time
	CreatedAt      time.Time
}

// Attempt is one try at a delivery.
type Attempt struct {
	DeliveryID int64
	N          int
	At         time.Time
	StatusCode int // 0 when no response came back
	Error      string
	Duration   time.Duration
}

// Job is a claimed delivery with what is needed to send it.
type Job struct {
	Delivery     Delivery
	Event        lifecycle.Event
	Subscription Subscription
}

// Outcome is how an attempt ended.
type Outcome struct {
	Delivered bool
	// NextAttemptAt is when to try again; zero with Delivered false means give up.
	NextAttemptAt time.Time
}

// Filter selects deliveries. Zero fields match everything.
type Filter struct {
	ID             int64
	DepositID      int64
	IntentID       string
	SubscriptionID string
	EventID        string
	Status         string
	// Type keeps only deliveries of events of this type.
	Type string
	// Limit is the most deliveries returned, oldest first. Zero means 500; a caller that must see every
	// delivery (the reconciler) asks for more.
	Limit int
}

// Store keeps subscriptions and deliveries next to the outbox.
type Store interface {
	// CreateSubscription stores s, setting AfterSeq to the current end of the outbox.
	CreateSubscription(ctx context.Context, s Subscription) (Subscription, error)
	Subscriptions(ctx context.Context) ([]Subscription, error)
	Subscription(ctx context.Context, id string) (Subscription, error)
	DisableSubscription(ctx context.Context, id string) error
	// FanOut creates the pending deliveries for up to limit outbox events not fanned out
	// yet, and returns how many events it handled. It is idempotent.
	FanOut(ctx context.Context, now time.Time, limit int) (int, error)
	// Claim leases up to limit pending deliveries due at now, until now+lease.
	Claim(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Job, error)
	// Finish records an attempt and its outcome. Giving up marks the delivery failed and
	// writes a reconciliation task and a webhook.delivery_failed event, all at once.
	// Finishing a delivery that is no longer pending records the attempt only.
	Finish(ctx context.Context, a Attempt, o Outcome) error
	// Retry makes a failed delivery pending again, due at now.
	Retry(ctx context.Context, id int64, now time.Time) (Delivery, error)
	Deliveries(ctx context.Context, f Filter) ([]Delivery, error)
	Attempts(ctx context.Context, deliveryID int64) ([]Attempt, error)
}

// Body is the JSON a webhook request carries.
type Body struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	CreatedAt time.Time       `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

// Payload returns the request body for ev. It depends only on ev, so a redelivery
// sends the same bytes.
func Payload(ev lifecycle.Event) []byte {
	b, _ := json.Marshal(Body{ID: ev.ID, Type: ev.Type, CreatedAt: ev.CreatedAt.UTC(), Data: ev.Data})
	return b
}

// FailedEvent builds the webhook.delivery_failed event for a delivery that gave up.
func FailedEvent(j Job, a Attempt, at time.Time) lifecycle.Event {
	data, _ := json.Marshal(map[string]any{
		"delivery_id": j.Delivery.ID, "subscription_id": j.Subscription.ID, "url": j.Subscription.URL,
		"event_id": j.Event.ID, "event_type": j.Event.Type, "attempts": a.N, "last_error": a.Error,
		"last_status": a.StatusCode, "deposit_id": j.Event.DepositID, "intent_id": j.Event.IntentID,
	})
	return lifecycle.Event{ID: lifecycle.NewEventID(), Type: EventDeliveryFailed, DepositID: j.Event.DepositID,
		IntentID: j.Event.IntentID, Data: data, CreatedAt: at}
}

// FailedTask builds the reconciliation task for a delivery that gave up.
func FailedTask(j Job, a Attempt) lifecycle.Task {
	return lifecycle.Task{Type: TaskDeliveryFailed, DepositID: j.Event.DepositID, IntentID: j.Event.IntentID,
		Detail: fmt.Sprintf("delivery %d of %s %s to %s failed %d times; last: %s",
			j.Delivery.ID, j.Event.Type, j.Event.ID, j.Subscription.URL, a.N, a.describe())}
}

func (a Attempt) describe() string {
	if a.Error != "" {
		return a.Error
	}
	return fmt.Sprintf("HTTP %d", a.StatusCode)
}
