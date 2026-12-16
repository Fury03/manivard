package watcher

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/rpc"
)

// Page is one batch of events after a position.
type Page struct {
	// Events are in stream order, all after the position asked for.
	Events []rpc.Event
	// Next is where the following Fetch starts. It is at or after the last event.
	Next ledger.Cursor
	// CaughtUp is true when the source has nothing newer right now.
	CaughtUp bool
}

// Source reads SAC transfer and mint events to the deposit contract.
type Source interface {
	Fetch(ctx context.Context, from ledger.Cursor) (Page, error)
	Name() string
}

// RPC is the part of *rpc.Client the sources use.
type RPC interface {
	GetEvents(ctx context.Context, r rpc.GetEventsRequest) (rpc.GetEventsResult, error)
	QueryEvents(ctx context.Context, r rpc.QueryEventsRequest) (rpc.QueryEventsResult, error)
}

// topics holds the base64 XDR topic values the filters match on.
type topics struct {
	transfer, mint, contract string
}

func topicsFor(contract string) (topics, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, contract)
	if err != nil {
		return topics{}, fmt.Errorf("deposit contract %q: %w", contract, err)
	}
	var cid xdr.ContractId
	copy(cid[:], raw)
	addr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid}
	var t topics
	for _, x := range []struct {
		dst *string
		v   xdr.ScVal
	}{
		{&t.transfer, symbolVal("transfer")},
		{&t.mint, symbolVal("mint")},
		{&t.contract, xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &addr}},
	} {
		if *x.dst, err = xdr.MarshalBase64(x.v); err != nil {
			return topics{}, err
		}
	}
	return t, nil
}

func symbolVal(s string) xdr.ScVal {
	x := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &x}
}

// after drops events at or before from, in case a page overlaps the last one.
func after(events []rpc.Event, from ledger.Cursor) []rpc.Event {
	out := events[:0:0]
	for _, ev := range events {
		if from.EventID == "" && ev.Ledger >= from.Ledger || from.EventID != "" && ev.ID > from.EventID {
			out = append(out, ev)
		}
	}
	return out
}

func later(a, b ledger.Cursor) ledger.Cursor {
	if a.Before(b) {
		return b
	}
	return a
}

// GetEvents reads with the stable getEvents method. Its cursor is an event id, so a
// position is resumed exactly.
type GetEvents struct {
	rpc     RPC
	filters []rpc.GetEventsFilter
	limit   int
}

// NewGetEvents returns a getEvents source for deposits to contract.
func NewGetEvents(c RPC, contract string, limit int) (*GetEvents, error) {
	t, err := topicsFor(contract)
	if err != nil {
		return nil, err
	}
	return &GetEvents{rpc: c, limit: limit, filters: []rpc.GetEventsFilter{
		{Type: "contract", Topics: [][]string{{t.transfer, "*", t.contract, "**"}}},
		{Type: "contract", Topics: [][]string{{t.mint, t.contract, "**"}}},
	}}, nil
}

// Name implements Source.
func (g *GetEvents) Name() string { return "getEvents" }

// Fetch implements Source.
func (g *GetEvents) Fetch(ctx context.Context, from ledger.Cursor) (Page, error) {
	req := rpc.GetEventsRequest{Filters: g.filters, Limit: g.limit}
	if from.EventID != "" {
		req.Cursor = from.EventID
	} else {
		req.StartLedger = from.Ledger
	}
	res, err := g.rpc.GetEvents(ctx, req)
	if err != nil {
		return Page{}, err
	}
	page := Page{Events: after(res.Events, from), Next: from, CaughtUp: len(res.Events) < g.limit}
	if n := len(page.Events); n > 0 {
		last, err := ledger.After(page.Events[n-1].ID)
		if err != nil {
			return Page{}, err
		}
		page.Next = later(page.Next, last)
	}
	// The RPC's cursor marks how far it scanned, which can be past the last event.
	if res.Cursor != "" {
		scanned, err := ledger.After(res.Cursor)
		if err != nil {
			return Page{}, fmt.Errorf("getEvents cursor: %w", err)
		}
		page.Next = later(page.Next, scanned)
	}
	return page, nil
}

// QueryEvents reads with the beta queryEvents method. Its cursor is opaque, so it is
// kept in memory: a Fetch that continues from the last page uses it, and any other
// position starts a new scan from that position's ledger.
type QueryEvents struct {
	rpc     RPC
	filters []rpc.QueryEventsFilter
	limit   int

	mu        sync.Mutex
	opaque    string
	opaqueFor ledger.Cursor
}

// NewQueryEvents returns a queryEvents source for deposits to contract.
func NewQueryEvents(c RPC, contract string, limit int) (*QueryEvents, error) {
	t, err := topicsFor(contract)
	if err != nil {
		return nil, err
	}
	return &QueryEvents{rpc: c, limit: limit, filters: []rpc.QueryEventsFilter{
		{Type: "contract", Topic0: t.transfer, Topic2: t.contract},
		{Type: "contract", Topic0: t.mint, Topic1: t.contract},
	}}, nil
}

// Name implements Source.
func (q *QueryEvents) Name() string { return "queryEvents" }

// Fetch implements Source.
func (q *QueryEvents) Fetch(ctx context.Context, from ledger.Cursor) (Page, error) {
	q.mu.Lock()
	req := rpc.QueryEventsRequest{Limit: q.limit}
	if q.opaque != "" && q.opaqueFor == from {
		req.Cursor = q.opaque
	} else {
		req.MinLedger, req.Filters = from.Ledger, q.filters
	}
	q.mu.Unlock()

	res, err := q.rpc.QueryEvents(ctx, req)
	if err != nil {
		return Page{}, err
	}
	page := Page{
		Events:   after(res.Events, from),
		Next:     from,
		CaughtUp: res.ScanStatus == rpc.ScanWaitingForLedgers || res.ScanStatus == rpc.ScanComplete,
	}
	if n := len(page.Events); n > 0 {
		last, err := ledger.After(page.Events[n-1].ID)
		if err != nil {
			return Page{}, err
		}
		page.Next = later(page.Next, last)
	}
	// Every matching event through ScannedLedger has been delivered.
	if res.ScannedLedger+1 > page.Next.Ledger {
		page.Next = later(page.Next, ledger.Cursor{Ledger: res.ScannedLedger + 1})
	}

	q.mu.Lock()
	q.opaque, q.opaqueFor = res.Cursor, page.Next
	q.mu.Unlock()
	return page, nil
}

// Fallback uses its first source until that one reports the RPC method is missing,
// then uses the second for good. With queryEvents first and getEvents second, the
// watcher uses queryEvents where a node offers it and getEvents everywhere else.
type Fallback struct {
	primary, secondary Source
	log                *slog.Logger

	mu       sync.Mutex
	switched bool
}

// NewFallback returns a Source that tries primary, then secondary.
func NewFallback(primary, secondary Source, log *slog.Logger) *Fallback {
	return &Fallback{primary: primary, secondary: secondary, log: log}
}

// Name implements Source.
func (f *Fallback) Name() string { return f.current().Name() }

func (f *Fallback) current() Source {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.switched {
		return f.secondary
	}
	return f.primary
}

// Fetch implements Source.
func (f *Fallback) Fetch(ctx context.Context, from ledger.Cursor) (Page, error) {
	src := f.current()
	page, err := src.Fetch(ctx, from)
	if err == nil || src == f.secondary || !rpc.IsMethodNotFound(err) {
		return page, err
	}
	f.mu.Lock()
	f.switched = true
	f.mu.Unlock()
	f.log.Info("event source unavailable, falling back",
		"unavailable", f.primary.Name(), "using", f.secondary.Name(), "err", err)
	return f.secondary.Fetch(ctx, from)
}
