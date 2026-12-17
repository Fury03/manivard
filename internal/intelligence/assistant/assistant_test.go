package assistant_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/cursor"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/intelligence"
	"github.com/Fury03/manivard/internal/intelligence/assistant"
	"github.com/Fury03/manivard/internal/intelligence/tools"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/umbra"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"

func seeded(t *testing.T) (*ledger.Memory, lifecycle.Deposit) {
	t.Helper()
	st := ledger.NewMemory()
	ctx := context.Background()
	st.NewUser(ctx)
	p, _ := umbra.LoadPolicy("manivard-testnet", 2)
	m := &lifecycle.Machine{Store: st, Umbra: umbra.New(p, nil, nil), Log: slog.New(slog.DiscardHandler)}
	mux := uint64(10001)
	d := lifecycle.Deposit{TxHash: fmt.Sprintf("%064x", 78), EventID: fmt.Sprintf("%019d-%010d", int64(9901)<<32, 0), Ledger: 9901,
		ClosedAt: time.Now().UTC(), Contract: "CCE6", Asset: usdc, AssetContract: "CSAC", From: "GAS5QWERTYUIOP", Amount: big.NewInt(10_000_000), MuxID: &mux}
	got, _, err := m.Observe(ctx, d, cursor.Cursor{Ledger: d.Ledger, EventID: d.EventID})
	if err != nil {
		t.Fatal(err)
	}
	return st, got
}

// fakeAPI plays the Messages API: each call gets the next scripted reply, and the requests
// are kept so a test can check what was sent.
type fakeAPI struct {
	mu      sync.Mutex
	replies []string
	reqs    []map[string]any
	keys    []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var req map[string]any
	_ = json.Unmarshal(b, &req)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	f.keys = append(f.keys, r.Header.Get("x-api-key"))
	reply := f.replies[min(len(f.reqs)-1, len(f.replies)-1)]
	w.Header().Set("content-type", "application/json")
	_, _ = io.WriteString(w, reply)
}

func toolUse(id, name, input string) string {
	return fmt.Sprintf(`{"stop_reason":"tool_use","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}]}`, id, name, input)
}

func say(text string) string {
	j, _ := json.Marshal(text)
	return fmt.Sprintf(`{"stop_reason":"end_turn","content":[{"type":"text","text":%s}]}`, j)
}

func newAssistant(st *ledger.Memory, f *fakeAPI) (*assistant.Assistant, func()) {
	srv := httptest.NewServer(f)
	return &assistant.Assistant{Cat: &tools.Catalogue{R: st}, LLM: &assistant.Client{Key: "test-key", BaseURL: srv.URL, HTTP: srv.Client()}}, srv.Close
}

func TestAskCitesWhatToolsReturned(t *testing.T) {
	st, d := seeded(t)
	f := &fakeAPI{replies: []string{
		toolUse("tu_1", "explain_deposit", fmt.Sprintf(`{"deposit_id":%d}`, d.ID)),
		say(fmt.Sprintf("Deposit %d was credited under policy manivard-testnet version 2 [deposit:%d]. It also moved the invented record [deposit:999].", d.ID, d.ID)),
		say(fmt.Sprintf("Deposit %d was credited [deposit:%d] and the invented [entry:777] stays.", d.ID, d.ID)),
	}}
	a, stop := newAssistant(st, f)
	defer stop()
	ans, err := a.Ask(context.Background(), "What happened to the deposit?")
	if err != nil {
		t.Fatal(err)
	}
	if len(ans.Calls) != 1 || ans.Calls[0].Name != "explain_deposit" {
		t.Errorf("calls %+v", ans.Calls)
	}
	if strings.Contains(ans.Text, "999") || strings.Contains(ans.Text, "777") {
		t.Errorf("an invented citation survived: %q", ans.Text)
	}
	if len(ans.Dropped) != 1 || ans.Dropped[0] != "entry:777" {
		t.Errorf("dropped %v, want entry:777 (the model was told once, then it was removed)", ans.Dropped)
	}
	for _, c := range ans.Cites {
		if c.String() != fmt.Sprintf("deposit:%d", d.ID) {
			t.Errorf("cited %s, which no tool returned", c)
		}
	}
	if len(ans.Cites) != 1 {
		t.Errorf("cites %v, want the one real deposit", ans.Cites)
	}
	// The tools, not SQL, were what the model was given; the key went in the header only.
	first := f.reqs[0]
	if got := len(first["tools"].([]any)); got != len(tools.List()) {
		t.Errorf("sent %d tools, catalogue has %d", got, len(tools.List()))
	}
	for _, k := range f.keys {
		if k != "test-key" {
			t.Errorf("key header %q", k)
		}
	}
	raw, _ := json.Marshal(f.reqs)
	if strings.Contains(string(raw), "test-key") {
		t.Error("the key was sent inside a request body")
	}
}

func TestNoKeyStillWorksExceptQuestions(t *testing.T) {
	st, d := seeded(t)
	var none *assistant.Assistant
	if none.Enabled() {
		t.Error("a nil assistant is enabled")
	}
	off := &assistant.Assistant{Cat: &tools.Catalogue{R: st}}
	if off.Enabled() {
		t.Error("an assistant without a key is enabled")
	}
	if _, err := off.Ask(context.Background(), "hello"); !errors.Is(err, assistant.ErrDisabled) {
		t.Errorf("Ask without a key: %v", err)
	}
	ex, err := intelligence.Explain(context.Background(), st, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := off.Rephrase(context.Background(), ex); !errors.Is(err, assistant.ErrDisabled) || got.Text != ex.Text || got.Rephrased {
		t.Errorf("Rephrase without a key: %v, rephrased %v", err, got.Rephrased)
	}
	// Everything deterministic works with no assistant at all.
	cat := &tools.Catalogue{R: st}
	if _, err := cat.Call(context.Background(), "list_anomalies", nil); err != nil {
		t.Error(err)
	}
	if ex.Text == "" || len(ex.Cites) == 0 {
		t.Error("the deterministic explanation is empty")
	}
}

func TestRephraseKeepsOnlyKnownCitations(t *testing.T) {
	st, d := seeded(t)
	ex, _ := intelligence.Explain(context.Background(), st, d.ID)
	good := fmt.Sprintf("The deposit was credited [deposit:%d].", d.ID)
	f := &fakeAPI{replies: []string{say(good)}}
	a, stop := newAssistant(st, f)
	defer stop()
	got, err := a.Rephrase(context.Background(), ex)
	if err != nil || !got.Rephrased || got.Text != good {
		t.Fatalf("rephrase: %+v, %v", got, err)
	}
	if got.Summary != ex.Summary || len(got.Facts) != len(ex.Facts) {
		t.Error("rewording changed the facts")
	}
	for _, bad := range []string{"The deposit was credited.", "Credited [deposit:424242]."} {
		f2 := &fakeAPI{replies: []string{say(bad)}}
		a2, stop2 := newAssistant(st, f2)
		got, err := a2.Rephrase(context.Background(), ex)
		stop2()
		if !errors.Is(err, assistant.ErrRephraseRejected) || got.Rephrased || got.Text != ex.Text {
			t.Errorf("%q: %v, rephrased %v", bad, err, got.Rephrased)
		}
	}
}

// A model that thinks sends thinking blocks with its tool calls and rejects the next turn unless they
// come back unchanged. The first live run against the real API failed on exactly this.
func TestThinkingBlocksGoBackWithToolResults(t *testing.T) {
	st, d := seeded(t)
	thinking := fmt.Sprintf(`{"stop_reason":"tool_use","content":[{"type":"thinking","thinking":"check it","signature":"sig-abc"},{"type":"tool_use","id":"tu_1","name":"explain_deposit","input":{"deposit_id":%d}}]}`, d.ID)
	f := &fakeAPI{replies: []string{thinking, say(fmt.Sprintf("Credited [deposit:%d].", d.ID))}}
	a, stop := newAssistant(st, f)
	defer stop()
	if _, err := a.Ask(context.Background(), "What happened?"); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(f.reqs[1]["messages"])
	if !strings.Contains(string(raw), `"thinking":"check it"`) || !strings.Contains(string(raw), `"signature":"sig-abc"`) {
		t.Errorf("the thinking block was not sent back with the tool result: %s", raw)
	}
}
