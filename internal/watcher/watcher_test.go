package watcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/ledger/ledgertest"
	"github.com/Fury03/manivard/internal/rpc"
	"github.com/Fury03/manivard/internal/umbra"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

// chain is a fake event source over a fixed list of events in stream order.
type chain struct {
	events []rpc.Event
	limit  int
	// overlap re-sends this many events from before the position asked for, as a
	// source might after a retry.
	overlap int
	fetches int
}

func (c *chain) Name() string { return "chain" }

func (c *chain) Fetch(_ context.Context, from ledger.Cursor) (Page, error) {
	c.fetches++
	start := len(c.events)
	for i, ev := range c.events {
		at, err := ledger.After(ev.ID)
		if err != nil {
			return Page{}, err
		}
		if from.Before(at) {
			start = i
			break
		}
	}
	start = max(0, start-c.overlap)
	end := min(len(c.events), start+c.limit)
	page := Page{Events: c.events[start:end], Next: from, CaughtUp: end == len(c.events)}
	if end > start {
		last, _ := ledger.After(c.events[end-1].ID)
		page.Next = later(from, last)
	}
	return page, nil
}

// crashingObserver fails every Observe after the first n, like a process killed
// mid-page.
type crashingObserver struct {
	Observer
	n int
}

var errCrash = errors.New("crash")

func (s *crashingObserver) Observe(ctx context.Context, d ledger.Deposit, next ledger.Cursor) (ledger.Deposit, bool, error) {
	if s.n == 0 {
		return ledger.Deposit{}, false, errCrash
	}
	s.n--
	return s.Observer.Observe(ctx, d, next)
}

// firstUser is the id NewUser gives first; the test chain pays users firstUser..+3.
const firstUser = 10001

// openStore returns a store with the four test accounts registered.
func openStore(t *testing.T, open func(*testing.T) ledger.Store) ledger.Store {
	t.Helper()
	st := open(t)
	for i := 0; i < 4; i++ {
		if id, err := st.NewUser(context.Background()); err != nil || id != firstUser+uint64(i) {
			t.Fatalf("new user: %d %v", id, err)
		}
	}
	return st
}

const demoContract = m2Contract

var (
	xlm  = asset.Asset{} // native
	trap = asset.Asset{Code: "TRAP", Issuer: "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"}
)

// testChain is 30 deposits across 15 ledgers: XLM and USDC to the first three users,
// which are credited, and TRAP to the fourth, which is held. It also carries a transfer out of the
// contract and a spoofed "USDC" transfer from a contract that is not the USDC SAC; neither
// may be credited.
func testChain(t *testing.T) (events []rpc.Event, want map[string]*big.Int) {
	t.Helper()
	want = map[string]*big.Int{}
	add := func(user uint64, a asset.Asset, n int64) {
		k := fmt.Sprintf("%d/%s", user, a)
		if want[k] == nil {
			want[k] = new(big.Int)
		}
		want[k].Add(want[k], big.NewInt(n))
	}
	trapSAC, err := trap.ContractID(testnet)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		l := uint32(1000 + 3*i)
		tx := fmt.Sprintf("%064x", i+1)
		a, user, n := xlm, uint64(firstUser+i%3), int64(10_000_000*(i+1))
		if i%2 == 1 {
			a = usdc
		}
		events = append(events, transfer(t, l, 0, tx, a, demoContract, user, n))
		add(user, a, n)
		events = append(events, transfer(t, l, 1, tx, trap, demoContract, firstUser+3, 5))
		if i == 7 {
			// Money leaving the contract: not a deposit.
			events = append(events, event(t, l, 2, tx, xlmSAC,
				[]xdr.ScVal{sym("transfer"), addr(t, demoContract), addr(t, sender), str("native")},
				i128(big.NewInt(1))))
			// A token contract claiming to be USDC.
			events = append(events, event(t, l, 3, tx, trapSAC,
				[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, demoContract), str(usdc.String())},
				mapOf("amount", i128(big.NewInt(1_000_000_000)), "to_muxed_id", u64(1))))
		}
	}
	return events, want
}

func newWatcher(src Source, st ledger.Store) *Watcher {
	return newWatcherWith(src, st, umbra.New(umbra.Policy{ID: "test", Version: 1, Allow: []asset.Asset{xlm, usdc}}, nil, nil))
}

func newWatcherWith(src Source, st ledger.Store, u umbra.Decider) *Watcher {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &Watcher{
		Source:    src,
		Store:     st,
		Parser:    Parser{Contract: demoContract, Passphrase: testnet},
		Lifecycle: &lifecycle.Machine{Store: st, Umbra: u, Log: log},
		Log:       log,
		Start:     900,
	}
}

// drain steps until the source is caught up.
func drain(t *testing.T, w *Watcher) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		caughtUp, err := w.Step(context.Background())
		if err != nil {
			t.Fatalf("step: %v", err)
		}
		if caughtUp {
			return
		}
	}
	t.Fatal("never caught up")
}

// check asserts the ledger holds exactly one row per deposit and the expected balances.
func check(t *testing.T, st ledger.Store, want map[string]*big.Int) {
	t.Helper()
	ctx := context.Background()
	ds, err := st.Deposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 30 {
		t.Fatalf("%d deposits recorded, want 30", len(ds))
	}
	seen := map[string]bool{}
	for _, d := range ds {
		k := fmt.Sprintf("%s/%d", d.TxHash, d.EventIndex)
		if seen[k] {
			t.Fatalf("deposit %s recorded twice", k)
		}
		seen[k] = true
		if d.Asset == trap.String() && (d.Verdict != umbra.Hold || d.State != lifecycle.Held) {
			t.Errorf("TRAP deposit %s got %s %s, want held", k, d.Verdict, d.State)
		}
		if d.Asset != trap.String() && d.State != lifecycle.Credited {
			t.Errorf("deposit %s is %s, want credited", k, d.State)
		}
	}
	entries, err := st.Entries(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 30 {
		t.Errorf("%d journal entries, want one per deposit (30)", len(entries))
	}
	for user := uint64(firstUser); user < firstUser+4; user++ {
		bal, err := st.Balances(ctx, fmt.Sprint(user))
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range []asset.Asset{xlm, usdc, trap} {
			got := bal[a.String()]
			if got == nil {
				got = new(big.Int)
			}
			w := want[fmt.Sprintf("%d/%s", user, a)]
			if w == nil {
				w = new(big.Int)
			}
			if got.Cmp(w) != 0 {
				t.Errorf("user %d %s balance %s, want %s", user, a, got, w)
			}
		}
	}
}

func TestWatcherCreditsEachDepositOnce(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			events, want := testChain(t)
			st := openStore(t, open)
			drain(t, newWatcher(&chain{events: events, limit: 4}, st))
			check(t, st, want)
		})
	}
}

// Pages that re-send events already handled must not credit them again.
func TestWatcherDuplicateDelivery(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			events, want := testChain(t)
			st := openStore(t, open)
			drain(t, newWatcher(&chain{events: events, limit: 5, overlap: 3}, st))
			check(t, st, want)

			// The same events again, in one page, with the event list doubled.
			doubled := append(append([]rpc.Event{}, events...), events...)
			drain(t, newWatcher(&chain{events: doubled, limit: 100}, st))
			check(t, st, want)
		})
	}
}

// A process that dies part way through a page, restarted on the same store, ends with
// each deposit credited once.
func TestWatcherRestartAfterCrash(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			events, want := testChain(t)
			st := openStore(t, open)
			for _, n := range []int{3, 0, 7, 11} {
				w := newWatcher(&chain{events: events, limit: 6}, st)
				w.Lifecycle = &crashingObserver{Observer: w.Lifecycle, n: n}
				for {
					caughtUp, err := w.Step(context.Background())
					if errors.Is(err, errCrash) {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if caughtUp {
						break
					}
				}
			}
			drain(t, newWatcher(&chain{events: events, limit: 6}, st))
			check(t, st, want)
		})
	}
}

// An operator rewinding the cursor 100 ledgers (further back than every event here)
// replays history without crediting anything twice.
func TestWatcherRewind(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			events, want := testChain(t)
			st := openStore(t, open)
			drain(t, newWatcher(&chain{events: events, limit: 7}, st))
			check(t, st, want)

			cur, _, err := st.Cursor(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Rewind(context.Background(), ledger.Cursor{Ledger: cur.Ledger - 100}); err != nil {
				t.Fatal(err)
			}
			var inserted int
			w := newWatcher(&chain{events: events, limit: 7}, st)
			w.OnRecord = func(_ ledger.Deposit, ins bool) {
				if ins {
					inserted++
				}
			}
			drain(t, w)
			if inserted != 0 {
				t.Errorf("replay inserted %d deposits, want 0", inserted)
			}
			check(t, st, want)
			after, _, _ := st.Cursor(context.Background())
			if after != cur {
				t.Errorf("cursor after replay %+v, want %+v", after, cur)
			}
		})
	}
}

// An Umbra that answers without reasons is overruled to hold.
type silentUmbra struct{}

func (silentUmbra) Decide(context.Context, umbra.Input) umbra.Decision {
	return umbra.Decision{Verdict: umbra.Verdict{Kind: umbra.Credit}}
}

func TestWatcherHoldsVerdictWithoutReasons(t *testing.T) {
	st := openStore(t, func(*testing.T) ledger.Store { return ledger.NewMemory() })
	w := newWatcherWith(&chain{events: []rpc.Event{transfer(t, 1000, 0, fmt.Sprintf("%064x", 1), xlm, demoContract, firstUser, 5)}, limit: 5},
		st, silentUmbra{})
	drain(t, w)
	ds, _ := st.Deposits(context.Background())
	if len(ds) != 1 || ds[0].Verdict != umbra.Hold || len(ds[0].Reasons) == 0 || ds[0].State != lifecycle.Held {
		t.Fatalf("got %+v, want one hold with a reason", ds)
	}
	if b, _ := st.Balances(context.Background(), fmt.Sprint(firstUser)); b["native"] != nil {
		t.Fatalf("balance %s, want none", b["native"])
	}
}

// An empty chain still moves the cursor to where the source scanned to.
func TestWatcherAdvancesOnEmptyPages(t *testing.T) {
	st := ledger.NewMemory()
	src := &scanned{next: ledger.Cursor{Ledger: 5000}}
	w := newWatcher(src, st)
	drain(t, w)
	c, ok, _ := st.Cursor(context.Background())
	if !ok || c != src.next {
		t.Fatalf("cursor %+v (set %v), want %+v", c, ok, src.next)
	}
}

type scanned struct{ next ledger.Cursor }

func (s *scanned) Name() string { return "scanned" }
func (s *scanned) Fetch(context.Context, ledger.Cursor) (Page, error) {
	return Page{Next: s.next, CaughtUp: true}, nil
}

// With Assay stopped, a deposit of an asset that needs Assay's check is held, never
// credited, and the reason says why.
func TestWatcherHoldsWhenAssayIsDown(t *testing.T) {
	for name, open := range ledgertest.Stores(t) {
		t.Run(name, func(t *testing.T) {
			st := openStore(t, open)
			gold := asset.Asset{Code: "GOLD", Issuer: sender}
			w := newWatcherWith(&chain{events: []rpc.Event{
				transfer(t, 1000, 0, fmt.Sprintf("%064x", 1), gold, demoContract, firstUser, 5),
				transfer(t, 1000, 1, fmt.Sprintf("%064x", 1), usdc, demoContract, firstUser, 7),
			}, limit: 5}, st, umbra.New(umbra.Policy{Allow: []asset.Asset{usdc}}, assayclient.New("http://127.0.0.1:1", nil), nil))
			drain(t, w)
			ds, err := st.Deposits(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(ds) != 2 || ds[0].Verdict != umbra.Hold || !strings.Contains(ds[0].Reasons[0], "could not read Assay's report") {
				t.Fatalf("GOLD deposit: %+v", ds)
			}
			if ds[1].Verdict != umbra.Credit {
				t.Fatalf("allow-listed USDC should still credit with Assay down: %+v", ds[1])
			}
			if b, _ := st.Balances(context.Background(), fmt.Sprint(firstUser)); b[gold.String()] != nil || b[usdc.String()].Int64() != 7 {
				t.Fatalf("balances %v, want 7 USDC and no GOLD", b)
			}
		})
	}
}
