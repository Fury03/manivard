// Package lifecycle is the deposit state machine, and the only code that changes a
// deposit's state. The spec is docs/deposit-lifecycle.md.
//
// A change is described by a Change (from, to, actor, reason, and what goes with it: a
// decision record, a journal entry, a payment to an intent, outbox events) and applied
// by a Store in one database transaction. The store refuses a change that is not in the
// transition table, and refuses it again in Postgres through a foreign key to the
// allowed_transitions table; the state update is conditional on the deposit still being
// in From, so racing workers cannot both move it.
package lifecycle

import (
	"errors"
	"fmt"
)

// State is where a deposit stands.
type State string

const (
	New                    State = "" // before the deposit is stored
	Detected               State = "detected"
	Attributed             State = "attributed"
	Unattributed           State = "unattributed"
	VerificationPending    State = "verification_pending"
	Verified               State = "verified"
	Held                   State = "held"
	Quarantined            State = "quarantined"
	CreditPending          State = "credit_pending"
	Credited               State = "credited"
	CreditFailed           State = "credit_failed"
	Refunded               State = "refunded"
	ReconciliationRequired State = "reconciliation_required"
)

// States lists every state a stored deposit can be in.
var States = []State{Detected, Attributed, Unattributed, VerificationPending, Verified, Held, Quarantined,
	CreditPending, Credited, CreditFailed, Refunded, ReconciliationRequired}

// Actor is who may make a transition.
type Actor string

const (
	Watcher    Actor = "watcher"
	Umbra      Actor = "umbra"
	Ledger     Actor = "ledger"
	Operator   Actor = "operator"
	Reconciler Actor = "reconciler"
	// Migration brings in deposits recorded before the lifecycle existed (migration 003).
	Migration Actor = "migration"
)

// Transition is one allowed move.
type Transition struct {
	From, To State
	Actor    Actor
}

// transitions is the table in docs/deposit-lifecycle.md, section 3.
var transitions = []Transition{
	{New, Detected, Watcher},
	{Detected, Attributed, Watcher},
	{Detected, Unattributed, Watcher},
	{Attributed, VerificationPending, Umbra},
	{VerificationPending, Verified, Umbra},
	{VerificationPending, Held, Umbra},
	{VerificationPending, Quarantined, Umbra},
	{Held, VerificationPending, Umbra},
	{Verified, CreditPending, Ledger},
	{CreditPending, Credited, Ledger},
	{CreditPending, CreditFailed, Ledger},
	{CreditFailed, CreditPending, Reconciler},
	{CreditFailed, ReconciliationRequired, Reconciler},
	{Held, CreditPending, Operator},
	{Quarantined, CreditPending, Operator},
	{Quarantined, Refunded, Operator},
	{Unattributed, ReconciliationRequired, Reconciler},
	{Held, ReconciliationRequired, Reconciler},
	{Quarantined, ReconciliationRequired, Reconciler},
	{New, Credited, Migration},
	{New, Held, Migration},
	{New, Quarantined, Migration},
	{New, Unattributed, Migration},
}

// Transitions returns a copy of the transition table.
func Transitions() []Transition { return append([]Transition(nil), transitions...) }

// Allowed reports whether actor may move a deposit from one state to another.
func Allowed(from, to State, actor Actor) bool {
	for _, t := range transitions {
		if t == (Transition{from, to, actor}) {
			return true
		}
	}
	return false
}

// Final reports whether nothing may leave s.
func Final(s State) bool { return s == Credited || s == Refunded }

var (
	// ErrIllegal is returned for a transition not in the table.
	ErrIllegal = errors.New("illegal transition")
	// ErrConflict is returned when the deposit is no longer in the From state: another
	// worker moved it first.
	ErrConflict = errors.New("deposit changed state meanwhile")
	// ErrNotFound is returned for an unknown deposit or intent.
	ErrNotFound = errors.New("not found")
)

// Check returns ErrIllegal, wrapped with the details, if a transition is not allowed.
func Check(from, to State, actor Actor) error {
	if !Allowed(from, to, actor) {
		f := string(from)
		if f == "" {
			f = "(new)"
		}
		return fmt.Errorf("%w: %s -> %s by %s", ErrIllegal, f, to, actor)
	}
	return nil
}
