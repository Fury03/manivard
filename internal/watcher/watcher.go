// Package watcher follows SAC transfer and mint events into the deposit contract,
// asks Umbra for a verdict on each deposit, and records it in the ledger.
//
// The ledger records a deposit and moves the cursor in one transaction, and deposits
// are keyed on (tx_hash, event_index). So the watcher can stop at any point, re-read
// events it has already seen (after a restart, a rewound cursor, or overlapping pages),
// and still credit each deposit exactly once. Stellar has deterministic finality, so
// there are no reorgs to undo: replays are the only case to handle.
package watcher

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/rpc"
	"github.com/Fury03/manivard/internal/umbra"
)

// Watcher credits deposits to one contract.
type Watcher struct {
	Source Source
	Store  ledger.Store
	Parser Parser
	Umbra  umbra.Decider
	Log    *slog.Logger

	// Start is the ledger to begin at when the store has no cursor.
	Start uint32
	// Poll is how long to wait once caught up. Default 2 s.
	Poll time.Duration
	// DecideTimeout bounds each Umbra call; on timeout Umbra holds. Default 5 s.
	DecideTimeout time.Duration
	// MaxBackoff caps the wait between retries after an error. Default 30 s.
	MaxBackoff time.Duration
	// OnRecord, if set, is called after each deposit is recorded (inserted is false
	// for a replay of a deposit already in the ledger).
	OnRecord func(d ledger.Deposit, inserted bool)
}

// Run follows events until ctx is done. Errors are logged and retried with backoff.
func (w *Watcher) Run(ctx context.Context) error {
	poll, maxBackoff := w.Poll, w.MaxBackoff
	if poll <= 0 {
		poll = 2 * time.Second
	}
	if maxBackoff <= 0 {
		maxBackoff = 30 * time.Second
	}
	backoff := time.Second
	for {
		caughtUp, err := w.Step(ctx)
		var wait time.Duration
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			w.Log.Error("watcher step failed", "source", w.Source.Name(), "err", err, "retry_in", backoff)
			wait, backoff = backoff, min(2*backoff, maxBackoff)
		case caughtUp:
			wait, backoff = poll, time.Second
		default:
			backoff = time.Second
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// Step reads one page and records its deposits. It reports whether the source is
// caught up.
func (w *Watcher) Step(ctx context.Context) (bool, error) {
	from, ok, err := w.Store.Cursor(ctx)
	if err != nil {
		return false, fmt.Errorf("read cursor: %w", err)
	}
	if !ok {
		from = ledger.Cursor{Ledger: w.Start}
	}
	page, err := w.Source.Fetch(ctx, from)
	if err != nil {
		return false, fmt.Errorf("fetch from %+v: %w", from, err)
	}
	for _, ev := range page.Events {
		at, err := ledger.After(ev.ID)
		if err != nil {
			return false, err
		}
		if !from.Before(at) {
			continue // already past it
		}
		if err := w.handle(ctx, ev, at); err != nil {
			return false, err
		}
		from = at
	}
	if from.Before(page.Next) {
		if err := w.Store.Advance(ctx, page.Next); err != nil {
			return false, fmt.Errorf("advance cursor: %w", err)
		}
	}
	return page.CaughtUp, nil
}

func (w *Watcher) handle(ctx context.Context, ev rpc.Event, at ledger.Cursor) error {
	d, a, err := w.Parser.Parse(ev)
	if err != nil {
		if errors.Is(err, ErrNotSAC) {
			w.Log.Warn("ignoring event from a contract posing as a SAC", "event", ev.ID, "tx", ev.TxHash, "err", err)
		} else if !errors.Is(err, ErrSkip) {
			// A malformed event cannot be credited, and it must not stop every later
			// deposit either: log it loudly and move on.
			w.Log.Error("unreadable event, not credited", "event", ev.ID, "tx", ev.TxHash, "err", err)
		}
		if err := w.Store.Advance(ctx, at); err != nil {
			return fmt.Errorf("advance past %s: %w", ev.ID, err)
		}
		return nil
	}

	dctx, cancel := context.WithTimeout(ctx, w.decideTimeout())
	v := w.Umbra.Decide(dctx, umbra.Input{Asset: a, Amount: d.Amount, UserID: d.UserID})
	cancel()
	if len(v.Reasons) == 0 {
		v = umbra.Verdict{Kind: umbra.Hold, Reasons: []string{"verdict " + string(v.Kind) + " came without reasons"}}
	}
	d.Verdict, d.Reasons = v.Kind, v.Reasons

	inserted, err := w.Store.Record(ctx, d, at)
	if err != nil {
		return fmt.Errorf("record %s: %w", ev.ID, err)
	}
	if inserted {
		w.Log.Info("deposit", "verdict", d.Verdict, "user", userString(d.UserID), "asset", d.Asset,
			"amount", d.Amount.String(), "tx", d.TxHash, "reasons", d.Reasons)
	}
	if w.OnRecord != nil {
		w.OnRecord(d, inserted)
	}
	return nil
}

func (w *Watcher) decideTimeout() time.Duration {
	if w.DecideTimeout <= 0 {
		return 5 * time.Second
	}
	return w.DecideTimeout
}

func userString(u *uint64) string {
	if u == nil {
		return "none"
	}
	return fmt.Sprint(*u)
}
