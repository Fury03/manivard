package lifecycle_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/intents"
	. "github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

const (
	usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
	trap = "TRAP:GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"
	// look is the look-alike USDC issued by Manivard's own test issuer.
	look = "USDC:GCENG645P6WRGRJFMIWSLHVVVDBPX2MIJCEARYP7D66T7L76AKSSWEHW"
	gold = "GOLD:GAG5TPMUQZDZBI67LDYKXPAAWRGQNKI5IIRKPYFSJTWC3QCKDZZNLXZP"
)

var t0 = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// fakeIssuers gives the TRAP issuer clawback and every other issuer no flags.
type fakeIssuers struct{}

func (fakeIssuers) Flags(_ context.Context, account string) (horizon.Flags, error) {
	if strings.HasSuffix(trap, account) {
		return horizon.Flags{AuthClawbackEnabled: true, AuthRevocable: true}, nil
	}
	return horizon.Flags{}, nil
}

func policy(t *testing.T) umbra.Policy {
	t.Helper()
	p, err := umbra.LoadPolicy("manivard-testnet", 1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// env is a store with three top-up accounts (10001 to 10003) and a machine over it.
type env struct {
	st    ledger.Store
	m     *Machine
	now   time.Time
	mu    sync.Mutex
	calls int // Umbra decisions
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

type countingUmbra struct {
	e *env
	umbra.Decider
}

func (c countingUmbra) Decide(ctx context.Context, in umbra.Input) umbra.Decision {
	c.e.mu.Lock()
	c.e.calls++
	c.e.mu.Unlock()
	return c.Decider.Decide(ctx, in)
}

func newEnv(t *testing.T, st ledger.Store, u umbra.Decider) *env {
	t.Helper()
	e := &env{st: st, now: t0}
	if u == nil {
		eng := umbra.New(policy(t), nil, fakeIssuers{})
		eng.SetNow(e.clock)
		u = eng
	}
	e.m = &Machine{Store: st, Umbra: countingUmbra{e, u}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: e.clock}
	for i := 0; i < 3; i++ {
		if _, err := st.NewUser(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// each runs f against every store kind.
func each(t *testing.T, f func(t *testing.T, st ledger.Store)) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

var seq struct {
	sync.Mutex
	n int
}

// deposit builds a deposit in its own transaction; mux 0 means the plain contract address.
func deposit(mux uint64, a string, amount int64, at time.Time) Deposit {
	seq.Lock()
	seq.n++
	n := seq.n
	seq.Unlock()
	l := uint32(1000 + n)
	d := Deposit{
		TxHash: fmt.Sprintf("%064x", n), EventIndex: 0, EventID: fmt.Sprintf("%019d-%010d", int64(l)<<32, 0), Ledger: l,
		ClosedAt: at, Contract: "CCE6", Asset: a, AssetContract: "CSAC", From: "GAS5", Amount: big.NewInt(amount),
	}
	if mux != 0 {
		d.MuxID = &mux
	}
	return d
}

func at(d Deposit) cursor.Cursor { return cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID} }

func (e *env) observe(t *testing.T, d Deposit) Deposit {
	t.Helper()
	got, _, err := e.m.Observe(context.Background(), d, at(d))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func balance(t *testing.T, st ledger.Store, customer, a string) int64 {
	t.Helper()
	b, err := st.Balances(context.Background(), customer)
	if err != nil {
		t.Fatal(err)
	}
	if b[a] == nil {
		return 0
	}
	return b[a].Int64()
}

func TestTransitionTable(t *testing.T) {
	for _, tr := range Transitions() {
		if Final(tr.From) {
			t.Errorf("%v leaves a final state", tr)
		}
		if tr.From == New && tr.Actor != Watcher && tr.Actor != Migration {
			t.Errorf("%v creates a deposit, but only the watcher and the migration may", tr)
		}
		if tr.To == Credited && tr.Actor != Ledger && tr.Actor != Migration {
			t.Errorf("%v credits, but only the ledger may", tr)
		}
		if tr.To == CreditPending && tr.From == Quarantined && tr.Actor != Operator {
			t.Errorf("%v releases quarantine without an operator", tr)
		}
		if tr.From == Unattributed && tr.To != ReconciliationRequired {
			t.Errorf("%v moves an unattributed deposit anywhere but to a person", tr)
		}
		if tr.Actor == Watcher && tr.To != Detected && tr.To != Attributed && tr.To != Unattributed {
			t.Errorf("%v: the watcher observes and attributes, nothing else", tr)
		}
	}
}

func TestIllegalTransitionRefused(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		q := e.observe(t, deposit(10001, trap, 5, t0))
		u := e.observe(t, deposit(999, usdc, 5, t0))
		if q.State != Quarantined || u.State != Unattributed {
			t.Fatalf("setup: %s %s", q.State, u.State)
		}
		before, _ := st.Events(ctx)
		for _, c := range []Change{
			{DepositID: q.ID, From: Quarantined, To: CreditPending, Actor: Umbra},
			{DepositID: q.ID, From: Quarantined, To: CreditPending, Actor: Ledger},
			{DepositID: q.ID, From: Quarantined, To: Credited, Actor: Operator},
			{DepositID: u.ID, From: Unattributed, To: VerificationPending, Actor: Umbra},
			{DepositID: u.ID, From: Unattributed, To: Attributed, Actor: Watcher},
			{DepositID: u.ID, From: Unattributed, To: Credited, Actor: Ledger},
			{DepositID: q.ID, From: Credited, To: Refunded, Actor: Operator},
		} {
			if _, err := st.Apply(ctx, c); !errors.Is(err, ErrIllegal) {
				t.Errorf("%s -> %s by %s: %v, want ErrIllegal", c.From, c.To, c.Actor, err)
			}
		}
		// A legal transition from the wrong state is a conflict, not a change.
		if _, err := st.Apply(ctx, Change{DepositID: q.ID, From: Held, To: VerificationPending, Actor: Umbra}); !errors.Is(err, ErrConflict) {
			t.Errorf("from the wrong state: %v, want ErrConflict", err)
		}
		after, _ := st.Events(ctx)
		if len(after) != len(before) {
			t.Errorf("refused changes wrote %d events", len(after)-len(before))
		}
		if d, _ := st.Deposit(ctx, q.ID); d.State != Quarantined {
			t.Errorf("deposit moved to %s", d.State)
		}
	})
}

// Invariants 1 and 4: replaying one event 100 times gives one deposit, one credit
// entry, one balance change.
func TestReplay100GivesOneCredit(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		d := deposit(10001, usdc, 70_000_000, t0)
		for i := range 100 {
			got, inserted, err := e.m.Observe(ctx, d, at(d))
			if err != nil {
				t.Fatal(err)
			}
			if inserted != (i == 0) || got.State != Credited {
				t.Fatalf("observation %d: inserted %v, state %s", i, inserted, got.State)
			}
			if err := e.m.Tick(ctx); err != nil {
				t.Fatal(err)
			}
		}
		ds, _ := st.Deposits(ctx)
		entries, _ := st.Entries(ctx, 0)
		events, _ := st.Events(ctx)
		if len(ds) != 1 || len(entries) != 1 || entries[0].Kind != KindCredit {
			t.Fatalf("%d deposits, %d entries, want 1 and 1 credit", len(ds), len(entries))
		}
		if b := balance(t, st, "10001", usdc); b != 70_000_000 {
			t.Fatalf("balance %d, want 70000000", b)
		}
		if e.calls != 1 {
			t.Errorf("Umbra asked %d times, want once", e.calls)
		}
		if len(events) != 5 { // detected, attributed, verification_started, verified, credited
			t.Errorf("%d events, want 5", len(events))
		}
	})
}

// Invariant 2.
func TestQuarantineNeedsOperatorReview(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		q := e.observe(t, deposit(10002, look, 9, t0))
		if q.State != Quarantined || !slices.Contains(q.ReasonCodes, umbra.CodeLookAlike) {
			t.Fatalf("look-alike: %s %v", q.State, q.ReasonCodes)
		}
		if err := e.m.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if d, _ := st.Deposit(ctx, q.ID); d.State != Quarantined {
			t.Fatalf("background work moved a quarantined deposit to %s", d.State)
		}
		if _, err := e.m.Review(ctx, q.ID, "", "looks fine"); err == nil {
			t.Fatal("review without an operator accepted")
		}
		if _, err := e.m.Review(ctx, q.ID, "ada", " "); err == nil {
			t.Fatal("review without a reason accepted")
		}
		d, err := e.m.Review(ctx, q.ID, "ada", "issuer confirmed by phone")
		if err != nil || d.State != Credited {
			t.Fatalf("review: %s %v", d.State, err)
		}
		hist, _ := st.Transitions(ctx, q.ID)
		var review *ledger.TransitionRecord
		for i := range hist {
			if hist[i].From == Quarantined {
				review = &hist[i]
			}
		}
		if review == nil || review.Actor != Operator || !strings.Contains(review.Reason, "ada") ||
			!strings.Contains(review.Reason, "issuer confirmed by phone") {
			t.Fatalf("review not recorded: %+v", review)
		}
		entries, _ := st.Entries(ctx, q.ID)
		if len(entries) != 2 || entries[1].Kind != KindCredit || entries[1].Lines[0].Account != AccountQuarantine ||
			entries[1].Lines[1].Account != CustomerAccount("10002") {
			t.Fatalf("entries %+v", entries)
		}
		if b := balance(t, st, "10002", look); b != 9 {
			t.Fatalf("balance %d", b)
		}
	})
}

// Invariant 6.
func TestUnknownMuxStaysUnattributed(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		for _, mux := range []uint64{0, 999, 10004, intents.FirstMuxID, intents.FirstMuxID + 77} {
			d := e.observe(t, deposit(mux, usdc, 5, t0))
			if d.State != Unattributed || d.CustomerID != "" || d.Holding != AccountUnattributed {
				t.Fatalf("mux %d: %s customer %q holding %q", mux, d.State, d.CustomerID, d.Holding)
			}
		}
		if err := e.m.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		ds, _ := st.DepositsIn(ctx, Unattributed)
		if len(ds) != 5 || e.calls != 0 {
			t.Fatalf("%d unattributed after a tick, %d Umbra calls", len(ds), e.calls)
		}
		bal, _ := st.AccountBalances(ctx)
		for _, b := range bal {
			if strings.HasPrefix(b.Account, "customer:") {
				t.Errorf("a customer was credited: %+v", b)
			}
		}
		if _, err := e.m.Escalate(ctx, ds[0].ID, "nobody claims it"); err != nil {
			t.Fatal(err)
		}
	})
}

// Invariant 7, and that a refused change writes nothing.
func TestEveryTransitionWritesItsEvent(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		ids := []int64{
			e.observe(t, deposit(10001, usdc, 5, t0)).ID,     // credited
			e.observe(t, deposit(10001, trap, 5, t0)).ID,     // quarantined, then refunded
			e.observe(t, deposit(10002, "native", 0, t0)).ID, // held: amount not positive
			e.observe(t, deposit(10003, gold, 5, t0)).ID,     // held: no Assay
			e.observe(t, deposit(4242, usdc, 5, t0)).ID,      // unattributed, then escalated
			e.observe(t, deposit(10002, look, 5, t0)).ID,     // quarantined, then reviewed
		}
		if _, err := e.m.Refunded(ctx, ids[1], "ada", "f00d"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.m.Escalate(ctx, ids[4], "nobody claims it"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.m.Review(ctx, ids[5], "ada", "known sender"); err != nil {
			t.Fatal(err)
		}
		events, _ := st.Events(ctx)
		for _, id := range ids {
			hist, _ := st.Transitions(ctx, id)
			var want []string
			for _, h := range hist {
				if ev := EventFor(h.To); ev != "" {
					want = append(want, ev)
				}
			}
			var got []string
			for _, ev := range events {
				if ev.DepositID == id && strings.HasPrefix(ev.Type, "deposit.") {
					got = append(got, ev.Type)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("deposit %d: events %v, want %v", id, got, want)
			}
		}
		// A change that fails part way (a second credit entry) leaves nothing behind.
		d, _ := st.Deposit(ctx, ids[0])
		before, _ := st.Transitions(ctx, ids[0])
		bad := Entry{DepositID: d.ID, Kind: KindCredit, Asset: d.Asset, TxHash: d.TxHash, Lines: []Line{
			{Account: AccountCustody, Side: Debit, Amount: big.NewInt(5)}, {Account: "customer:x", Side: Credit, Amount: big.NewInt(5)}}}
		if _, err := st.Apply(ctx, Change{DepositID: d.ID, From: Quarantined, To: Refunded, Actor: Operator, Entry: &bad,
			Events: []string{EventRefunded}}); err == nil {
			t.Fatal("refund of a credited deposit accepted")
		}
		after, _ := st.Events(ctx)
		hist, _ := st.Transitions(ctx, ids[0])
		if len(after) != len(events) || len(hist) != len(before) {
			t.Fatal("a refused change wrote events or history")
		}
	})
}

// Every entry balances, and balances always equal the journal's projection.
func TestJournalBalances(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		q := e.observe(t, deposit(10001, trap, 11, t0))
		e.observe(t, deposit(10001, usdc, 13, t0))
		e.observe(t, deposit(10002, usdc, 17, t0))
		e.observe(t, deposit(10003, gold, 19, t0))
		e.observe(t, deposit(0, usdc, 23, t0))
		r := e.observe(t, deposit(10002, look, 29, t0))
		if _, err := e.m.Refunded(ctx, q.ID, "ada", "beef"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.m.Review(ctx, r.ID, "ada", "ok"); err != nil {
			t.Fatal(err)
		}
		entries, _ := st.Entries(ctx, 0)
		for _, en := range entries {
			if err := en.Balanced(); err != nil {
				t.Error(err)
			}
		}
		proj, _ := st.AccountBalances(ctx)
		if want := ledger.Project(entries); !reflect.DeepEqual(proj, want) {
			t.Fatalf("projection\n %+v\nwant\n %+v", proj, want)
		}
		// Per asset, custody equals what rests everywhere else.
		net := map[string]*big.Int{}
		for _, b := range proj {
			if net[b.Asset] == nil {
				net[b.Asset] = new(big.Int)
			}
			net[b.Asset].Add(net[b.Asset], b.Debits).Sub(net[b.Asset], b.Credits)
		}
		for a, n := range net {
			if n.Sign() != 0 {
				t.Errorf("%s: debits minus credits over all accounts is %s", a, n)
			}
		}
		want := map[string]int64{AccountCustody: 13 + 17 + 19 + 23 + 29}
		for _, b := range proj {
			if b.Account == AccountCustody {
				want[AccountCustody] -= new(big.Int).Sub(b.Debits, b.Credits).Int64()
			}
		}
		if want[AccountCustody] != 0 {
			t.Errorf("custody is off by %d (the refunded TRAP left it)", want[AccountCustody])
		}
		if b := balance(t, st, "10001", usdc); b != 13 {
			t.Errorf("10001 USDC %d", b)
		}
		if b := balance(t, st, "10002", look); b != 29 {
			t.Errorf("10002 look-alike after review %d", b)
		}
		bad := Entry{Kind: KindCredit, Lines: []Line{{Account: "a", Side: Debit, Amount: big.NewInt(2)}, {Account: "b", Side: Credit, Amount: big.NewInt(1)}}}
		if bad.Balanced() == nil {
			t.Error("an unbalanced entry passed")
		}
	})
}

// Payment intents through the lifecycle: exact, under then completed, over, wrong
// asset, late, expired by the runner, and paid in time but processed late.
func TestIntentExpiredUnderOver(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		mk := func(order string, amount string) intents.Intent {
			t.Helper()
			exp := t0.Add(time.Hour)
			in, err := intents.New(intents.Request{CustomerID: "shop-1", OrderID: order, Asset: usdc, Amount: amount, ExpiresAt: &exp}, t0)
			if err != nil {
				t.Fatal(err)
			}
			if in, err = st.CreateIntent(ctx, in); err != nil {
				t.Fatal(err)
			}
			if !intents.IsIntentMux(in.MuxID) {
				t.Fatalf("intent mux id %d is in the account range", in.MuxID)
			}
			return in
		}
		exact, under, over, wrong, late, lapsed, lagged := mk("o1", "10"), mk("o2", "10"), mk("o3", "10"), mk("o4", "10"),
			mk("o5", "10"), mk("o6", "10"), mk("o7", "10")
		if _, err := st.CreateIntent(ctx, func() intents.Intent { x := exact; x.ID = intents.NewID(); return x }()); !errors.Is(err, intents.ErrDuplicateOrder) {
			t.Fatalf("second intent for one order: %v", err)
		}
		in := t0.Add(time.Minute)
		pay := func(it intents.Intent, a string, n int64, when time.Time) Deposit {
			t.Helper()
			d := e.observe(t, deposit(it.MuxID, a, n, when))
			if d.IntentID != it.ID || d.CustomerID != "shop-1" {
				t.Fatalf("deposit to %s attributed to %q/%q", it.ID, d.IntentID, d.CustomerID)
			}
			return d
		}
		check := func(it intents.Intent, status intents.Status, received int64) {
			t.Helper()
			got, err := st.Intent(ctx, it.ID)
			if err != nil || got.Status != status || got.Received.Int64() != received {
				t.Fatalf("intent %s: %s received %s (%v), want %s %d", it.OrderID, got.Status, got.Received, err, status, received)
			}
		}
		matchOf := func(d Deposit, want intents.Match) {
			t.Helper()
			got, _ := st.Deposit(ctx, d.ID)
			if got.State != Credited || got.Match != want {
				t.Fatalf("deposit %d: %s %s, want credited %s", d.ID, got.State, got.Match, want)
			}
		}
		matchOf(pay(exact, usdc, 100_000_000, in), intents.Exact)
		check(exact, intents.Paid, 100_000_000)

		matchOf(pay(under, usdc, 40_000_000, in), intents.Under)
		check(under, intents.PartiallyPaid, 40_000_000)
		matchOf(pay(under, usdc, 60_000_000, in), intents.Exact)
		check(under, intents.Paid, 100_000_000)

		matchOf(pay(over, usdc, 150_000_000, in), intents.Over)
		check(over, intents.Paid, 150_000_000)

		matchOf(pay(wrong, "native", 100_000_000, in), intents.WrongAsset)
		check(wrong, intents.Open, 0)

		matchOf(pay(late, usdc, 100_000_000, t0.Add(2*time.Hour)), intents.Late)
		check(late, intents.Expired, 0)

		// The runner expires what is unpaid once the deadline passes.
		e.advance(2 * time.Hour)
		if err := e.m.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		check(lapsed, intents.Expired, 0)
		check(wrong, intents.Expired, 0)
		check(lagged, intents.Expired, 0)
		check(exact, intents.Paid, 100_000_000)

		// Paid before the deadline, but the watcher read it after the runner expired it.
		matchOf(pay(lagged, usdc, 100_000_000, in), intents.Exact)
		check(lagged, intents.Paid, 100_000_000)

		// Every credited payment counts for the customer, intent or not.
		if b := balance(t, st, "shop-1", usdc); b != 550_000_000 { // exact 100, under 40+60, over 150, late 100, lagged 100
			t.Errorf("shop-1 USDC %d, want 550000000", b)
		}
		if b := balance(t, st, "shop-1", "native"); b != 100_000_000 {
			t.Errorf("shop-1 XLM %d", b)
		}
		events, _ := st.Events(ctx)
		count := map[string]int{}
		for _, ev := range events {
			count[ev.Type]++
		}
		if count[EventIntentPaid] != 4 || count[EventIntentExpired] != 4 { // late, lapsed, wrong, lagged
			t.Errorf("intent events %v", count)
		}
		tasks, _ := st.Tasks(ctx)
		if len(tasks) != 1 || tasks[0].Type != TaskLateIntentPayment || tasks[0].IntentID != late.ID {
			t.Errorf("tasks %+v, want one late_intent_payment", tasks)
		}
	})
}

// Many customers paying at once, with every event delivered twice and the runner
// working alongside: each deposit is credited once to the right customer.
func TestConcurrentDeposits(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		var ins []intents.Intent
		for i := range 5 {
			exp := t0.Add(time.Hour)
			in, err := intents.New(intents.Request{CustomerID: fmt.Sprintf("c%d", i), OrderID: "o", Asset: usdc, Amount: "1", ExpiresAt: &exp}, t0)
			if err != nil {
				t.Fatal(err)
			}
			if in, err = st.CreateIntent(ctx, in); err != nil {
				t.Fatal(err)
			}
			ins = append(ins, in)
		}
		const per = 8
		var all []Deposit
		for _, in := range ins {
			for range per {
				all = append(all, deposit(in.MuxID, usdc, 2_000_000, t0))
			}
		}
		for u := uint64(10001); u <= 10003; u++ {
			for range per {
				all = append(all, deposit(u, usdc, 3, t0))
			}
		}
		var wg sync.WaitGroup
		errs := make(chan error, 3*len(all))
		for _, d := range all {
			for range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, _, err := e.m.Observe(ctx, d, at(d)); err != nil {
						errs <- err
					}
				}()
			}
		}
		stop := make(chan struct{})
		var ticks sync.WaitGroup
		ticks.Add(1)
		go func() {
			defer ticks.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if err := e.m.Tick(ctx); err != nil {
						errs <- err
					}
				}
			}
		}()
		wg.Wait()
		close(stop)
		ticks.Wait()
		if err := e.m.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		close(errs)
		for err := range errs {
			t.Error(err)
		}
		ds, _ := st.Deposits(ctx)
		entries, _ := st.Entries(ctx, 0)
		if len(ds) != len(all) || len(entries) != len(all) {
			t.Errorf("%d deposits and %d entries, want %d of each", len(ds), len(entries), len(all))
		}
		for _, d := range ds {
			if d.State != Credited {
				hist, _ := st.Transitions(ctx, d.ID)
				t.Errorf("deposit %d is %s: %s", d.ID, d.State, hist[len(hist)-1].Reason)
			}
		}
		for i, in := range ins {
			if b := balance(t, st, fmt.Sprintf("c%d", i), usdc); b != per*2_000_000 {
				t.Errorf("c%d: %d", i, b)
			}
			got, _ := st.Intent(ctx, in.ID)
			if got.Status != intents.Paid || got.Received.Int64() != per*2_000_000 {
				t.Errorf("intent c%d: %s %s", i, got.Status, got.Received)
			}
		}
		for u := 10001; u <= 10003; u++ {
			if b := balance(t, st, fmt.Sprint(u), usdc); b != per*3 {
				t.Errorf("%d: %d", u, b)
			}
		}
		proj, _ := st.AccountBalances(ctx)
		if !reflect.DeepEqual(proj, ledger.Project(entries)) {
			t.Error("projection differs from the journal")
		}
	})
}

// failingCredit makes the next n credits fail, as a database error would.
type failingCredit struct {
	ledger.Store
	n int
}

func (f *failingCredit) Apply(ctx context.Context, c Change) (Deposit, error) {
	if c.To == Credited && f.n > 0 {
		f.n--
		return Deposit{}, errors.New("disk full")
	}
	return f.Store.Apply(ctx, c)
}

func TestCreditFailedRetry(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		e.m.Store = &failingCredit{Store: st, n: 1}
		d := e.observe(t, deposit(10001, usdc, 5, t0))
		if d.State != CreditFailed {
			t.Fatalf("state %s, want credit_failed", d.State)
		}
		if b := balance(t, st, "10001", usdc); b != 0 {
			t.Fatalf("failed credit moved the balance to %d", b)
		}
		if d, err := e.m.RetryCredit(ctx, d.ID); err != nil || d.State != Credited {
			t.Fatalf("retry: %s %v", d.State, err)
		}
		if _, err := e.m.RetryCredit(ctx, d.ID); !errors.Is(err, ErrConflict) {
			t.Fatalf("second retry: %v, want ErrConflict", err)
		}
		if entries, _ := st.Entries(ctx, d.ID); len(entries) != 1 || balance(t, st, "10001", usdc) != 5 {
			t.Fatalf("entries %d, balance %d", len(entries), balance(t, st, "10001", usdc))
		}
	})
}

// flakyIssuers is a Horizon that is down until told otherwise.
type flakyIssuers struct {
	mu   sync.Mutex
	down bool
}

func (f *flakyIssuers) Flags(_ context.Context, _ string) (horizon.Flags, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return horizon.Flags{}, errors.New("horizon unavailable")
	}
	return horizon.Flags{}, nil
}

// scanner is an Assay that finds nothing wrong with any asset.
type scanner struct{}

func (scanner) Scan(context.Context, string, string) (assayclient.Report, error) {
	return assayclient.Report{SchemaVersion: 1, Severity: assayclient.Clear, State: "valid", ScannedAt: t0}, nil
}

// A hold for missing evidence clears once the evidence can be fetched; the money moves
// held -> customer, and both decisions are on record.
func TestHeldRetry(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		issuers := &flakyIssuers{down: true}
		e := newEnv(t, st, nil)
		eng := umbra.New(policy(t), scanner{}, issuers)
		eng.SetNow(e.clock)
		e.m.Umbra = countingUmbra{e, eng}
		ctx := context.Background()
		d := e.observe(t, deposit(10003, gold, 7, t0))
		if d.State != Held || !d.Retry || !slices.Contains(d.ReasonCodes, umbra.CodeEvidenceMissing) {
			t.Fatalf("state %s retry %v codes %v", d.State, d.Retry, d.ReasonCodes)
		}
		issuers.mu.Lock()
		issuers.down = false
		issuers.mu.Unlock()
		if err := e.m.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if got, _ := st.Deposit(ctx, d.ID); got.State != Held {
			t.Fatalf("retried before RetryHeldAfter: %s", got.State)
		}
		e.advance(6 * time.Minute)
		if err := e.m.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		got, _ := st.Deposit(ctx, d.ID)
		if got.State != Credited {
			t.Fatalf("after retry: %s %v", got.State, got.Reasons)
		}
		recs, _ := st.Decisions(ctx, d.ID)
		entries, _ := st.Entries(ctx, d.ID)
		if len(recs) != 2 || len(entries) != 2 || entries[1].Lines[0].Account != AccountHeld || entries[1].DecisionID != recs[1].ID {
			t.Fatalf("%d decisions, entries %+v", len(recs), entries)
		}
	})
}

// A decision read back from the store re-evaluates to the same verdict.
func TestStoredDecisionReplays(t *testing.T) {
	each(t, func(t *testing.T, st ledger.Store) {
		e := newEnv(t, st, nil)
		ctx := context.Background()
		p := policy(t)
		for _, a := range []string{usdc, trap, look, gold, "native"} {
			d := e.observe(t, deposit(10001, a, 5, t0))
			recs, err := st.Decisions(ctx, d.ID)
			if err != nil || len(recs) != 1 {
				t.Fatalf("%s: %d records, %v", a, len(recs), err)
			}
			r := recs[0]
			if r.PolicyID != p.ID || r.PolicyVersion != p.Version || r.EvidenceHash == "" || r.EvaluatedAt.IsZero() {
				t.Fatalf("%s: record %+v", a, r.Decision)
			}
			v, err := umbra.Reevaluate(p, r.Decision)
			if err != nil {
				t.Fatalf("%s: %v", a, err)
			}
			if !reflect.DeepEqual(v, r.Verdict) {
				t.Fatalf("%s: re-evaluated %+v, stored %+v", a, v, r.Verdict)
			}
			if v.Kind != d.Verdict {
				t.Fatalf("%s: stored deposit says %s, record %s", a, d.Verdict, v.Kind)
			}
		}
	})
}
