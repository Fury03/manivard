// Package intelligence reads Manivard's records and says what they mean: anomalies over a
// window, and an explanation of one deposit. It is optional and read-only.
//
// Read-only is a property of the types: everything here takes a Reader, which has no method
// that writes. An explanation or an anomaly cites the records it comes from by id, and
// nothing is stated that a record does not show. With no language-model key all of this
// still works; only the assistant's free-form questions and rephrasing need one.
package intelligence

import (
	"context"
	"fmt"
	"regexp"

	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/ledger"
)

// Reader is every read the intelligence layer is allowed to make. ledger.Store satisfies it;
// nothing else of the store is reachable from here.
type Reader interface {
	Deposits(ctx context.Context) ([]lifecycle.Deposit, error)
	Deposit(ctx context.Context, id int64) (lifecycle.Deposit, error)
	Intents(ctx context.Context) ([]intents.Intent, error)
	Intent(ctx context.Context, id string) (intents.Intent, error)
	IntentDeposits(ctx context.Context, intentID string) ([]lifecycle.Deposit, error)
	Entries(ctx context.Context, depositID int64) ([]lifecycle.Entry, error)
	Transitions(ctx context.Context, depositID int64) ([]ledger.TransitionRecord, error)
	Decisions(ctx context.Context, depositID int64) ([]ledger.DecisionRecord, error)
	Deliveries(ctx context.Context, f events.Filter) ([]events.Delivery, error)
	Events(ctx context.Context) ([]lifecycle.Event, error)
	Tasks(ctx context.Context) ([]lifecycle.Task, error)
	AccountBalances(ctx context.Context) ([]ledger.AccountBalance, error)
}

// Ref names one record. Kind is deposit, decision, entry, delivery, intent or task.
type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	// Path is where the operator console shows the record; empty when it has no page.
	Path string `json:"path,omitempty"`
}

// String is the citation form, "deposit:6".
func (r Ref) String() string { return r.Kind + ":" + r.ID }

// NewRef builds a Ref and its console path.
func NewRef(kind string, id any) Ref {
	r := Ref{Kind: kind, ID: fmt.Sprint(id)}
	switch kind {
	case "deposit", "decision", "entry":
		// decisions and entries are shown on their deposit's page; Path is set by the caller.
		if kind == "deposit" {
			r.Path = "/ops/deposits/" + r.ID
		}
	case "intent":
		r.Path = "/ops/intents/" + r.ID
	case "delivery":
		r.Path = "/ops/webhooks"
	case "task":
		r.Path = "/ops/reconciliation"
	}
	return r
}

var citation = regexp.MustCompile(`\[(deposit|decision|entry|delivery|intent|task):([A-Za-z0-9_\-]+)\]`)

// Citations returns the distinct records a text cites, in the form "[deposit:6]".
func Citations(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range citation.FindAllStringSubmatch(text, -1) {
		c := m[1] + ":" + m[2]
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// Cite formats a reference as it appears in text.
func Cite(kind string, id any) string { return fmt.Sprintf("[%s:%v]", kind, id) }

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:8] + "…"
	}
	return h
}
