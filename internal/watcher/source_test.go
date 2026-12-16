package watcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/rpc"
)

// fakeRPC answers JSON-RPC calls with canned results and records each request's params.
type fakeRPC struct {
	mu      sync.Mutex
	calls   []call
	answers map[string][]any // method -> results to return in turn; an *rpc.Error is sent as the error
}

type call struct {
	Method string
	Params map[string]any
}

func (f *fakeRPC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     int64          `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	body, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, call{req.Method, req.Params})
	var ans any = &rpc.Error{Code: -32601, Message: "method not found"}
	if q := f.answers[req.Method]; len(q) > 0 {
		ans, f.answers[req.Method] = q[0], q[1:]
	}
	f.mu.Unlock()
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if e, ok := ans.(*rpc.Error); ok {
		out["error"] = e
	} else {
		out["result"] = ans
	}
	_ = json.NewEncoder(w).Encode(out)
}

func serve(t *testing.T, f *fakeRPC) *rpc.Client {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return rpc.New(srv.URL, srv.Client())
}

func TestGetEventsSource(t *testing.T) {
	e1 := transfer(t, 1000, 0, "aa", usdc, demoContract, 1, 5)
	e2 := transfer(t, 1002, 1, "bb", usdc, demoContract, 2, 6)
	f := &fakeRPC{answers: map[string][]any{"getEvents": {
		// First page: full, so not caught up.
		rpc.GetEventsResult{Events: []rpc.Event{e1, e2}, Cursor: e2.ID},
		// Second page: the RPC re-sends e2 and has scanned to ledger 1500.
		rpc.GetEventsResult{Events: []rpc.Event{e2}, Cursor: fmt.Sprintf("%019d-4294967295", int64(1500)<<32)},
	}}}
	src, err := NewGetEvents(serve(t, f), demoContract, 2)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	p, err := src.Fetch(ctx, ledger.Cursor{Ledger: 900})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Events) != 2 || p.CaughtUp || p.Next.EventID != e2.ID {
		t.Fatalf("first page %+v", p)
	}
	if got := f.calls[0].Params["startLedger"]; got != float64(900) {
		t.Errorf("first call startLedger %v, want 900", got)
	}
	raw, _ := json.Marshal(f.calls[0].Params["filters"])
	var got []rpc.GetEventsFilter
	_ = json.Unmarshal(raw, &got)
	filters, _ := json.Marshal(got)
	tp, _ := topicsFor(demoContract)
	want, _ := json.Marshal([]rpc.GetEventsFilter{
		{Type: "contract", Topics: [][]string{{tp.transfer, "*", tp.contract, "**"}}},
		{Type: "contract", Topics: [][]string{{tp.mint, tp.contract, "**"}}},
	})
	if string(filters) != string(want) {
		t.Errorf("filters\n got %s\nwant %s", filters, want)
	}

	p, err = src.Fetch(ctx, p.Next)
	if err != nil {
		t.Fatal(err)
	}
	pag, _ := f.calls[1].Params["pagination"].(map[string]any)
	if pag["cursor"] != e2.ID || f.calls[1].Params["startLedger"] != nil {
		t.Errorf("second call params %v, want cursor %s and no startLedger", f.calls[1].Params, e2.ID)
	}
	if len(p.Events) != 0 || !p.CaughtUp || p.Next.Ledger != 1500 {
		t.Fatalf("second page %+v, want no events, caught up, next at ledger 1500", p)
	}
}

func TestQueryEventsSource(t *testing.T) {
	e1 := transfer(t, 1000, 0, "aa", usdc, demoContract, 1, 5)
	f := &fakeRPC{answers: map[string][]any{"queryEvents": {
		rpc.QueryEventsResult{Events: []rpc.Event{e1}, Cursor: "opaque-1", ScanStatus: rpc.ScanHasMore, ScannedLedger: 1100},
		rpc.QueryEventsResult{Cursor: "opaque-2", ScanStatus: rpc.ScanWaitingForLedgers, ScannedLedger: 1200},
		rpc.QueryEventsResult{ScanStatus: rpc.ScanWaitingForLedgers, ScannedLedger: 1200},
	}}}
	src, err := NewQueryEvents(serve(t, f), demoContract, 10)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := src.Fetch(ctx, ledger.Cursor{Ledger: 900})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Events) != 1 || p.CaughtUp || p.Next != (ledger.Cursor{Ledger: 1101}) {
		t.Fatalf("first page %+v", p)
	}
	if f.calls[0].Params["minLedger"] != float64(900) || f.calls[0].Params["order"] != "asc" {
		t.Errorf("first call %v", f.calls[0].Params)
	}

	// Continuing from where the last page ended reuses the opaque cursor.
	p, err = src.Fetch(ctx, p.Next)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls[1].Params["cursor"] != "opaque-1" || f.calls[1].Params["filters"] != nil {
		t.Errorf("second call %v, want cursor opaque-1 only", f.calls[1].Params)
	}
	if !p.CaughtUp || p.Next != (ledger.Cursor{Ledger: 1201}) {
		t.Fatalf("second page %+v", p)
	}

	// Any other position (a restart, a rewind) starts a new scan there.
	if _, err := src.Fetch(ctx, ledger.Cursor{Ledger: 950}); err != nil {
		t.Fatal(err)
	}
	if f.calls[2].Params["cursor"] != nil || f.calls[2].Params["minLedger"] != float64(950) {
		t.Errorf("third call %v, want a new scan from 950", f.calls[2].Params)
	}
}

func TestFallbackSwitchesOnMethodNotFound(t *testing.T) {
	// No queryEvents answers: the fake returns -32601, as the public testnet RPC does.
	f := &fakeRPC{answers: map[string][]any{"getEvents": {
		rpc.GetEventsResult{}, rpc.GetEventsResult{},
	}}}
	c := serve(t, f)
	q, _ := NewQueryEvents(c, demoContract, 10)
	g, _ := NewGetEvents(c, demoContract, 10)
	fb := NewFallback(q, g, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if fb.Name() != "queryEvents" {
		t.Fatalf("starts on %s", fb.Name())
	}
	for i := 0; i < 2; i++ {
		if _, err := fb.Fetch(context.Background(), ledger.Cursor{Ledger: 900}); err != nil {
			t.Fatal(err)
		}
	}
	var methods []string
	for _, c := range f.calls {
		methods = append(methods, c.Method)
	}
	if fb.Name() != "getEvents" || len(methods) != 3 || methods[0] != "queryEvents" || methods[2] != "getEvents" {
		t.Fatalf("on %s after calls %v, want queryEvents once then getEvents", fb.Name(), methods)
	}
}

func TestFallbackKeepsOtherErrors(t *testing.T) {
	f := &fakeRPC{answers: map[string][]any{"queryEvents": {&rpc.Error{Code: -32600, Message: "bad"}}}}
	c := serve(t, f)
	q, _ := NewQueryEvents(c, demoContract, 10)
	g, _ := NewGetEvents(c, demoContract, 10)
	fb := NewFallback(q, g, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := fb.Fetch(context.Background(), ledger.Cursor{Ledger: 900}); err == nil {
		t.Fatal("want the queryEvents error")
	}
	if fb.Name() != "queryEvents" || len(f.calls) != 1 {
		t.Fatalf("switched on a non-missing-method error: %s, %d calls", fb.Name(), len(f.calls))
	}
}
