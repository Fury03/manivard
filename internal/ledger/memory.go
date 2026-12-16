package ledger

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

// Memory is an in-memory Store, for tests and local runs without Postgres. One mutex
// makes every method atomic; each change is checked in full before anything is written,
// so a refused change leaves nothing behind.
type Memory struct {
	mu       sync.Mutex
	cursor   Cursor
	hasCur   bool
	deposits []Deposit // deposit id i is at index i-1
	byKey    map[depositKey]int64
	users    map[uint64]bool
	nextUser uint64

	intents  map[string]intents.Intent
	byMux    map[uint64]string
	byOrder  map[[2]string]string
	nextMux  uint64
	entries  []lifecycle.Entry
	kinds    map[entryKey]bool
	balances map[[2]string]*AccountBalance
	history  []TransitionRecord
	records  []DecisionRecord
	events   []lifecycle.Event
	tasks    []lifecycle.Task
	wh       webhookState
	now      func() time.Time
}

type depositKey struct {
	tx    string
	index uint32
}

type entryKey struct {
	deposit int64
	kind    string
}

// NewMemory returns an empty Memory store.
func NewMemory() *Memory {
	return &Memory{
		byKey: map[depositKey]int64{}, users: map[uint64]bool{}, nextUser: 10001,
		intents: map[string]intents.Intent{}, byMux: map[uint64]string{}, byOrder: map[[2]string]string{},
		nextMux: intents.FirstMuxID, kinds: map[entryKey]bool{}, balances: map[[2]string]*AccountBalance{},
		now: time.Now,
	}
}

func (m *Memory) stamp() time.Time { return m.now().UTC().Truncate(time.Microsecond) }

// Cursor implements Store.
func (m *Memory) Cursor(ctx context.Context) (Cursor, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cursor, m.hasCur, ctx.Err()
}

// Advance implements Store.
func (m *Memory) Advance(ctx context.Context, next Cursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advance(next)
	return ctx.Err()
}

func (m *Memory) advance(next Cursor) {
	if !m.hasCur || m.cursor.Before(next) {
		m.cursor, m.hasCur = next, true
	}
}

// Rewind implements Store.
func (m *Memory) Rewind(ctx context.Context, c Cursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cursor, m.hasCur = c, true
	return ctx.Err()
}

// Attribute implements lifecycle.Store.
func (m *Memory) Attribute(ctx context.Context, mux uint64) (lifecycle.Attribution, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.byMux[mux]; ok {
		return lifecycle.Attribution{CustomerID: m.intents[id].CustomerID, IntentID: id}, true, ctx.Err()
	}
	if !intents.IsIntentMux(mux) && m.users[mux] {
		return lifecycle.Attribution{CustomerID: strconv.FormatUint(mux, 10)}, true, ctx.Err()
	}
	return lifecycle.Attribution{}, false, ctx.Err()
}

// Observe implements lifecycle.Store.
func (m *Memory) Observe(ctx context.Context, d Deposit, changes []lifecycle.Change, next Cursor) (Deposit, bool, error) {
	if err := ctx.Err(); err != nil {
		return Deposit{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.byKey[depositKey{d.TxHash, d.EventIndex}]; ok {
		m.advance(next)
		return cloneDeposit(m.deposits[id-1]), false, nil
	}
	// Check the whole chain first: nothing is written unless all of it is allowed.
	state, kinds := lifecycle.New, map[string]bool{}
	for _, c := range changes {
		if err := lifecycle.Check(c.From, c.To, c.Actor); err != nil {
			return Deposit{}, false, err
		}
		if c.From != state {
			return Deposit{}, false, fmt.Errorf("%w: change from %q, but the deposit would be %q", lifecycle.ErrConflict, c.From, state)
		}
		if c.Entry != nil {
			if err := c.Entry.Balanced(); err != nil {
				return Deposit{}, false, err
			}
			if kinds[c.Entry.Kind] {
				return Deposit{}, false, fmt.Errorf("two %s entries for one deposit", c.Entry.Kind)
			}
			kinds[c.Entry.Kind] = true
		}
		state = c.To
	}
	d = cloneDeposit(d)
	d.ID = int64(len(m.deposits) + 1)
	d.State = lifecycle.New
	m.deposits = append(m.deposits, d)
	m.byKey[depositKey{d.TxHash, d.EventIndex}] = d.ID
	for _, c := range changes {
		c.DepositID = d.ID
		m.apply(c)
	}
	m.advance(next)
	return cloneDeposit(m.deposits[d.ID-1]), true, nil
}

// Apply implements lifecycle.Store.
func (m *Memory) Apply(ctx context.Context, c lifecycle.Change) (Deposit, error) {
	if err := ctx.Err(); err != nil {
		return Deposit{}, err
	}
	if err := lifecycle.Check(c.From, c.To, c.Actor); err != nil {
		return Deposit{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.DepositID < 1 || c.DepositID > int64(len(m.deposits)) {
		return Deposit{}, fmt.Errorf("deposit %d: %w", c.DepositID, lifecycle.ErrNotFound)
	}
	if s := m.deposits[c.DepositID-1].State; s != c.From {
		return Deposit{}, fmt.Errorf("%w: deposit %d is %s, not %s", lifecycle.ErrConflict, c.DepositID, s, c.From)
	}
	if c.Entry != nil {
		if err := c.Entry.Balanced(); err != nil {
			return Deposit{}, err
		}
		if m.kinds[entryKey{c.DepositID, c.Entry.Kind}] {
			return Deposit{}, fmt.Errorf("deposit %d already has a %s entry", c.DepositID, c.Entry.Kind)
		}
	}
	m.apply(c)
	return cloneDeposit(m.deposits[c.DepositID-1]), nil
}

// apply writes a change that has been checked. Callers hold m.mu.
func (m *Memory) apply(c lifecycle.Change) {
	now := m.stamp()
	d := &m.deposits[c.DepositID-1]
	if c.Decision != nil {
		rec := DecisionRecord{ID: int64(len(m.records) + 1), DepositID: d.ID, Decision: *c.Decision}
		m.records = append(m.records, rec)
		d.DecisionID, d.Verdict, d.ReasonCodes, d.Reasons = rec.ID, rec.Kind, slices.Clone(rec.Codes), slices.Clone(rec.Reasons)
		d.PolicyID, d.PolicyVersion, d.DecidedAt, d.Retry = rec.PolicyID, rec.PolicyVersion, rec.EvaluatedAt, rec.Retry
	}
	if c.Entry != nil {
		e := cloneEntry(*c.Entry)
		e.ID, e.DepositID, e.CreatedAt = int64(len(m.entries)+1), d.ID, now
		if c.Decision != nil {
			e.DecisionID, e.PolicyID, e.PolicyVersion = d.DecisionID, d.PolicyID, d.PolicyVersion
		}
		m.entries = append(m.entries, e)
		m.kinds[entryKey{d.ID, e.Kind}] = true
		for _, l := range e.Lines {
			k := [2]string{l.Account, e.Asset}
			b := m.balances[k]
			if b == nil {
				b = &AccountBalance{Account: l.Account, Asset: e.Asset, Debits: new(big.Int), Credits: new(big.Int)}
				m.balances[k] = b
			}
			if l.Side == lifecycle.Debit {
				b.Debits.Add(b.Debits, l.Amount)
			} else {
				b.Credits.Add(b.Credits, l.Amount)
				d.Holding = l.Account
			}
		}
	}
	if c.Pay {
		d.Match = intents.TopUp
		if d.IntentID != "" {
			r := lifecycle.PayIntent(m.intents[d.IntentID], *d, now)
			m.intents[d.IntentID] = r.Intent
			d.Match = r.Match
			m.events = append(m.events, r.Events...)
			if r.Task != nil {
				t := *r.Task
				t.ID = int64(len(m.tasks) + 1)
				m.tasks = append(m.tasks, t)
			}
		}
	}
	m.history = append(m.history, TransitionRecord{DepositID: d.ID, From: c.From, To: c.To, Actor: c.Actor, Reason: c.Reason, At: now})
	d.State = c.To
	for _, typ := range c.Events {
		m.events = append(m.events, lifecycle.DepositEvent(typ, *d, now))
	}
}

// Deposit implements lifecycle.Store.
func (m *Memory) Deposit(ctx context.Context, id int64) (Deposit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id < 1 || id > int64(len(m.deposits)) {
		return Deposit{}, fmt.Errorf("deposit %d: %w", id, lifecycle.ErrNotFound)
	}
	return cloneDeposit(m.deposits[id-1]), ctx.Err()
}

// DepositsIn implements lifecycle.Store.
func (m *Memory) DepositsIn(ctx context.Context, states ...lifecycle.State) ([]Deposit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Deposit
	for _, d := range m.deposits {
		if slices.Contains(states, d.State) {
			out = append(out, cloneDeposit(d))
		}
	}
	return out, ctx.Err()
}

// Deposits implements Store.
func (m *Memory) Deposits(ctx context.Context) ([]Deposit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Deposit, 0, len(m.deposits))
	for _, d := range m.deposits {
		out = append(out, cloneDeposit(d))
	}
	return out, ctx.Err()
}

// IntentDeposits implements Store.
func (m *Memory) IntentDeposits(ctx context.Context, intentID string) ([]Deposit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Deposit
	for _, d := range m.deposits {
		if d.IntentID == intentID {
			out = append(out, cloneDeposit(d))
		}
	}
	return out, ctx.Err()
}

// CreateIntent implements lifecycle.Store.
func (m *Memory) CreateIntent(ctx context.Context, in intents.Intent) (intents.Intent, error) {
	if err := ctx.Err(); err != nil {
		return in, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.intents[in.ID]; dup {
		return in, fmt.Errorf("intent %s exists", in.ID)
	}
	if in.OrderID != "" {
		if _, dup := m.byOrder[[2]string{in.CustomerID, in.OrderID}]; dup {
			return in, intents.ErrDuplicateOrder
		}
		m.byOrder[[2]string{in.CustomerID, in.OrderID}] = in.ID
	}
	in.MuxID = m.nextMux
	m.nextMux++
	in = cloneIntent(in)
	m.intents[in.ID] = in
	m.byMux[in.MuxID] = in.ID
	return cloneIntent(in), nil
}

// Intent implements lifecycle.Store.
func (m *Memory) Intent(ctx context.Context, id string) (intents.Intent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.intents[id]
	if !ok {
		return in, fmt.Errorf("intent %s: %w", id, lifecycle.ErrNotFound)
	}
	return cloneIntent(in), ctx.Err()
}

// Intents implements Store.
func (m *Memory) Intents(ctx context.Context) ([]intents.Intent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]intents.Intent, 0, len(m.intents))
	for _, in := range m.intents {
		out = append(out, cloneIntent(in))
	}
	slices.SortFunc(out, func(a, b intents.Intent) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, ctx.Err()
}

// ExpireIntents implements lifecycle.Store.
func (m *Memory) ExpireIntents(ctx context.Context, now time.Time) ([]intents.Intent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []intents.Intent
	ids := make([]string, 0, len(m.intents))
	for id := range m.intents {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if in, ok := intents.Expire(m.intents[id], now); ok {
			m.intents[id] = in
			m.events = append(m.events, lifecycle.IntentEvent(lifecycle.EventIntentExpired, in, 0, m.stamp()))
			out = append(out, cloneIntent(in))
		}
	}
	return out, ctx.Err()
}

// NewUser implements Store.
func (m *Memory) NewUser(ctx context.Context) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextUser
	m.nextUser++
	m.users[id] = true
	return id, nil
}

// UserExists implements Store.
func (m *Memory) UserExists(ctx context.Context, userID uint64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.users[userID], ctx.Err()
}

// Balances implements Store.
func (m *Memory) Balances(ctx context.Context, customerID string) (map[string]*big.Int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]*big.Int{}
	account := lifecycle.CustomerAccount(customerID)
	for k, b := range m.balances {
		if k[0] == account {
			out[k[1]] = new(big.Int).Sub(b.Credits, b.Debits)
		}
	}
	return out, ctx.Err()
}

// Entries implements Store.
func (m *Memory) Entries(ctx context.Context, depositID int64) ([]lifecycle.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []lifecycle.Entry
	for _, e := range m.entries {
		if depositID == 0 || e.DepositID == depositID {
			out = append(out, cloneEntry(e))
		}
	}
	return out, ctx.Err()
}

// AccountBalances implements Store.
func (m *Memory) AccountBalances(ctx context.Context) ([]AccountBalance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AccountBalance, 0, len(m.balances))
	for _, b := range m.balances {
		out = append(out, AccountBalance{Account: b.Account, Asset: b.Asset, Debits: new(big.Int).Set(b.Debits), Credits: new(big.Int).Set(b.Credits)})
	}
	sortBalances(out)
	return out, ctx.Err()
}

// Transitions implements Store.
func (m *Memory) Transitions(ctx context.Context, depositID int64) ([]TransitionRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []TransitionRecord
	for _, t := range m.history {
		if t.DepositID == depositID {
			out = append(out, t)
		}
	}
	return out, ctx.Err()
}

// Decisions implements Store.
func (m *Memory) Decisions(ctx context.Context, depositID int64) ([]DecisionRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DecisionRecord
	for _, r := range m.records {
		if r.DepositID == depositID {
			out = append(out, r)
		}
	}
	return out, ctx.Err()
}

// Events implements Store.
func (m *Memory) Events(ctx context.Context) ([]lifecycle.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events), ctx.Err()
}

// Tasks implements Store.
func (m *Memory) Tasks(ctx context.Context) ([]lifecycle.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.tasks)
	for i := range out {
		if out[i].Status == "" {
			out[i].Status = lifecycle.TaskOpen
		}
	}
	return out, ctx.Err()
}

// OpenTask implements Store.
func (m *Memory) OpenTask(ctx context.Context, t lifecycle.Task) (lifecycle.Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.tasks {
		if x.Type == t.Type && x.DepositID == t.DepositID && (x.Status == "" || x.Status == lifecycle.TaskOpen) {
			x.Status = lifecycle.TaskOpen
			return x, false, ctx.Err()
		}
	}
	t.ID, t.Status = int64(len(m.tasks)+1), lifecycle.TaskOpen
	m.tasks = append(m.tasks, t)
	return t, true, ctx.Err()
}

// CloseTask implements Store.
func (m *Memory) CloseTask(ctx context.Context, id int64, resolution string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.tasks {
		if m.tasks[i].ID == id && (m.tasks[i].Status == "" || m.tasks[i].Status == lifecycle.TaskOpen) {
			m.tasks[i].Status, m.tasks[i].ClosedAt, m.tasks[i].Resolution = lifecycle.TaskClosed, at.UTC(), resolution
		}
	}
	return ctx.Err()
}

func cloneDeposit(d Deposit) Deposit {
	if d.Amount != nil {
		d.Amount = new(big.Int).Set(d.Amount)
	}
	if d.MuxID != nil {
		u := *d.MuxID
		d.MuxID = &u
	}
	d.ReasonCodes, d.Reasons = slices.Clone(d.ReasonCodes), slices.Clone(d.Reasons)
	return d
}

func cloneEntry(e lifecycle.Entry) lifecycle.Entry {
	e.Lines = slices.Clone(e.Lines)
	for i := range e.Lines {
		e.Lines[i].Amount = new(big.Int).Set(e.Lines[i].Amount)
	}
	return e
}

func cloneIntent(in intents.Intent) intents.Intent {
	in.Amount, in.Received = new(big.Int).Set(in.Amount), new(big.Int).Set(in.Received)
	if in.PaidAt != nil {
		t := *in.PaidAt
		in.PaidAt = &t
	}
	return in
}

// RecordSweep implements lifecycle.Store.
func (m *Memory) RecordSweep(ctx context.Context, s lifecycle.Sweep) (lifecycle.Entry, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Entry{}, err
	}
	e := lifecycle.SweepEntry(s)
	if err := e.Balanced(); err != nil {
		return lifecycle.Entry{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.entries {
		if x.Kind == lifecycle.KindSweep && x.TxHash == s.TxHash && x.Asset == s.Asset {
			return lifecycle.Entry{}, fmt.Errorf("%w: sweep tx %s is already recorded for %s", lifecycle.ErrConflict, s.TxHash, s.Asset)
		}
	}
	net := func(account string) *big.Int {
		b := m.balances[[2]string{account, s.Asset}]
		if b == nil {
			return new(big.Int)
		}
		return new(big.Int).Sub(b.Debits, b.Credits)
	}
	if err := lifecycle.CheckSweep(s, net(lifecycle.AccountCustody), net(lifecycle.AccountHeld),
		net(lifecycle.AccountQuarantine), net(lifecycle.AccountUnattributed)); err != nil {
		return lifecycle.Entry{}, err
	}
	now := m.stamp()
	e.ID, e.CreatedAt = int64(len(m.entries)+1), now
	m.entries = append(m.entries, cloneEntry(e))
	for _, l := range e.Lines {
		k := [2]string{l.Account, e.Asset}
		b := m.balances[k]
		if b == nil {
			b = &AccountBalance{Account: l.Account, Asset: e.Asset, Debits: new(big.Int), Credits: new(big.Int)}
			m.balances[k] = b
		}
		if l.Side == lifecycle.Debit {
			b.Debits.Add(b.Debits, l.Amount)
		} else {
			b.Credits.Add(b.Credits, l.Amount)
		}
	}
	m.events = append(m.events, lifecycle.SweepEvent(s, now))
	return e, nil
}
