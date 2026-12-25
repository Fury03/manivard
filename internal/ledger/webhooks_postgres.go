package ledger

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
)

var _ events.Store = (*Postgres)(nil)

const subscriptionColumns = `id, url, secret, event_types, disabled, after_seq, created_at`

func scanSubscription(row pgx.Row) (events.Subscription, error) {
	var s events.Subscription
	err := row.Scan(&s.ID, &s.URL, &s.Secret, &s.Types, &s.Disabled, &s.AfterSeq, &s.CreatedAt)
	if len(s.Types) == 0 {
		s.Types = nil
	}
	return s, err
}

// CreateSubscription implements events.Store.
func (p *Postgres) CreateSubscription(ctx context.Context, s events.Subscription) (events.Subscription, error) {
	types := s.Types
	if types == nil {
		types = []string{}
	}
	row := p.pool.QueryRow(ctx, `INSERT INTO webhook_subscriptions (id, url, secret, event_types, disabled, after_seq, created_at)
		VALUES ($1, $2, $3, $4, false, (SELECT coalesce(max(seq), 0) FROM outbox_events), $5)
		RETURNING `+subscriptionColumns, s.ID, s.URL, s.Secret, types, s.CreatedAt)
	return scanSubscription(row)
}

// Subscriptions implements events.Store.
func (p *Postgres) Subscriptions(ctx context.Context) ([]events.Subscription, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+subscriptionColumns+` FROM webhook_subscriptions ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []events.Subscription
	for rows.Next() {
		s, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Subscription implements events.Store.
func (p *Postgres) Subscription(ctx context.Context, id string) (events.Subscription, error) {
	s, err := scanSubscription(p.pool.QueryRow(ctx, `SELECT `+subscriptionColumns+` FROM webhook_subscriptions WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, events.ErrNotFound
	}
	return s, err
}

// DisableSubscription implements events.Store. Its pending deliveries are left as they
// are; it receives no new ones.
func (p *Postgres) DisableSubscription(ctx context.Context, id string) error {
	tag, err := p.pool.Exec(ctx, `UPDATE webhook_subscriptions SET disabled = true WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return events.ErrNotFound
	}
	return err
}

// FanOut implements events.Store.
func (p *Postgres) FanOut(ctx context.Context, now time.Time, limit int) (int, error) {
	now = now.UTC().Truncate(time.Microsecond)
	n := 0
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		n = 0
		rows, err := tx.Query(ctx, `SELECT e.seq, e.id, e.type, coalesce(e.deposit_id, 0), coalesce(e.intent_id, ''), e.data, e.created_at
			FROM outbox_events e
			WHERE NOT EXISTS (SELECT 1 FROM outbox_fanned_out f WHERE f.event_id = e.id)
			ORDER BY e.seq LIMIT $1`, limit)
		if err != nil {
			return err
		}
		type seqEvent struct {
			seq int64
			ev  lifecycle.Event
		}
		var evs []seqEvent
		for rows.Next() {
			var se seqEvent
			if err := rows.Scan(&se.seq, &se.ev.ID, &se.ev.Type, &se.ev.DepositID, &se.ev.IntentID, &se.ev.Data, &se.ev.CreatedAt); err != nil {
				rows.Close()
				return err
			}
			evs = append(evs, se)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(evs) == 0 {
			return nil
		}
		subs, err := queryAll(ctx, tx, `SELECT `+subscriptionColumns+` FROM webhook_subscriptions WHERE NOT disabled`, scanSubscription)
		if err != nil {
			return err
		}
		for _, se := range evs {
			for _, s := range subs {
				if se.seq <= s.AfterSeq || !s.Wants(se.ev) {
					continue
				}
				if _, err := tx.Exec(ctx, `INSERT INTO webhook_deliveries (event_id, subscription_id, next_attempt_at, created_at)
					VALUES ($1, $2, $3, $3) ON CONFLICT (event_id, subscription_id) DO NOTHING`, se.ev.ID, s.ID, now); err != nil {
					return fmt.Errorf("create delivery: %w", err)
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outbox_fanned_out (event_id, at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, se.ev.ID, now); err != nil {
				return err
			}
		}
		n = len(evs)
		return nil
	})
	return n, err
}

func queryAll[T any](ctx context.Context, tx pgx.Tx, sql string, scan func(pgx.Row) (T, error), args ...any) ([]T, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const deliveryColumns = `d.id, d.event_id, e.type, d.subscription_id, d.status, d.attempts, d.next_attempt_at, d.last_error, d.delivered_at, d.created_at`

func scanDelivery(row pgx.Row) (events.Delivery, error) {
	var d events.Delivery
	err := row.Scan(&d.ID, &d.EventID, &d.EventType, &d.SubscriptionID, &d.Status, &d.Attempts, &d.NextAttemptAt, &d.LastError, &d.DeliveredAt, &d.CreatedAt)
	return d, err
}

// job loads a delivery with its event and subscription; lock takes the delivery row.
func job(ctx context.Context, tx pgx.Tx, id int64, lock bool) (events.Job, error) {
	q := `SELECT ` + deliveryColumns + `, coalesce(e.deposit_id, 0), coalesce(e.intent_id, ''), e.data, e.created_at,
		s.id, s.url, s.secret, s.event_types, s.disabled, s.after_seq, s.created_at
		FROM webhook_deliveries d JOIN outbox_events e ON e.id = d.event_id JOIN webhook_subscriptions s ON s.id = d.subscription_id
		WHERE d.id = $1`
	if lock {
		q += ` FOR UPDATE OF d`
	}
	var j events.Job
	d := &j.Delivery
	err := tx.QueryRow(ctx, q, id).Scan(&d.ID, &d.EventID, &d.EventType, &d.SubscriptionID, &d.Status, &d.Attempts, &d.NextAttemptAt,
		&d.LastError, &d.DeliveredAt, &d.CreatedAt, &j.Event.DepositID, &j.Event.IntentID, &j.Event.Data, &j.Event.CreatedAt,
		&j.Subscription.ID, &j.Subscription.URL, &j.Subscription.Secret, &j.Subscription.Types, &j.Subscription.Disabled,
		&j.Subscription.AfterSeq, &j.Subscription.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, events.ErrNotFound
	}
	j.Event.ID, j.Event.Type = d.EventID, d.EventType
	return j, err
}

// Claim implements events.Store.
func (p *Postgres) Claim(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]events.Job, error) {
	now = now.UTC().Truncate(time.Microsecond)
	var jobs []events.Job
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		jobs = nil
		rows, err := tx.Query(ctx, `UPDATE webhook_deliveries SET lease_until = $2
			WHERE id IN (SELECT id FROM webhook_deliveries
				WHERE status = 'pending' AND subscription_id IN (SELECT id FROM webhook_subscriptions WHERE NOT disabled) AND next_attempt_at <= $1 AND (lease_until IS NULL OR lease_until <= $1)
				ORDER BY next_attempt_at, id LIMIT $3 FOR UPDATE SKIP LOCKED)
			RETURNING id`, now, now.Add(lease), limit)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			j, err := job(ctx, tx, id, false)
			if err != nil {
				return err
			}
			jobs = append(jobs, j)
		}
		return nil
	})
	return jobs, err
}

// Finish implements events.Store.
func (p *Postgres) Finish(ctx context.Context, a events.Attempt, o events.Outcome) error {
	at := a.At.UTC().Truncate(time.Microsecond)
	return p.inTx(ctx, func(tx pgx.Tx) error {
		j, err := job(ctx, tx, a.DeliveryID, true)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO webhook_attempts (delivery_id, n, at, status_code, error, duration_us) VALUES ($1, $2, $3, $4, $5, $6)`,
			a.DeliveryID, a.N, at, a.StatusCode, a.Error, a.Duration.Microseconds()); err != nil {
			return fmt.Errorf("record attempt: %w", err)
		}
		if j.Delivery.Status != events.Pending {
			return nil // another dispatcher finished it while this one's lease ran out
		}
		lastErr := attemptError(a)
		switch {
		case o.Delivered:
			_, err = tx.Exec(ctx, `UPDATE webhook_deliveries SET status = 'delivered', attempts = attempts + 1, lease_until = NULL,
				last_error = '', delivered_at = $2 WHERE id = $1`, a.DeliveryID, at.Add(a.Duration))
		case !o.NextAttemptAt.IsZero():
			_, err = tx.Exec(ctx, `UPDATE webhook_deliveries SET attempts = attempts + 1, lease_until = NULL, last_error = $2,
				next_attempt_at = $3 WHERE id = $1`, a.DeliveryID, lastErr, o.NextAttemptAt.UTC().Truncate(time.Microsecond))
		default:
			if _, err = tx.Exec(ctx, `UPDATE webhook_deliveries SET status = 'failed', attempts = attempts + 1, lease_until = NULL,
				last_error = $2 WHERE id = $1`, a.DeliveryID, lastErr); err != nil {
				return err
			}
			end := at.Add(a.Duration)
			if j.Event.Type == events.EventDeliveryFailed {
				// A failure notice that cannot be delivered is not reported again: that would
				// make every failing endpoint generate failure notices without end.
				return nil
			}
			t := events.FailedTask(j, a)
			var dep *int64
			if t.DepositID != 0 {
				dep = &t.DepositID
			}
			if _, err = tx.Exec(ctx, `INSERT INTO reconciliation_tasks (type, deposit_id, intent_id, detail, created_at) VALUES ($1, $2, $3, $4, $5)`,
				t.Type, dep, nullable(t.IntentID), t.Detail, end); err != nil {
				return fmt.Errorf("open task: %w", err)
			}
			err = insertEvent(ctx, tx, events.FailedEvent(j, a, end))
		}
		return err
	})
}

func attemptError(a events.Attempt) string {
	if a.Error != "" {
		return a.Error
	}
	return fmt.Sprintf("HTTP %d", a.StatusCode)
}

// Retry implements events.Store.
func (p *Postgres) Retry(ctx context.Context, id int64, now time.Time) (events.Delivery, error) {
	var d events.Delivery
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		j, err := job(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if j.Delivery.Status != events.Failed {
			return fmt.Errorf("%w: delivery %d is %s, only a failed delivery can be retried", events.ErrConflict, id, j.Delivery.Status)
		}
		if _, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET status = 'pending', next_attempt_at = $2, lease_until = NULL WHERE id = $1`,
			id, now.UTC().Truncate(time.Microsecond)); err != nil {
			return err
		}
		j, err = job(ctx, tx, id, false)
		d = j.Delivery
		return err
	})
	return d, err
}

// Deliveries implements events.Store.
func (p *Postgres) Deliveries(ctx context.Context, f events.Filter) ([]events.Delivery, error) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.ID != 0 {
		add("d.id = $%d", f.ID)
	}
	if f.DepositID != 0 {
		add("e.deposit_id = $%d", f.DepositID)
	}
	if f.IntentID != "" {
		add("e.intent_id = $%d", f.IntentID)
	}
	if f.SubscriptionID != "" {
		add("d.subscription_id = $%d", f.SubscriptionID)
	}
	if f.EventID != "" {
		add("d.event_id = $%d", f.EventID)
	}
	if f.Status != "" {
		add("d.status = $%d", f.Status)
	}
	if f.Type != "" {
		add("e.type = $%d", f.Type)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 500
	}
	q := `SELECT ` + deliveryColumns + ` FROM webhook_deliveries d JOIN outbox_events e ON e.id = d.event_id`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += fmt.Sprintf(` ORDER BY d.id LIMIT %d`, limit)
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []events.Delivery
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Attempts implements events.Store.
func (p *Postgres) Attempts(ctx context.Context, deliveryID int64) ([]events.Attempt, error) {
	rows, err := p.pool.Query(ctx, `SELECT delivery_id, n, at, status_code, error, duration_us FROM webhook_attempts
		WHERE delivery_id = $1 ORDER BY id`, deliveryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []events.Attempt
	for rows.Next() {
		var a events.Attempt
		var us int64
		if err := rows.Scan(&a.DeliveryID, &a.N, &a.At, &a.StatusCode, &a.Error, &us); err != nil {
			return nil, err
		}
		a.Duration = time.Duration(us) * time.Microsecond
		out = append(out, a)
	}
	return out, rows.Err()
}
