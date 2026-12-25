package ledger

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Fury03/manivard/internal/events"
)

var _ events.Store = (*Memory)(nil)

type memDelivery struct {
	events.Delivery
	seq   int // index+1 of the event in the outbox
	lease time.Time
}

type webhookState struct {
	subs       []events.Subscription
	fanned     int // events[:fanned] have been fanned out (the memory outbox is written in order)
	deliveries []*memDelivery
	byPair     map[[2]string]bool
	attempts   []events.Attempt
}

// CreateSubscription implements events.Store.
func (m *Memory) CreateSubscription(ctx context.Context, s events.Subscription) (events.Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.AfterSeq = int64(len(m.events))
	s.Disabled = false
	m.wh.subs = append(m.wh.subs, s)
	return s, ctx.Err()
}

// Subscriptions implements events.Store.
func (m *Memory) Subscriptions(ctx context.Context) ([]events.Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.wh.subs), ctx.Err()
}

// Subscription implements events.Store.
func (m *Memory) Subscription(ctx context.Context, id string) (events.Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.wh.subs {
		if s.ID == id {
			return s, ctx.Err()
		}
	}
	return events.Subscription{}, events.ErrNotFound
}

// DisableSubscription implements events.Store.
func (m *Memory) DisableSubscription(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.wh.subs {
		if m.wh.subs[i].ID == id {
			m.wh.subs[i].Disabled = true
			return ctx.Err()
		}
	}
	return events.ErrNotFound
}

// FanOut implements events.Store.
func (m *Memory) FanOut(ctx context.Context, now time.Time, limit int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.wh.byPair == nil {
		m.wh.byPair = map[[2]string]bool{}
	}
	now = now.UTC().Truncate(time.Microsecond)
	n := 0
	for m.wh.fanned < len(m.events) && n < limit {
		seq := m.wh.fanned + 1
		ev := m.events[m.wh.fanned]
		for _, s := range m.wh.subs {
			if int64(seq) <= s.AfterSeq || !s.Wants(ev) || m.wh.byPair[[2]string{ev.ID, s.ID}] {
				continue
			}
			m.wh.byPair[[2]string{ev.ID, s.ID}] = true
			m.wh.deliveries = append(m.wh.deliveries, &memDelivery{seq: seq, Delivery: events.Delivery{
				ID: int64(len(m.wh.deliveries) + 1), EventID: ev.ID, EventType: ev.Type, SubscriptionID: s.ID,
				Status: events.Pending, NextAttemptAt: now, CreatedAt: now}})
		}
		m.wh.fanned++
		n++
	}
	return n, ctx.Err()
}

func (m *Memory) job(d *memDelivery) events.Job {
	j := events.Job{Delivery: d.Delivery, Event: m.events[d.seq-1]}
	for _, s := range m.wh.subs {
		if s.ID == d.SubscriptionID {
			j.Subscription = s
		}
	}
	return j
}

// Claim implements events.Store.
func (m *Memory) Claim(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]events.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var due []*memDelivery
	for _, d := range m.wh.deliveries {
		if d.Status == events.Pending && !d.NextAttemptAt.After(now) && !d.lease.After(now) && m.subscriptionEnabled(d.SubscriptionID) {
			due = append(due, d)
		}
	}
	slices.SortStableFunc(due, func(a, b *memDelivery) int { return a.NextAttemptAt.Compare(b.NextAttemptAt) })
	var jobs []events.Job
	for _, d := range due[:min(limit, len(due))] {
		d.lease = now.Add(lease)
		jobs = append(jobs, m.job(d))
	}
	return jobs, ctx.Err()
}

func (m *Memory) delivery(id int64) (*memDelivery, error) {
	if id < 1 || int(id) > len(m.wh.deliveries) {
		return nil, events.ErrNotFound
	}
	return m.wh.deliveries[id-1], nil
}

// Finish implements events.Store.
func (m *Memory) Finish(ctx context.Context, a events.Attempt, o events.Outcome) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	d, err := m.delivery(a.DeliveryID)
	if err != nil {
		return err
	}
	a.At = a.At.UTC().Truncate(time.Microsecond)
	m.wh.attempts = append(m.wh.attempts, a)
	if d.Status != events.Pending {
		return nil
	}
	d.Attempts++
	d.lease = time.Time{}
	end := a.At.Add(a.Duration)
	switch {
	case o.Delivered:
		d.Status, d.LastError, d.DeliveredAt = events.Delivered, "", &end
	case !o.NextAttemptAt.IsZero():
		d.LastError, d.NextAttemptAt = attemptError(a), o.NextAttemptAt.UTC().Truncate(time.Microsecond)
	default:
		d.Status, d.LastError = events.Failed, attemptError(a)
		j := m.job(d)
		if j.Event.Type == events.EventDeliveryFailed {
			return nil // see the Postgres store: a failure notice is not reported again
		}
		t := events.FailedTask(j, a)
		t.ID, t.CreatedAt = int64(len(m.tasks)+1), end
		m.tasks = append(m.tasks, t)
		m.events = append(m.events, events.FailedEvent(j, a, end))
	}
	return nil
}

// Retry implements events.Store.
func (m *Memory) Retry(ctx context.Context, id int64, now time.Time) (events.Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.delivery(id)
	if err != nil {
		return events.Delivery{}, err
	}
	if d.Status != events.Failed {
		return events.Delivery{}, fmt.Errorf("%w: delivery %d is %s, only a failed delivery can be retried", events.ErrConflict, id, d.Status)
	}
	d.Status, d.NextAttemptAt, d.lease = events.Pending, now.UTC().Truncate(time.Microsecond), time.Time{}
	return d.Delivery, ctx.Err()
}

// Deliveries implements events.Store.
func (m *Memory) Deliveries(ctx context.Context, f events.Filter) ([]events.Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []events.Delivery
	for _, d := range m.wh.deliveries {
		ev := m.events[d.seq-1]
		if (f.ID != 0 && d.ID != f.ID) || (f.DepositID != 0 && ev.DepositID != f.DepositID) || (f.IntentID != "" && ev.IntentID != f.IntentID) ||
			(f.SubscriptionID != "" && d.SubscriptionID != f.SubscriptionID) || (f.EventID != "" && d.EventID != f.EventID) ||
			(f.Status != "" && d.Status != f.Status) || (f.Type != "" && ev.Type != f.Type) {
			continue
		}
		out = append(out, d.Delivery)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 500
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, ctx.Err()
}

// Attempts implements events.Store.
func (m *Memory) Attempts(ctx context.Context, deliveryID int64) ([]events.Attempt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []events.Attempt
	for _, a := range m.wh.attempts {
		if a.DeliveryID == deliveryID {
			out = append(out, a)
		}
	}
	return out, ctx.Err()
}

func (m *Memory) subscriptionEnabled(id string) bool {
	for _, s := range m.wh.subs {
		if s.ID == id {
			return !s.Disabled
		}
	}
	return false
}
