// Package reconciliation looks for what went wrong after the fact. Each pass compares
// what the ledger recorded with what should follow from it, opens a typed task for every
// mismatch, re-drives only through paths that are safe to repeat, and closes the task
// once the mismatch is gone.
//
// Two mismatches are covered:
//
//	verified_not_credited   a deposit Umbra cleared that has not been credited (it sits
//	                        in verified, credit_pending or credit_failed past StuckAfter).
//	                        Re-drive: the lifecycle's own credit step, which is
//	                        idempotent on the deposit's state and the ledger's unique key.
//	credited_not_delivered  a credited deposit whose deposit.credited event did not reach
//	                        a subscriber that asked for it (the delivery failed, or was
//	                        never made). Re-drive: retry the failed delivery with the
//	                        same event id, so a receiver that already has it ignores it.
//
// Reconciliation never changes a balance itself: a credit happens only through the
// lifecycle, and a webhook failure never reverses one.
package reconciliation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/ledger"
)

// Reconciler runs passes. Zero timings take the defaults.
type Reconciler struct {
	Store   ledger.Store
	Machine *lifecycle.Machine
	Log     *slog.Logger
	// StuckAfter is how long a deposit may sit between verification and credit before
	// it counts as a mismatch. Default 2 minutes.
	StuckAfter time.Duration
	// RedriveAfter is the least time between two re-drives of the same failed delivery.
	// Default 10 minutes.
	RedriveAfter time.Duration
	// Interval is how often Run makes a pass. Default 30 seconds.
	Interval time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	// Chain, if set, is asked what the deposit contract holds, for chain_balance_mismatch.
	Chain Chain

	lastRedrive map[int64]time.Time
	seen        map[string]chainSighting
}

// Report says what one pass found and did.
type Report struct {
	At time.Time `json:"at"`
	// Checked counts what the pass looked at.
	CheckedDeposits int `json:"checked_deposits"`
	Opened          int `json:"opened"`
	Redriven        int `json:"redriven"`
	Closed          int `json:"closed"`
	// Open is how many tasks of the two types are open after the pass.
	Open int `json:"open"`
}

func (r *Reconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Reconciler) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// Run makes a pass every Interval until ctx ends.
func (r *Reconciler) Run(ctx context.Context) {
	t := time.NewTicker(orDefault(r.Interval, 30*time.Second))
	defer t.Stop()
	for {
		if rep, err := r.Pass(ctx); err != nil {
			r.log().Error("reconciliation pass", "err", err)
		} else if rep.Opened+rep.Closed+rep.Redriven > 0 {
			r.log().Info("reconciliation pass", "opened", rep.Opened, "redriven", rep.Redriven, "closed", rep.Closed, "open", rep.Open)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass makes one pass over both checks.
func (r *Reconciler) Pass(ctx context.Context) (Report, error) {
	rep := Report{At: r.now().UTC()}
	var errs []error
	for _, check := range []func(context.Context, *Report) error{r.verifiedNotCredited, r.creditedNotDelivered, r.closeDeliveredFailures, r.chainBalance} {
		if err := check(ctx, &rep); err != nil {
			errs = append(errs, err)
		}
	}
	tasks, err := r.Store.Tasks(ctx)
	if err != nil {
		return rep, errors.Join(append(errs, err)...)
	}
	for _, t := range tasks {
		if t.Status == lifecycle.TaskOpen && (t.Type == lifecycle.TaskVerifiedNotCredited || t.Type == lifecycle.TaskCreditedNotDelivered || t.Type == lifecycle.TaskChainBalanceMismatch) {
			rep.Open++
		}
	}
	return rep, errors.Join(errs...)
}

// settle opens a task for each key in bad and closes the open tasks of typ that are not
// in it any more.
func (r *Reconciler) settle(ctx context.Context, typ string, bad map[int64]string, rep *Report, resolution string) error {
	for id, detail := range bad {
		_, created, err := r.Store.OpenTask(ctx, lifecycle.Task{Type: typ, DepositID: id, Detail: detail, CreatedAt: r.now().UTC()})
		if err != nil {
			return err
		}
		if created {
			rep.Opened++
		}
	}
	tasks, err := r.Store.Tasks(ctx)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if t.Type != typ || t.Status != lifecycle.TaskOpen {
			continue
		}
		if _, still := bad[t.DepositID]; still {
			continue
		}
		if err := r.Store.CloseTask(ctx, t.ID, resolution, r.now()); err != nil {
			return err
		}
		rep.Closed++
	}
	return nil
}

// verifiedNotCredited finds deposits Umbra cleared that were never credited, re-drives
// them through the lifecycle, and records what is still wrong.
func (r *Reconciler) verifiedNotCredited(ctx context.Context, rep *Report) error {
	open, err := r.Store.DepositsIn(ctx, lifecycle.Verified, lifecycle.CreditPending, lifecycle.CreditFailed)
	if err != nil {
		return fmt.Errorf("list deposits awaiting credit: %w", err)
	}
	stuck := orDefault(r.StuckAfter, 2*time.Minute)
	bad := map[int64]string{}
	var errs []error
	for _, d := range open {
		rep.CheckedDeposits++
		trs, err := r.Store.Transitions(ctx, d.ID)
		if err != nil || len(trs) == 0 {
			errs = append(errs, fmt.Errorf("deposit %d: read its history: %v", d.ID, err))
			continue
		}
		since := trs[len(trs)-1].At
		if r.now().Sub(since) < stuck {
			continue
		}
		var got lifecycle.Deposit
		if d.State == lifecycle.CreditFailed {
			got, err = r.Machine.RetryCredit(ctx, d.ID)
		} else {
			got, err = r.Machine.Process(ctx, d.ID)
		}
		rep.Redriven++
		if err == nil && got.State == lifecycle.Credited {
			// Open it first so the history shows what was found and how it was settled.
			if _, _, oerr := r.Store.OpenTask(ctx, lifecycle.Task{Type: lifecycle.TaskVerifiedNotCredited, DepositID: d.ID, CreatedAt: r.now().UTC(),
				Detail: fmt.Sprintf("deposit %d was %s since %s and had not been credited", d.ID, d.State, since.UTC().Format(time.RFC3339))}); oerr != nil {
				errs = append(errs, oerr)
			} else {
				rep.Opened++
			}
			continue
		}
		why := "the credit did not complete"
		if err != nil {
			why = err.Error()
		}
		bad[d.ID] = fmt.Sprintf("deposit %d has been %s since %s and is not credited: %s", d.ID, d.State, since.UTC().Format(time.RFC3339), why)
	}
	if err := r.settle(ctx, lifecycle.TaskVerifiedNotCredited, bad, rep, "credited by re-driving the credit through the lifecycle"); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// creditedNotDelivered finds credited deposits whose deposit.credited event did not
// reach a subscriber that wanted it.
func (r *Reconciler) creditedNotDelivered(ctx context.Context, rep *Report) error {
	credited, err := r.Store.DepositsIn(ctx, lifecycle.Credited)
	if err != nil {
		return fmt.Errorf("list credited deposits: %w", err)
	}
	subs, err := r.Store.Subscriptions(ctx)
	if err != nil {
		return err
	}
	evs, err := r.Store.Events(ctx)
	if err != nil {
		return err
	}
	// Every credited event's delivery, not just the first page: with the default page, a database with more than
	// 500 deliveries made recent credits look as if they had never been queued.
	dels, err := r.Store.Deliveries(ctx, events.Filter{Type: lifecycle.EventCredited, Limit: 1_000_000})
	if err != nil {
		return err
	}
	creditedEvent := map[int64]lifecycle.Event{}
	for _, ev := range evs {
		if ev.Type == lifecycle.EventCredited {
			creditedEvent[ev.DepositID] = ev
		}
	}
	type pair struct{ event, sub string }
	byPair := map[pair]events.Delivery{}
	for _, d := range dels {
		byPair[pair{d.EventID, d.SubscriptionID}] = d
	}
	stuck := orDefault(r.StuckAfter, 2*time.Minute)
	redrive := orDefault(r.RedriveAfter, 10*time.Minute)
	if r.lastRedrive == nil {
		r.lastRedrive = map[int64]time.Time{}
	}
	tasks, err := r.Store.Tasks(ctx)
	if err != nil {
		return err
	}
	hasTask := map[int64]bool{}
	for _, t := range tasks {
		if t.Type == lifecycle.TaskCreditedNotDelivered && t.Status == lifecycle.TaskOpen {
			hasTask[t.DepositID] = true
		}
	}
	bad := map[int64]string{}
	var errs []error
	for _, d := range credited {
		rep.CheckedDeposits++
		ev, ok := creditedEvent[d.ID]
		if !ok {
			continue // credited before events existed (opening entries)
		}
		for _, s := range subs {
			if !s.Wants(ev) || !s.CreatedAt.Before(ev.CreatedAt) {
				continue
			}
			del, made := byPair[pair{ev.ID, s.ID}]
			switch {
			case made && del.Status == events.Delivered:
			case made && del.Status == events.Pending:
				// The dispatcher is on it; it is a mismatch only if it has waited too long.
				// A delivery that already failed once and is queued again keeps its task open
				// until it is delivered.
				if hasTask[d.ID] {
					bad[d.ID] = fmt.Sprintf("the %s event %s is queued again for %s after %d attempts; waiting for it to be delivered", ev.Type, ev.ID, s.URL, del.Attempts)
				} else if r.now().Sub(del.CreatedAt) > 24*time.Hour {
					bad[d.ID] = fmt.Sprintf("the %s event %s has been waiting for endpoint %s since %s", ev.Type, ev.ID, s.URL, del.CreatedAt.UTC().Format(time.RFC3339))
				}
			case made: // failed
				bad[d.ID] = fmt.Sprintf("the %s event %s failed to reach %s after %d attempts: %s", ev.Type, ev.ID, s.URL, del.Attempts, del.LastError)
				if last, seen := r.lastRedrive[del.ID]; !seen || r.now().Sub(last) >= redrive {
					if _, err := r.Store.Retry(ctx, del.ID, r.now()); err != nil && !errors.Is(err, events.ErrConflict) {
						errs = append(errs, fmt.Errorf("retry delivery %d: %w", del.ID, err))
					} else if err == nil {
						r.lastRedrive[del.ID] = r.now()
						rep.Redriven++
					}
				}
			default:
				if r.now().Sub(ev.CreatedAt) > stuck {
					bad[d.ID] = fmt.Sprintf("the %s event %s was never queued for %s; a person has to look at it", ev.Type, ev.ID, s.URL)
				}
			}
		}
	}
	if err := r.settle(ctx, lifecycle.TaskCreditedNotDelivered, bad, rep, "the event reached every endpoint that asked for it"); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// closeDeliveredFailures follows the tasks a given-up delivery opened: it re-drives the
// delivery (the same bounded way as a credited event) and closes the task once it is delivered.
func (r *Reconciler) closeDeliveredFailures(ctx context.Context, rep *Report) error {
	tasks, err := r.Store.Tasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range tasks {
		if t.Type != events.TaskDeliveryFailed || t.Status != lifecycle.TaskOpen {
			continue
		}
		var id int64
		if _, err := fmt.Sscanf(t.Detail, "delivery %d of", &id); err != nil {
			continue
		}
		ds, err := r.Store.Deliveries(ctx, events.Filter{ID: id})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(ds) != 1 {
			continue
		}
		if ds[0].Status != events.Delivered {
			// Nothing more can be delivered to a subscription that was disabled, and a failure
			// notice is never re-driven; close the task instead of leaving it open for ever.
			why := ""
			if ds[0].EventType == events.EventDeliveryFailed {
				why = "a failure notice is not delivered again; the failure it reported has its own task"
			} else if sub, err := r.Store.Subscription(ctx, ds[0].SubscriptionID); err == nil && sub.Disabled {
				why = "the subscription was disabled, so there is nothing left to deliver"
			}
			if why != "" {
				if err := r.Store.CloseTask(ctx, t.ID, why, r.now()); err != nil {
					errs = append(errs, err)
				} else {
					rep.Closed++
				}
				continue
			}
		}
		switch ds[0].Status {
		case events.Delivered:
			if err := r.Store.CloseTask(ctx, t.ID, "the delivery was retried and delivered", r.now()); err != nil {
				errs = append(errs, err)
				continue
			}
			rep.Closed++
		case events.Failed:
			// Any failed delivery of a credited deposit's events is re-driven, not only the
			// credited event: a shop waits on payment_intent.paid.
			if r.lastRedrive == nil {
				r.lastRedrive = map[int64]time.Time{}
			}
			if last, seen := r.lastRedrive[id]; !seen || r.now().Sub(last) >= orDefault(r.RedriveAfter, 10*time.Minute) {
				if _, err := r.Store.Retry(ctx, id, r.now()); err != nil && !errors.Is(err, events.ErrConflict) {
					errs = append(errs, fmt.Errorf("retry delivery %d: %w", id, err))
				} else if err == nil {
					r.lastRedrive[id] = r.now()
					rep.Redriven++
				}
			}
		}
	}
	return errors.Join(errs...)
}

// Types lists the task types this package opens.
func Types() []string {
	return slices.Clone([]string{lifecycle.TaskVerifiedNotCredited, lifecycle.TaskCreditedNotDelivered})
}
