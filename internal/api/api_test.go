package api

import (
	"bufio"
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
	"testing"
	"testing/fstest"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/umbra"
)

const (
	contract = "CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K"
	usdcID   = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
)

func newServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	usdc, _ := asset.Parse(usdcID)
	s := &Server{
		Store: ledger.NewMemory(), Contract: contract, Network: "testnet", Passphrase: "Test SDF Network ; September 2015",
		Allow: []asset.Asset{{}, usdc}, Hub: NewHub(),
		Static: fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>Manivard</title>")}},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, srv
}

func getJSON(t *testing.T, url string, want int, out any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: %d %s, want %d", url, resp.StatusCode, b, want)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

// fixed is an Umbra that gives one verdict to everything.
type fixed struct {
	kind    umbra.Kind
	reasons []string
}

func (f fixed) Decide(context.Context, umbra.Input) umbra.Decision {
	return umbra.Decision{Verdict: umbra.Verdict{Kind: f.kind, Codes: []string{"test"}, Reasons: f.reasons, Source: umbra.SourcePolicy},
		PolicyID: "test", PolicyVersion: 1}
}

var ledgerSeq uint32

// record runs a deposit through the lifecycle, with Umbra answering v.
func record(t *testing.T, s *Server, tx string, mux uint64, a string, amount int64, v umbra.Kind, reasons ...string) ledger.Deposit {
	t.Helper()
	ledgerSeq++
	l := 6276964 + ledgerSeq
	d := ledger.Deposit{
		TxHash: tx, EventIndex: 0, EventID: fmt.Sprintf("%019d-%010d", int64(l)<<32, 0), Ledger: l,
		ClosedAt: time.Now().UTC(), Contract: contract, Asset: a,
		From: "GAS5Z4L5DFDU5C5ZOK7C4GPX5JFVIIDNGPXLDCTH7TPJOWY7HZYUFOH3", MuxID: &mux, Amount: big.NewInt(amount),
	}
	m := &lifecycle.Machine{Store: s.Store, Umbra: fixed{v, reasons}, Log: s.Log}
	got, _, err := m.Observe(context.Background(), d, ledger.Cursor{Ledger: l, EventID: d.EventID})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestUserFlow(t *testing.T) {
	s, srv := newServer(t)
	resp, err := http.Post(srv.URL+"/api/users", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var u userResponse
	_ = json.NewDecoder(resp.Body).Decode(&u)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || u.ID != "10001" || !strings.HasPrefix(u.Address, "W") || len(u.Address) != 69 {
		t.Fatalf("new user: %d %+v", resp.StatusCode, u)
	}

	if resp, err := http.Post(srv.URL+"/api/users", "application/json", nil); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("second user: %v", err)
	}
	record(t, s, strings.Repeat("a", 64), 10001, usdcID, 10_000_000, umbra.Credit, "on the allow list")
	record(t, s, strings.Repeat("b", 64), 10001, "TRAP:GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K", 50_000_000,
		umbra.Quarantine, "issuer can claw back")
	record(t, s, strings.Repeat("c", 64), 10002, "native", 5, umbra.Credit, "allow list")

	var got userResponse
	getJSON(t, srv.URL+"/api/users/10001", http.StatusOK, &got)
	if got.Address != u.Address || len(got.Balances) != 1 || got.Balances[0].Display != "1" ||
		got.Balances[0].Asset.Code != "USDC" || len(got.Deposits) != 2 {
		t.Fatalf("user: %+v", got)
	}
	if d := got.Deposits[0]; d.Verdict != "quarantine" || d.Asset.Code != "TRAP" || d.Display != "5" ||
		d.TxURL != "https://stellar.expert/explorer/testnet/tx/"+strings.Repeat("b", 64) || d.Reasons[0] != "issuer can claw back" {
		t.Fatalf("newest deposit: %+v", d)
	}

	if !got.Registered {
		t.Error("an opened account reads as not registered")
	}
	getJSON(t, srv.URL+"/api/users/3001", http.StatusNotFound, nil)

	getJSON(t, srv.URL+"/api/users/abc", http.StatusBadRequest, nil)

	var queue []Deposit
	getJSON(t, srv.URL+"/api/deposits", http.StatusOK, &queue)
	if len(queue) != 1 || queue[0].Verdict != "quarantine" || queue[0].State != "quarantined" {
		t.Fatalf("operator queue: %+v", queue)
	}
	getJSON(t, srv.URL+"/api/deposits?verdict=credit", http.StatusOK, &queue)
	if len(queue) != 2 {
		t.Fatalf("credits: %+v", queue)
	}

	var cfg configResponse
	getJSON(t, srv.URL+"/api/config", http.StatusOK, &cfg)
	if cfg.Contract != contract || len(cfg.Allow) != 2 || cfg.Allow[0].Code != "XLM" ||
		cfg.Allow[0].SAC != "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC" ||
		cfg.Allow[1].SAC != "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA" {
		t.Fatalf("config: %+v", cfg)
	}

	// An id that was never opened but received a deposit shows that deposit, marked; the
	// deposit is unattributed, so nothing is credited and the operator queue has it.
	record(t, s, strings.Repeat("d", 64), 3002, "native", 1, umbra.Credit, "native is on the allow list")
	var stray userResponse
	getJSON(t, srv.URL+"/api/users/3002", http.StatusOK, &stray)
	if stray.Registered || len(stray.Deposits) != 1 || stray.Address == "" || stray.Deposits[0].State != "unattributed" ||
		len(stray.Balances) != 0 || stray.Deposits[0].ReasonCodes[0] != "unattributed" {
		t.Fatalf("unregistered id with a deposit: %+v", stray)
	}
	getJSON(t, srv.URL+"/api/deposits", http.StatusOK, &queue)
	if len(queue) != 2 || queue[0].State != "unattributed" {
		t.Fatalf("operator queue with an unattributed deposit: %+v", queue)
	}
}

func TestPages(t *testing.T) {
	_, srv := newServer(t)
	for _, p := range []string{"/", "/u/10001", "/ops"} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(b), "<title>Manivard</title>") {
			t.Errorf("%s: %d %s", p, resp.StatusCode, b)
		}
	}
	if resp, _ := http.Get(srv.URL + "/nope"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("/nope: %d", resp.StatusCode)
	}
}

func TestQR(t *testing.T) {
	_, srv := newServer(t)
	w := "WCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2COAAAAAAAAAALXFVJA"
	resp, err := http.Get(srv.URL + "/api/qr?data=" + w)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" || !strings.HasPrefix(string(b), "<svg") {
		t.Fatalf("qr: %d %.80s", resp.StatusCode, b)
	}
	for _, bad := range []string{"", "hello", "<script>", strings.Repeat("W", 70), "w" + w[1:]} {
		if resp, _ := http.Get(srv.URL + "/api/qr?data=" + bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("qr %q: %d", bad, resp.StatusCode)
		}
	}
}

func TestEvents(t *testing.T) {
	s, srv := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	for { // wait for the connected comment, so the subscription exists
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, ": connected") {
			break
		}
	}
	user := uint64(10001)
	d := ledger.Deposit{TxHash: strings.Repeat("d", 64), MuxID: &user, Asset: "native", Amount: big.NewInt(30_000_000),
		State: lifecycle.VerificationPending}
	s.OnChange()(d) // a step on the way: not announced
	d.State, d.Verdict, d.Reasons = lifecycle.Credited, umbra.Credit, []string{"allow list"}
	s.OnChange()(d)
	var event, data string
	for data == "" {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			event = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "data: "); ok {
			data = v
		}
	}
	var got Deposit
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	if event != "deposit" || got.Display != "3" || *got.UserID != "10001" || got.State != "credited" {
		t.Fatalf("event %s %+v", event, got)
	}
}

func TestUnits(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 1: "0.0000001", 10_000_000: "1", 12_345_678: "1.2345678", 50_000_000: "5", 15_000_000: "1.5", -15_000_000: "-1.5"} {
		if got := Units(big.NewInt(in)); got != want {
			t.Errorf("Units(%d) = %s, want %s", in, got, want)
		}
	}
	big2 := new(big.Int).Lsh(big.NewInt(1), 126)
	if got := Units(big2); !strings.HasPrefix(got, "8507059173023461586584365185794.2052") {
		t.Errorf("Units(2^126) = %s", got)
	}
}

// The deposit_ref of the M2 TRAP deposit, as passed to the contract's refund on testnet
// (README, "On testnet").
func TestDepositRefMatchesTestnet(t *testing.T) {
	const tx = "2fdc08d6f0dee203716b6f1e43ee080eea5df8f48f284b53dbe238e13f1c4047"
	const want = "e3c66fa8278954e7205b62e4f090f163889388ac8755990dd2ff86d0c173cf1f"
	if got := DepositRef(tx, 0); got != want {
		t.Fatalf("DepositRef = %s, want %s", got, want)
	}
}

type pingStore struct {
	ledger.Store
	err error
}

func (p pingStore) Ping(context.Context) error { return p.err }

func TestHealthzReportsDatabase(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{{nil, 200}, {errors.New("down"), 503}} {
		s := &Server{Store: pingStore{err: tc.err}}
		rec := httptest.NewRecorder()
		s.healthz(rec, httptest.NewRequest("GET", "/healthz", nil))
		if rec.Code != tc.want {
			t.Fatalf("err=%v: got %d want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestDeadlineSkipsStreams(t *testing.T) {
	var hasDeadline = map[string]bool{}
	h := deadline(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, ok := r.Context().Deadline()
		hasDeadline[r.URL.Path] = ok
	}), time.Second, "/api/events")
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/events", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/deposits", nil))
	if hasDeadline["/api/events"] || !hasDeadline["/api/deposits"] {
		t.Fatalf("got %v", hasDeadline)
	}
}

func TestConfigReportsPolicyAndTokenStateButNeverTheToken(t *testing.T) {
	s := &Server{Store: ledger.NewMemory(), Network: "testnet", Contract: "CABC", PolicyID: "manivard-testnet", PolicyVersion: 2, PolicyHash: "abc123", OperatorToken: "super-secret-token", Log: slog.Default()}
	rec := httptest.NewRecorder()
	s.config(rec, httptest.NewRequest("GET", "/api/config", nil))
	body := rec.Body.String()
	if strings.Contains(body, "super-secret-token") {
		t.Fatalf("the operator token leaked: %s", body)
	}
	var cfg configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.OperatorToken || cfg.Policy == nil || cfg.Policy.Version != 2 || cfg.Policy.ID != "manivard-testnet" || cfg.Assistant {
		t.Fatalf("config %+v", cfg)
	}
}
