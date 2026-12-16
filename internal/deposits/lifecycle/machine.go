package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/umbra"
)

// Machine moves deposits through the lifecycle. The watcher hands it each new deposit
// with Observe; Process then takes the deposit as far as the automatic actors (Umbra,
// the ledger) can; Run does the same for anything left over after a crash, re-checks
// holds whose evidence may have arrived, and expires intents. Operators act through
// Review and Refunded.
type Machine struct {
	Store Store
	Umbra umbra.Decider
	Log   *slog.Logger
	// DecideTimeout bounds each Umbra decision; on timeout Umbra holds. Default 5 s.
	DecideTimeout time.Duration
	// RetryHeldAfter is how long a hold that may clear by itself (missing or stale
	// evidence) waits before Umbra looks again. Default 5 min.
	RetryHeldAfter time.Duration
	// Interval is how often Run looks for work. Default 5 s.
	Interval time.Duration
	// OnChange, if set, is called after every change a Machine makes.
	OnChange func(Deposit)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (m *Machine) clock() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Machine) changed(d Deposit) {
	if m.OnChange != nil {
		m.OnChange(d)
	}
}

// Observe records a deposit the watcher read, attributes it, and moves the watcher's
// cursor to next, in one transaction. A deposit already recorded changes nothing but
// the cursor. A new attributed deposit is then processed; if that fails, it stays
// where it got to and Run picks it up.
func (m *Machine) Observe(ctx context.Context, d Deposit, next cursor.Cursor) (Deposit, bool, error) {
	if d.Amount == nil || d.Amount.Sign() < 0 {
		return Deposit{}, false, fmt.Errorf("deposit %s/%d: amount %v", d.TxHash, d.EventIndex, d.Amount)
	}
	d.State, d.CustomerID, d.IntentID, d.Holding, d.ReasonCodes, d.Reasons = New, "", "", "", nil, nil
	changes := []Change{{From: New, To: Detected, Actor: Watcher, Events: []string{EventDetected},
		Reason: fmt.Sprintf("transfer event %s in tx %s", d.EventID, d.TxHash)}}
	var att Attribution
	ok := false
	if d.MuxID != nil {
		var err error
		if att, ok, err = m.Store.Attribute(ctx, *d.MuxID); err != nil {
			return Deposit{}, false, fmt.Errorf("attribute mux id %d: %w", *d.MuxID, err)
		}
	}
	if ok {
		d.CustomerID, d.IntentID = att.CustomerID, att.IntentID
		why := "mux id " + fmt.Sprint(*d.MuxID) + " is customer " + att.CustomerID + "'s account"
		if att.IntentID != "" {
			why = "mux id " + fmt.Sprint(*d.MuxID) + " is payment intent " + att.IntentID + " of customer " + att.CustomerID
		}
		changes = append(changes, Change{From: Detected, To: Attributed, Actor: Watcher, Reason: why, Events: []string{EventAttributed}})
	} else {
		why := "sent to the contract address without a mux id"
		if d.MuxID != nil {
			why = fmt.Sprintf("mux id %d is neither a registered account nor a payment intent", *d.MuxID)
		}
		d.ReasonCodes, d.Reasons = []string{"unattributed"}, []string{why}
		e := move(d, KindUnattributed, AccountUnattributed, "deposit nobody can be identified for")
		changes = append(changes, Change{From: Detected, To: Unattributed, Actor: Watcher, Reason: why, Entry: &e})
	}
	stored, inserted, err := m.Store.Observe(ctx, d, changes, next)
	if err != nil {
		return Deposit{}, false, err
	}
	if !inserted {
		return stored, false, nil
	}
	m.changed(stored)
	if stored.State == Attributed {
		if p, err := m.Process(ctx, stored.ID); err != nil {
			m.log().Error("lifecycle: processing a new deposit failed; it will be retried", "deposit", stored.ID, "state", p.State, "err", err)
		} else {
			stored = p
		}
	}
	return stored, true, nil
}

// move builds the entry that moves a deposit's money from where it rests now to account.
func move(d Deposit, kind, account, memo string) Entry {
	from := d.Holding
	if from == "" {
		from = AccountCustody
	}
	return Entry{
		DepositID: d.ID, Kind: kind, Asset: d.Asset, Memo: memo, TxHash: d.TxHash, CustomerID: d.CustomerID,
		IntentID: d.IntentID, DecisionID: d.DecisionID, PolicyID: d.PolicyID, PolicyVersion: d.PolicyVersion,
		Lines: []Line{
			{Account: from, Side: Debit, Amount: new(big.Int).Set(d.Amount)},
			{Account: account, Side: Credit, Amount: new(big.Int).Set(d.Amount)},
		},
	}
}

// Process takes a deposit as far as Umbra and the ledger can on their own, and returns
// it as it then stands.
func (m *Machine) Process(ctx context.Context, id int64) (Deposit, error) {
	d, err := m.Store.Deposit(ctx, id)
	if err != nil {
		return Deposit{}, err
	}
	for range 8 { // at most attributed -> pending -> verified -> credit_pending -> credited, plus retries after conflicts
		var c *Change
		switch d.State {
		case Attributed:
			c = &Change{From: Attributed, To: VerificationPending, Actor: Umbra, Reason: "Umbra starts",
				Events: []string{EventVerificationStarted}}
		case VerificationPending:
			c = m.decide(ctx, d)
		case Verified:
			c = &Change{From: Verified, To: CreditPending, Actor: Ledger, Reason: "the ledger takes the deposit"}
		case CreditPending:
			c = credit(d)
		default:
			return d, nil
		}
		c.DepositID = id
		next, err := m.Store.Apply(ctx, *c)
		switch {
		case errors.Is(err, ErrConflict):
			// Another worker moved it first: read it again and carry on from there.
		case err != nil && c.To == Credited:
			m.log().Error("lifecycle: credit failed", "deposit", d.ID, "err", err)
			failed, ferr := m.Store.Apply(ctx, Change{DepositID: d.ID, From: CreditPending, To: CreditFailed, Actor: Ledger,
				Reason: "posting the credit failed: " + err.Error()})
			if ferr == nil {
				m.changed(failed)
				return failed, nil
			}
			if !errors.Is(ferr, ErrConflict) {
				return d, fmt.Errorf("credit: %w; recording the failure: %w", err, ferr)
			}
		case err != nil:
			return d, fmt.Errorf("%s -> %s: %w", c.From, c.To, err)
		default:
			m.changed(next)
		}
		if d, err = m.Store.Deposit(ctx, id); err != nil {
			return Deposit{}, err
		}
	}
	return d, nil
}

// credit builds the change that posts a deposit's credit to its customer.
func credit(d Deposit) *Change {
	why := "credit to customer " + d.CustomerID
	if d.IntentID != "" {
		why += " for payment intent " + d.IntentID
	}
	e := move(d, KindCredit, CustomerAccount(d.CustomerID), why)
	return &Change{DepositID: d.ID, From: CreditPending, To: Credited, Actor: Ledger, Reason: why, Entry: &e, Pay: true,
		Events: []string{EventCredited}}
}

// decide asks Umbra and builds the change that records its decision. Umbra fails
// closed, so any problem here is a hold.
func (m *Machine) decide(ctx context.Context, d Deposit) *Change {
	in := umbra.Input{Amount: d.Amount, Customer: d.CustomerID}
	if a, err := asset.Parse(d.Asset); err == nil {
		in.Asset = a
	}
	timeout := m.DecideTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	dec := m.Umbra.Decide(dctx, in)
	cancel()
	if len(dec.Reasons) == 0 || len(dec.Codes) == 0 {
		dec.Verdict = umbra.Verdict{Kind: umbra.Hold, Source: umbra.SourceNone, Codes: []string{"no_reasons"},
			Reasons: []string{"verdict " + string(dec.Kind) + " came without reasons"}}
	}
	c := &Change{DepositID: d.ID, From: VerificationPending, Actor: Umbra, Decision: &dec,
		Reason: string(dec.Kind) + ": " + strings.Join(dec.Codes, ", ")}
	switch dec.Kind {
	case umbra.Credit:
		c.To, c.Events = Verified, []string{EventVerified}
	case umbra.Quarantine:
		e := move(d, KindQuarantine, AccountQuarantine, "quarantined by Umbra: "+strings.Join(dec.Codes, ", "))
		c.To, c.Entry, c.Events = Quarantined, &e, []string{EventQuarantined}
	default:
		c.To, c.Events = Held, []string{EventHeld}
		if d.Holding != AccountHeld {
			e := move(d, KindHold, AccountHeld, "held by Umbra: "+strings.Join(dec.Codes, ", "))
			c.Entry = &e
		}
	}
	return c
}

// Review is an operator's authorised release of a held or quarantined deposit: it goes
// to credit_pending, with the operator and their reason recorded, and is credited.
func (m *Machine) Review(ctx context.Context, id int64, operator, reason string) (Deposit, error) {
	operator, reason = strings.TrimSpace(operator), strings.TrimSpace(reason)
	if operator == "" || reason == "" {
		return Deposit{}, errors.New("a review needs the operator's name and a reason")
	}
	d, err := m.Store.Deposit(ctx, id)
	if err != nil {
		return Deposit{}, err
	}
	next, err := m.Store.Apply(ctx, Change{DepositID: id, From: d.State, To: CreditPending, Actor: Operator,
		Reason: "released by " + operator + " after review: " + reason})
	if err != nil {
		return d, err
	}
	m.changed(next)
	return m.Process(ctx, id)
}

// Refunded records that a quarantined deposit was returned on chain by the contract's
// refund, in transaction refundTx.
func (m *Machine) Refunded(ctx context.Context, id int64, operator, refundTx string) (Deposit, error) {
	d, err := m.Store.Deposit(ctx, id)
	if err != nil {
		return Deposit{}, err
	}
	if d.State != Quarantined {
		return d, fmt.Errorf("%w: only a quarantined deposit can be refunded; deposit %d is %s", ErrIllegal, id, d.State)
	}
	e := move(d, KindRefund, AccountCustody, "returned to "+d.From+" by refund tx "+refundTx)
	next, err := m.Store.Apply(ctx, Change{DepositID: id, From: Quarantined, To: Refunded, Actor: Operator, Entry: &e,
		Reason: "refunded by " + operator + " in tx " + refundTx, Events: []string{EventRefunded}})
	if err != nil {
		return d, err
	}
	m.changed(next)
	return next, nil
}

// Swept records a sweep of the contract's balance of one asset to the treasury, run on
// chain by the operator in transaction s.TxHash. It moves no deposit.
func (m *Machine) Swept(ctx context.Context, s Sweep) (Entry, error) {
	if s.Amount == nil || s.Amount.Sign() <= 0 {
		return Entry{}, fmt.Errorf("%w: a sweep needs a positive amount", ErrIllegal)
	}
	if s.Asset == "" || s.TxHash == "" || s.Operator == "" {
		return Entry{}, fmt.Errorf("%w: a sweep needs an asset, a transaction and an operator", ErrIllegal)
	}
	return m.Store.RecordSweep(ctx, s)
}

// RetryCredit is the reconciler's safe retry of a failed credit.
func (m *Machine) RetryCredit(ctx context.Context, id int64) (Deposit, error) {
	if _, err := m.Store.Apply(ctx, Change{DepositID: id, From: CreditFailed, To: CreditPending, Actor: Reconciler,
		Reason: "retrying the credit"}); err != nil {
		return Deposit{}, err
	}
	return m.Process(ctx, id)
}

// Escalate hands a deposit to a person: reconciliation_required.
func (m *Machine) Escalate(ctx context.Context, id int64, reason string) (Deposit, error) {
	d, err := m.Store.Deposit(ctx, id)
	if err != nil {
		return Deposit{}, err
	}
	next, err := m.Store.Apply(ctx, Change{DepositID: id, From: d.State, To: ReconciliationRequired, Actor: Reconciler,
		Reason: reason, Events: []string{EventReconciliationRequired}})
	if err != nil {
		return d, err
	}
	m.changed(next)
	return next, nil
}

// Tick does one round of background work: deposits left mid-way, holds that may clear,
// expired intents.
func (m *Machine) Tick(ctx context.Context) error {
	var errs []error
	open, err := m.Store.DepositsIn(ctx, Attributed, VerificationPending, Verified, CreditPending)
	if err != nil {
		return fmt.Errorf("list unfinished deposits: %w", err)
	}
	for _, d := range open {
		if _, err := m.Process(ctx, d.ID); err != nil {
			errs = append(errs, fmt.Errorf("deposit %d: %w", d.ID, err))
		}
	}
	held, err := m.Store.DepositsIn(ctx, Held)
	if err != nil {
		return fmt.Errorf("list held deposits: %w", err)
	}
	after := m.RetryHeldAfter
	if after <= 0 {
		after = 5 * time.Minute
	}
	for _, d := range held {
		if !d.Retry || m.clock().Sub(d.DecidedAt) < after {
			continue
		}
		next, err := m.Store.Apply(ctx, Change{DepositID: d.ID, From: Held, To: VerificationPending, Actor: Umbra,
			Reason: "re-evaluating: the evidence that was missing or stale may be available now",
			Events: []string{EventVerificationStarted}})
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("deposit %d: %w", d.ID, err))
			continue
		}
		m.changed(next)
		if _, err := m.Process(ctx, d.ID); err != nil {
			errs = append(errs, fmt.Errorf("deposit %d: %w", d.ID, err))
		}
	}
	if _, err := m.Store.ExpireIntents(ctx, m.clock()); err != nil {
		errs = append(errs, fmt.Errorf("expire intents: %w", err))
	}
	return errors.Join(errs...)
}

// Run calls Tick every Interval until ctx is done.
func (m *Machine) Run(ctx context.Context) {
	every := m.Interval
	if every <= 0 {
		every = 5 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := m.Tick(ctx); err != nil && ctx.Err() == nil {
			m.log().Error("lifecycle tick", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Machine) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}
