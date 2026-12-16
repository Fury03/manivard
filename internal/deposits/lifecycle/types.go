package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/umbra"
)

// Deposit is one token transfer into the deposit contract and where it stands.
type Deposit struct {
	ID         int64
	TxHash     string
	EventIndex uint32
	EventID    string
	Ledger     uint32
	ClosedAt   time.Time
	// Contract is the deposit contract (C...).
	Contract string
	// Asset is "native" or "CODE:ISSUER"; AssetContract is its SAC (C...).
	Asset         string
	AssetContract string
	From          string
	// MuxID is the mux id of the W... address; nil for the plain contract address.
	MuxID  *uint64
	Amount *big.Int

	State      State
	CustomerID string // empty when unattributed
	IntentID   string // empty for a top-up account
	// Match says how the credit related to its intent; empty until credited.
	Match intents.Match
	// Holding is the journal account the deposit's money rests in now; empty before its
	// first entry (it is then in custody and nowhere else).
	Holding string

	// The latest Umbra decision, copied from its record for listing.
	DecisionID    int64
	Verdict       umbra.Kind
	ReasonCodes   []string
	Reasons       []string
	PolicyID      string
	PolicyVersion int
	DecidedAt     time.Time
	Retry         bool
}

// Attribution is who a mux id belongs to.
type Attribution struct {
	CustomerID string
	IntentID   string // empty for a top-up account
}

// Journal accounts. Customer accounts are CustomerAccount(id).
const (
	AccountCustody      = "custody"
	AccountHeld         = "held"
	AccountQuarantine   = "quarantine"
	AccountUnattributed = "unattributed"
	// AccountTreasury is what the deposit contract has swept to the treasury (debit-normal).
	AccountTreasury = "treasury"
)

// CustomerAccount is the account that holds what Manivard owes a customer.
func CustomerAccount(customerID string) string { return "customer:" + customerID }

// Entry kinds; each is unique per deposit.
const (
	KindCredit       = "credit"
	KindHold         = "hold"
	KindQuarantine   = "quarantine"
	KindUnattributed = "unattributed"
	KindRefund       = "refund"
	// KindSweep is the one kind that belongs to no deposit: it is unique per transaction and asset.
	KindSweep = "sweep"
)

// Side is a line's side.
type Side string

const (
	Debit  Side = "debit"
	Credit Side = "credit"
)

// Line is one side of an entry.
type Line struct {
	Account string
	Side    Side
	Amount  *big.Int
}

// Entry is a balanced journal entry for one deposit and one asset.
type Entry struct {
	ID            int64
	DepositID     int64
	Kind          string
	Asset         string
	Memo          string
	TxHash        string
	CustomerID    string
	IntentID      string
	DecisionID    int64
	PolicyID      string
	PolicyVersion int
	Lines         []Line
	CreatedAt     time.Time
}

// Balanced reports whether the entry has at least two lines, every amount is positive,
// and debits equal credits.
func (e Entry) Balanced() error {
	if len(e.Lines) < 2 {
		return fmt.Errorf("entry %s has %d lines, want 2 or more", e.Kind, len(e.Lines))
	}
	sum := new(big.Int)
	for _, l := range e.Lines {
		if l.Amount == nil || l.Amount.Sign() <= 0 {
			return fmt.Errorf("entry %s: line %s amount %v is not positive", e.Kind, l.Account, l.Amount)
		}
		switch l.Side {
		case Debit:
			sum.Add(sum, l.Amount)
		case Credit:
			sum.Sub(sum, l.Amount)
		default:
			return fmt.Errorf("entry %s: line side %q", e.Kind, l.Side)
		}
	}
	if sum.Sign() != 0 {
		return fmt.Errorf("entry %s does not balance: debits minus credits is %s", e.Kind, sum)
	}
	return nil
}

// Event types written to the outbox.
const (
	EventDetected               = "deposit.detected"
	EventAttributed             = "deposit.attributed"
	EventVerificationStarted    = "deposit.verification_started"
	EventVerified               = "deposit.verified"
	EventHeld                   = "deposit.held"
	EventQuarantined            = "deposit.quarantined"
	EventCredited               = "deposit.credited"
	EventRefunded               = "deposit.refunded"
	EventReconciliationRequired = "deposit.reconciliation_required"
	EventIntentPaid             = "payment_intent.paid"
	EventIntentExpired          = "payment_intent.expired"
	EventSwept                  = "treasury.swept"
)

// EventFor returns the event a transition into s writes, or "" for none.
func EventFor(s State) string {
	return map[State]string{
		Detected: EventDetected, Attributed: EventAttributed, VerificationPending: EventVerificationStarted,
		Verified: EventVerified, Held: EventHeld, Quarantined: EventQuarantined, Credited: EventCredited,
		Refunded: EventRefunded, ReconciliationRequired: EventReconciliationRequired,
	}[s]
}

// Event is an outbox row.
type Event struct {
	ID        string
	Type      string
	DepositID int64
	IntentID  string
	Data      json.RawMessage
	CreatedAt time.Time
}

// NewEventID returns "evt_" and 32 hex digits: receivers de-duplicate on it.
func NewEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "evt_" + hex.EncodeToString(b)
}

// DepositEvent builds the outbox event for a deposit after a change.
func DepositEvent(typ string, d Deposit, at time.Time) Event {
	data := map[string]any{
		"deposit_id": d.ID, "tx_hash": d.TxHash, "event_index": d.EventIndex, "ledger": d.Ledger,
		"state": d.State, "asset": d.Asset, "amount": d.Amount.String(), "customer_id": d.CustomerID,
		"intent_id": d.IntentID,
	}
	if d.MuxID != nil {
		data["mux_id"] = fmt.Sprint(*d.MuxID)
	}
	if d.Match != "" {
		data["intent_match"] = d.Match
	}
	if d.Verdict != "" {
		data["decision"] = d.Verdict
		data["reason_codes"] = d.ReasonCodes
	}
	b, _ := json.Marshal(data)
	return Event{ID: NewEventID(), Type: typ, DepositID: d.ID, IntentID: d.IntentID, Data: b, CreatedAt: at}
}

// IntentEvent builds the outbox event for an intent.
func IntentEvent(typ string, in intents.Intent, depositID int64, at time.Time) Event {
	data := map[string]any{
		"intent_id": in.ID, "customer_id": in.CustomerID, "order_id": in.OrderID, "status": in.Status,
		"asset": in.Asset, "amount": in.Amount.String(), "received": in.Received.String(),
		"expires_at": in.ExpiresAt,
	}
	if depositID != 0 {
		data["deposit_id"] = depositID
	}
	b, _ := json.Marshal(data)
	return Event{ID: NewEventID(), Type: typ, DepositID: depositID, IntentID: in.ID, Data: b, CreatedAt: at}
}

// Sweep is a sweep of the deposit contract's balance of one asset to the treasury, run on
// chain by an operator with the admin key and reported to Manivard.
type Sweep struct {
	Asset    string
	Amount   *big.Int
	TxHash   string
	Operator string
}

// SweepEntry is the journal entry for a sweep: the contract's holding moves to the treasury.
func SweepEntry(s Sweep) Entry {
	return Entry{
		Kind: KindSweep, Asset: s.Asset, TxHash: s.TxHash,
		Memo: "swept to the treasury by " + s.Operator + " in tx " + s.TxHash,
		Lines: []Line{
			{Account: AccountTreasury, Side: Debit, Amount: new(big.Int).Set(s.Amount)},
			{Account: AccountCustody, Side: Credit, Amount: new(big.Int).Set(s.Amount)},
		},
	}
}

// CheckSweep says whether s may be recorded. Each argument is an account's net debit
// balance (debits minus credits) for the asset: custody is positive while it holds funds,
// and held, quarantine and unattributed are negative while they do. What those three hold
// cannot leave the contract, because a refund or a review still needs it there.
func CheckSweep(s Sweep, custody, held, quarantine, unattributed *big.Int) error {
	if custody == nil {
		custody = new(big.Int)
	}
	free := new(big.Int).Set(custody)
	for _, a := range []*big.Int{held, quarantine, unattributed} {
		if a != nil {
			free.Add(free, a) // these are net debit balances: negative while they hold funds
		}
	}
	if s.Amount.Cmp(free) > 0 {
		return fmt.Errorf("%w: a sweep of %s %s is more than the %s the contract holds that is not held, quarantined or unattributed",
			ErrConflict, s.Amount, s.Asset, free)
	}
	return nil
}

// SweepEvent is the outbox event a recorded sweep writes.
func SweepEvent(s Sweep, at time.Time) Event {
	b, _ := json.Marshal(map[string]any{"asset": s.Asset, "amount": s.Amount.String(), "tx_hash": s.TxHash, "operator": s.Operator})
	return Event{ID: NewEventID(), Type: EventSwept, Data: b, CreatedAt: at}
}

// Reconciliation task types the lifecycle opens. The reconciler (M7) works through them.
const (
	TaskLateIntentPayment = "late_intent_payment"
	// The two the reconciler opens (internal/reconciliation).
	TaskVerifiedNotCredited  = "verified_not_credited"
	TaskCreditedNotDelivered = "credited_not_delivered"
	// TaskChainBalanceMismatch: what the deposit contract holds differs from the journal.
	TaskChainBalanceMismatch = "chain_balance_mismatch"
)

// Task is a reconciliation task.
type Task struct {
	ID        int64
	Type      string
	DepositID int64
	IntentID  string
	Detail    string
	CreatedAt time.Time
	// Status is TaskOpen or TaskClosed; Resolution says how a closed task was settled.
	Status     string
	ClosedAt   time.Time
	Resolution string
}

// Task statuses.
const (
	TaskOpen   = "open"
	TaskClosed = "closed"
)

// PayResult is what crediting a deposit did to its intent.
type PayResult struct {
	Intent intents.Intent
	Match  intents.Match
	Events []Event
	Task   *Task
}

// PayIntent applies a credited deposit to its intent. Stores call it inside the
// transaction that credits the deposit, with the intent row locked.
func PayIntent(in intents.Intent, d Deposit, at time.Time) PayResult {
	r := intents.Pay(in, intents.Payment{Asset: d.Asset, Amount: d.Amount, At: d.ClosedAt})
	out := PayResult{Intent: r.Intent, Match: r.Match}
	if r.Paid {
		out.Events = append(out.Events, IntentEvent(EventIntentPaid, r.Intent, d.ID, at))
	}
	if r.Expired {
		out.Events = append(out.Events, IntentEvent(EventIntentExpired, r.Intent, d.ID, at))
	}
	if r.Match == intents.Late {
		out.Task = &Task{Type: TaskLateIntentPayment, DepositID: d.ID, IntentID: in.ID, CreatedAt: at,
			Detail: fmt.Sprintf("paid %s %s at %s, after the intent expired at %s; credited to customer %s",
				d.Amount, d.Asset, d.ClosedAt.UTC().Format(time.RFC3339), in.ExpiresAt.UTC().Format(time.RFC3339), d.CustomerID)}
	}
	return out
}

// Change is one transition of one deposit, with everything that commits with it.
type Change struct {
	DepositID int64
	From, To  State
	Actor     Actor
	Reason    string
	// Decision is stored as a decision record and summarised onto the deposit.
	Decision *umbra.Decision
	// Entry is posted; the deposit's Holding becomes the entry's credit account.
	Entry *Entry
	// Pay applies the deposit to its intent (credits only).
	Pay bool
	// Events are the event types to write for the deposit, after the change.
	Events []string
}

// Store keeps deposits, intents, the journal and the outbox. Every method that changes
// anything does all of it in one transaction.
type Store interface {
	// Attribute resolves a mux id to a top-up account or an intent.
	Attribute(ctx context.Context, muxID uint64) (Attribution, bool, error)
	// Observe stores a new deposit, applies its first changes, and moves the cursor to
	// next. A deposit whose (TxHash, EventIndex) is already stored changes nothing but
	// the cursor; it is returned with inserted false.
	Observe(ctx context.Context, d Deposit, changes []Change, next cursor.Cursor) (stored Deposit, inserted bool, err error)
	// Apply makes one change. It returns ErrIllegal for a transition not in the table
	// and ErrConflict if the deposit is not in c.From.
	Apply(ctx context.Context, c Change) (Deposit, error)
	// Deposit returns one deposit, or ErrNotFound.
	Deposit(ctx context.Context, id int64) (Deposit, error)
	// DepositsIn returns the deposits in any of these states, oldest first.
	DepositsIn(ctx context.Context, states ...State) ([]Deposit, error)
	// CreateIntent stores a new intent and gives it the next mux id from the intent range.
	CreateIntent(ctx context.Context, in intents.Intent) (intents.Intent, error)
	// Intent returns one intent, or ErrNotFound.
	Intent(ctx context.Context, id string) (intents.Intent, error)
	// ExpireIntents marks every unpaid intent past its deadline expired, with its event.
	ExpireIntents(ctx context.Context, now time.Time) ([]intents.Intent, error)
	// RecordSweep posts the journal entry and the treasury.swept event of a sweep in one
	// transaction. It returns ErrConflict if the transaction was already recorded for the
	// asset, or if the amount is more than the contract holds that is not held, quarantined
	// or unattributed.
	RecordSweep(ctx context.Context, s Sweep) (Entry, error)
}
