// Package ledger stores deposits and their lifecycle, payment intents, Umbra's decision
// records, the append-only journal and its balance projection, the outbox and the
// watcher's cursor, in Postgres or in memory.
//
// Crediting is idempotent: a deposit is keyed on (tx_hash, event_index), and a journal
// entry on (deposit, kind), so seeing the same event again changes nothing. Recording a
// deposit and moving the cursor happen in one transaction, so a crash leaves either both
// or neither, and a restart resumes after the last event that was fully recorded. Every
// state change, with its journal entry, decision record and outbox events, is one
// transaction too.
package ledger

import (
	"context"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/umbra"
)

// Cursor is a position in the event stream; see package cursor.
type Cursor = cursor.Cursor

// After returns the cursor just after the event with this id.
func After(eventID string) (Cursor, error) { return cursor.After(eventID) }

// ParseEventID splits an RPC event id into its ledger and index.
func ParseEventID(id string) (ledger uint32, index uint32, err error) { return cursor.ParseEventID(id) }

// Deposit is one deposit and where it stands; see package lifecycle.
type Deposit = lifecycle.Deposit

// AccountBalance is one account's totals in one asset.
type AccountBalance struct {
	Account string
	Asset   string
	Debits  *big.Int
	Credits *big.Int
}

// TransitionRecord is one row of a deposit's history.
type TransitionRecord struct {
	DepositID int64
	From, To  lifecycle.State
	Actor     lifecycle.Actor
	Reason    string
	At        time.Time
}

// DecisionRecord is a stored Umbra decision.
type DecisionRecord struct {
	ID        int64
	DepositID int64
	umbra.Decision
}

// Store keeps the ledger: the watcher's cursor, deposits and their lifecycle, payment
// intents, decisions, the journal and its projection, and the outbox. Every change
// happens through the lifecycle.Store methods, each in one transaction.
type Store interface {
	lifecycle.Store
	// events.Store keeps webhook subscriptions and deliveries next to the outbox.
	events.Store
	// Cursor returns the stored position, or ok false when there is none.
	Cursor(ctx context.Context) (c Cursor, ok bool, err error)
	// Advance moves the cursor to next if next is later.
	Advance(ctx context.Context, next Cursor) error
	// Rewind sets the cursor to c, even if c is earlier. For operators and replay tests.
	Rewind(ctx context.Context, c Cursor) error
	// Deposits returns every recorded deposit, oldest first.
	Deposits(ctx context.Context) ([]Deposit, error)
	// Balances returns a customer's credited balances, keyed by asset: credits minus
	// debits on the customer's journal account.
	Balances(ctx context.Context, customerID string) (map[string]*big.Int, error)
	// NewUser creates a top-up account and returns its id (the mux id of its W... address).
	NewUser(ctx context.Context) (uint64, error)
	// UserExists reports whether NewUser created this id.
	UserExists(ctx context.Context, userID uint64) (bool, error)
	// Intents returns every payment intent, newest first.
	Intents(ctx context.Context) ([]intents.Intent, error)
	// IntentDeposits returns the deposits to an intent's address, oldest first.
	IntentDeposits(ctx context.Context, intentID string) ([]Deposit, error)
	// Entries returns the journal entries of a deposit, or all of them for id 0, in order.
	Entries(ctx context.Context, depositID int64) ([]lifecycle.Entry, error)
	// AccountBalances returns the balance projection, by account and asset.
	AccountBalances(ctx context.Context) ([]AccountBalance, error)
	// Transitions returns a deposit's history, oldest first.
	Transitions(ctx context.Context, depositID int64) ([]TransitionRecord, error)
	// Decisions returns a deposit's decision records, oldest first.
	Decisions(ctx context.Context, depositID int64) ([]DecisionRecord, error)
	// Events returns the outbox, oldest first.
	Events(ctx context.Context) ([]lifecycle.Event, error)
	// Tasks returns the reconciliation tasks, oldest first.
	Tasks(ctx context.Context) ([]lifecycle.Task, error)
	// OpenTask records t unless a task of the same type for the same deposit is already
	// open; it returns the stored task and whether it was new. It is idempotent.
	OpenTask(ctx context.Context, t lifecycle.Task) (lifecycle.Task, bool, error)
	// CloseTask closes an open task with a resolution. Closing a closed task changes nothing.
	CloseTask(ctx context.Context, id int64, resolution string, at time.Time) error
}

// Project sums journal entries into balances by account and asset: what the
// account_balances projection must always equal.
func Project(entries []lifecycle.Entry) []AccountBalance {
	type key struct{ account, asset string }
	sums := map[key]*AccountBalance{}
	var order []key
	for _, e := range entries {
		for _, l := range e.Lines {
			k := key{l.Account, e.Asset}
			b := sums[k]
			if b == nil {
				b = &AccountBalance{Account: l.Account, Asset: e.Asset, Debits: new(big.Int), Credits: new(big.Int)}
				sums[k] = b
				order = append(order, k)
			}
			if l.Side == lifecycle.Debit {
				b.Debits.Add(b.Debits, l.Amount)
			} else {
				b.Credits.Add(b.Credits, l.Amount)
			}
		}
	}
	out := make([]AccountBalance, 0, len(order))
	for _, k := range order {
		out = append(out, *sums[k])
	}
	sortBalances(out)
	return out
}

func sortBalances(b []AccountBalance) {
	slices.SortFunc(b, func(x, y AccountBalance) int {
		if c := strings.Compare(x.Account, y.Account); c != 0 {
			return c
		}
		return strings.Compare(x.Asset, y.Asset)
	})
}
