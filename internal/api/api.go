// Package api serves Manivard's HTTP API (/v1: payment intents, deposits and webhooks), the demo
// exchange's JSON API over the ledger, a Server-Sent Events stream of deposits, QR codes
// for W... addresses, and the web UI.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/address"
	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/intelligence"
	"github.com/Fury03/manivard/internal/intelligence/assistant"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/reconciliation"
)

// waiting are the states the operator's queue shows by default.
var waiting = []lifecycle.State{lifecycle.Held, lifecycle.Quarantined, lifecycle.Unattributed,
	lifecycle.CreditFailed, lifecycle.ReconciliationRequired}

// Server serves one deposit contract.
type Server struct {
	Store    ledger.Store
	Contract string
	// Network is "testnet" or "public"; it picks the explorer links.
	Network string
	// Passphrase is the network passphrase, for deriving SAC ids.
	Passphrase string
	// Allow is the asset allow list Umbra credits, shown in the UI.
	Allow []asset.Asset
	Hub   *Hub
	// Pay builds and relays wallet deposits; nil turns the wallet send off.
	Pay Payer
	// Demo sends assets Umbra should refuse, on request; nil turns it off.
	Demo Demoer
	// WakeDispatcher, if set, starts a webhook round early (after a retry).
	WakeDispatcher func()
	// Machine, if set, records refunds an operator made on chain.
	Machine *lifecycle.Machine
	// Chain, if set, confirms a reported refund or sweep against the contract's own events
	// before it is recorded; nil records the transaction hash as given.
	Chain ChainConfirmer
	// OperatorToken, if set, is required (as a bearer token) to record a refund or a sweep.
	// Empty leaves those routes open, which is only for local runs.
	OperatorToken string
	// Assistant answers free-form questions and rewords explanations; nil or without a key
	// turns those two off and nothing else.
	Assistant *assistant.Assistant
	// IntelConfig sets the anomaly rules' windows and thresholds; zero values use the defaults.
	IntelConfig intelligence.Config
	// Reconciler, if set, serves the reconciliation endpoints.
	Reconciler *reconciliation.Reconciler
	// PolicyID, PolicyVersion and PolicyHash name the Umbra policy in force; the Developers page shows them.
	PolicyID      string
	PolicyVersion int
	PolicyHash    string
	// Static is the web UI, served at /.
	Static fs.FS
	Log    *slog.Logger
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("POST /api/users", s.newUser)
	mux.HandleFunc("GET /api/users/{id}", s.user)
	mux.HandleFunc("GET /api/deposits", s.deposits)
	mux.HandleFunc("GET /api/qr", s.qr)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("POST /v1/deposits/{id}/refund", s.operator(s.recordRefund))
	mux.HandleFunc("GET /v1/treasury", s.treasury)
	mux.HandleFunc("POST /v1/treasury/sweeps", s.operator(s.recordSweep))
	mux.HandleFunc("GET /v1/intelligence/overview", s.intelOverview)
	mux.HandleFunc("GET /v1/intelligence/anomalies", s.intelAnomalies)
	mux.HandleFunc("GET /v1/intelligence/explain/{id}", s.intelExplain)
	mux.HandleFunc("GET /v1/intelligence/tools", s.intelTools)
	mux.HandleFunc("POST /v1/intelligence/ask", s.operator(s.intelAsk))
	mux.HandleFunc("GET /v1/reconciliation-tasks", s.listTasks)
	mux.HandleFunc("POST /v1/reconciliation/run", s.runReconciliation)
	mux.HandleFunc("POST /v1/payment-intents", s.createIntent)
	mux.HandleFunc("GET /v1/payment-intents", s.listIntents)
	mux.HandleFunc("GET /v1/payment-intents/{id}", s.getIntent)
	mux.HandleFunc("GET /v1/deposits/{id}", s.getDeposit)
	mux.HandleFunc("POST /v1/webhook-subscriptions", s.createSubscription)
	mux.HandleFunc("GET /v1/webhook-subscriptions", s.listSubscriptions)
	mux.HandleFunc("GET /v1/webhook-subscriptions/{id}", s.getSubscription)
	mux.HandleFunc("DELETE /v1/webhook-subscriptions/{id}", s.disableSubscription)
	mux.HandleFunc("GET /v1/webhook-deliveries", s.listDeliveries)
	mux.HandleFunc("GET /v1/webhook-deliveries/{id}", s.getDelivery)
	mux.HandleFunc("POST /v1/webhook-deliveries/{id}/retry", s.retryDelivery)
	if s.Pay != nil {
		mux.HandleFunc("POST /api/pay/build", s.payBuild)
		mux.HandleFunc("POST /api/pay/submit", s.paySubmit)
	}
	if s.Demo != nil {
		mux.HandleFunc("POST /api/demo/send", s.demoSend)
	}
	if s.Static != nil {
		files := http.FileServerFS(s.Static)
		mux.Handle("GET /static/", files)
		// The app's own routes all load the same page; the script reads the path.
		mux.HandleFunc("GET /{$}", s.page)
		mux.HandleFunc("GET /u/{id}", s.page)
		mux.HandleFunc("GET /ops", s.page)
		mux.HandleFunc("GET /ops/{path...}", s.page)
	}
	return deadline(mux, requestTimeout, "/api/events")
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, s.Static, "index.html")
}

// Asset is an asset as the UI shows it.
type Asset struct {
	ID     string `json:"id"` // "native" or "CODE:ISSUER"
	Code   string `json:"code"`
	Issuer string `json:"issuer,omitempty"`
	SAC    string `json:"sac,omitempty"` // set in /api/config only
}

func assetOf(id string) Asset {
	a, err := asset.Parse(id)
	if err != nil {
		return Asset{ID: id, Code: id}
	}
	if a.IsNative() {
		return Asset{ID: id, Code: "XLM"}
	}
	return Asset{ID: id, Code: a.Code, Issuer: a.Issuer}
}

// Deposit is a recorded deposit as the API and UI show it.
type Deposit struct {
	ID         int64     `json:"id"`
	State      string    `json:"state"`
	TxHash     string    `json:"tx_hash"`
	TxURL      string    `json:"tx_url"`
	EventIndex uint32    `json:"event_index"`
	DepositRef string    `json:"deposit_ref"` // what the contract's refund takes
	Ledger     uint32    `json:"ledger"`
	ClosedAt   time.Time `json:"closed_at"`
	Asset      Asset     `json:"asset"`
	AssetSAC   string    `json:"asset_contract"`
	From       string    `json:"from"`
	// UserID is the mux id of the W... address, as a string: a u64 does not fit a JS number.
	UserID      *string  `json:"user_id"`
	CustomerID  string   `json:"customer_id,omitempty"`
	IntentID    string   `json:"intent_id,omitempty"`
	IntentMatch string   `json:"intent_match,omitempty"`
	Amount      string   `json:"amount"`  // stroops
	Display     string   `json:"display"` // amount in units, 7 decimals trimmed
	Verdict     string   `json:"verdict"` // the latest Umbra decision; empty if Umbra never saw it
	ReasonCodes []string `json:"reason_codes"`
	Reasons     []string `json:"reasons"`
	Policy      string   `json:"policy,omitempty"` // "id vN" of the policy that decided
}

func (s *Server) txURL(hash string) string {
	return "https://stellar.expert/explorer/" + s.Network + "/tx/" + hash
}

func (s *Server) depositOf(d ledger.Deposit) Deposit {
	out := Deposit{
		ID: d.ID, State: string(d.State), TxHash: d.TxHash, TxURL: s.txURL(d.TxHash), EventIndex: d.EventIndex,
		DepositRef: DepositRef(d.TxHash, d.EventIndex), Ledger: d.Ledger, ClosedAt: d.ClosedAt, Asset: assetOf(d.Asset),
		AssetSAC: d.AssetContract, From: d.From, CustomerID: d.CustomerID, IntentID: d.IntentID, IntentMatch: string(d.Match),
		Amount: d.Amount.String(), Display: Units(d.Amount), Verdict: string(d.Verdict), ReasonCodes: d.ReasonCodes,
		Reasons: d.Reasons,
	}
	if d.PolicyID != "" {
		out.Policy = fmt.Sprintf("%s v%d", d.PolicyID, d.PolicyVersion)
	}
	if d.MuxID != nil {
		u := strconv.FormatUint(*d.MuxID, 10)
		out.UserID = &u
	}
	if out.Reasons == nil {
		out.Reasons = []string{}
	}
	if out.ReasonCodes == nil {
		out.ReasonCodes = []string{}
	}
	return out
}

// DepositRef is sha256(tx hash bytes || event index as 4 big-endian bytes), in hex: the
// reference the deposit contract's refund takes.
func DepositRef(txHash string, index uint32) string {
	raw, err := hex.DecodeString(txHash)
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write(raw)
	_ = binary.Write(h, binary.BigEndian, index)
	return hex.EncodeToString(h.Sum(nil))
}

// Units formats stroops as units with up to 7 decimals, trailing zeros dropped.
func Units(stroops *big.Int) string {
	if stroops == nil {
		return "0"
	}
	q, r := new(big.Int).QuoRem(new(big.Int).Abs(stroops), big.NewInt(10_000_000), new(big.Int))
	s := q.String()
	if r.Sign() != 0 {
		s += "." + strings.TrimRight(fmt.Sprintf("%07d", r.Int64()), "0")
	}
	if stroops.Sign() < 0 {
		s = "-" + s
	}
	return s
}

type configResponse struct {
	Contract    string  `json:"contract"`
	ContractURL string  `json:"contract_url"`
	Network     string  `json:"network"`
	Allow       []Asset `json:"allow"`
	Passphrase  string  `json:"network_passphrase"`
	// Wallet says whether /api/pay is on, so the page can offer a wallet send.
	Wallet bool `json:"wallet"`
	// Demo lists the assets /api/demo/send can send; empty when it is off.
	Demo []demoAsset `json:"demo"`
	// Policy is the Umbra policy in force. Never set when the server was built without one.
	Policy *policyInfo `json:"policy,omitempty"`
	// OperatorToken says whether the operator routes demand a token (the token itself is never sent);
	// Assistant says whether the intelligence assistant has a key.
	OperatorToken bool `json:"operator_token"`
	Assistant     bool `json:"assistant"`
}

type policyInfo struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Hash    string `json:"hash"`
}

type demoAsset struct {
	Asset
	Display string `json:"display"` // amount per send, in units
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	c := configResponse{
		Contract: s.Contract, Network: s.Network, Passphrase: s.Passphrase, Wallet: s.Pay != nil,
		ContractURL: "https://stellar.expert/explorer/" + s.Network + "/contract/" + s.Contract,
	}
	for _, a := range s.Allow {
		x := assetOf(a.String())
		if sac, err := a.ContractID(s.Passphrase); err == nil {
			x.SAC = sac
		}
		c.Allow = append(c.Allow, x)
	}
	if s.PolicyID != "" {
		c.Policy = &policyInfo{ID: s.PolicyID, Version: s.PolicyVersion, Hash: s.PolicyHash}
	}
	c.OperatorToken = s.OperatorToken != ""
	c.Assistant = s.Assistant != nil
	c.Demo = []demoAsset{}
	if s.Demo != nil {
		for _, a := range s.Demo.Assets() {
			c.Demo = append(c.Demo, demoAsset{
				Asset:   Asset{ID: a.Code + ":" + a.Issuer, Code: a.Code, Issuer: a.Issuer, SAC: a.SAC},
				Display: Units(big.NewInt(a.Amount)),
			})
		}
	}
	writeJSON(w, http.StatusOK, c)
}

type userResponse struct {
	ID string `json:"id"`
	// Registered is false for a W... address that received deposits but was never opened as
	// an account here (ids used before the accounts table, or sent to by mistake).
	Registered bool      `json:"registered"`
	Address    string    `json:"address"`
	Balances   []balance `json:"balances"`
	Deposits   []Deposit `json:"deposits"` // newest first
}

type balance struct {
	Asset   Asset  `json:"asset"`
	Amount  string `json:"amount"`
	Display string `json:"display"`
}

func (s *Server) newUser(w http.ResponseWriter, r *http.Request) {
	id, err := s.Store.NewUser(r.Context())
	if err != nil {
		s.fail(w, r, "create user", err)
		return
	}
	addr, err := address.Derive(s.Contract, id)
	if err != nil {
		s.fail(w, r, "derive address", err)
		return
	}
	writeJSON(w, http.StatusCreated, userResponse{ID: strconv.FormatUint(id, 10), Registered: true, Address: addr,
		Balances: []balance{}, Deposits: []Deposit{}})
}

func (s *Server) user(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "a user id is a whole number")
		return
	}
	ok, err := s.Store.UserExists(ctx, id)
	if err != nil {
		s.fail(w, r, "read user", err)
		return
	}
	addr, err := address.Derive(s.Contract, id)
	if err != nil {
		s.fail(w, r, "derive address", err)
		return
	}
	bal, err := s.Store.Balances(ctx, strconv.FormatUint(id, 10))
	if err != nil {
		s.fail(w, r, "read balances", err)
		return
	}
	all, err := s.Store.Deposits(ctx)
	if err != nil {
		s.fail(w, r, "read deposits", err)
		return
	}
	out := userResponse{ID: strconv.FormatUint(id, 10), Registered: ok, Address: addr, Balances: []balance{}, Deposits: []Deposit{}}
	for a, amt := range bal {
		out.Balances = append(out.Balances, balance{Asset: assetOf(a), Amount: amt.String(), Display: Units(amt)})
	}
	slices.SortFunc(out.Balances, func(x, y balance) int { return strings.Compare(x.Asset.ID, y.Asset.ID) })
	for _, d := range slices.Backward(all) {
		if d.MuxID != nil && *d.MuxID == id {
			out.Deposits = append(out.Deposits, s.depositOf(d))
		}
	}
	if !ok && len(out.Deposits) == 0 {
		writeError(w, http.StatusNotFound, fmt.Sprintf("there is no account %d on this exchange", id))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// deposits lists deposits for the operator, newest first: ?state=held,quarantined
// (lifecycle states) or ?verdict=hold,quarantine (Umbra's latest decision). With
// neither, the deposits waiting for a person: held, quarantined, unattributed, failed
// credits and those sent to reconciliation.
func (s *Server) deposits(w http.ResponseWriter, r *http.Request) {
	list := func(name string) map[string]bool {
		want := map[string]bool{}
		for _, v := range strings.Split(r.URL.Query().Get(name), ",") {
			if v = strings.TrimSpace(v); v != "" {
				want[v] = true
			}
		}
		return want
	}
	states, verdicts := list("state"), list("verdict")
	everything := states["all"]
	if len(states) == 0 && len(verdicts) == 0 {
		for _, st := range waiting {
			states[string(st)] = true
		}
	}
	all, err := s.Store.Deposits(r.Context())
	if err != nil {
		s.fail(w, r, "read deposits", err)
		return
	}
	out := []Deposit{}
	for _, d := range slices.Backward(all) {
		if everything || states[string(d.State)] || verdicts[string(d.Verdict)] {
			out = append(out, s.depositOf(d))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	s.Log.Error("api: "+what, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "could not "+what+"; the server log has the details")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// requestTimeout bounds every request except the event stream, so a stalled database
// cannot hold a handler forever.
const requestTimeout = 30 * time.Second

// deadline gives each request a context that expires after d. Paths in skip are long-lived
// streams and keep the server's own context.
func deadline(next http.Handler, d time.Duration, skip ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range skip {
			if r.URL.Path == p {
				next.ServeHTTP(w, r)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// pinger is implemented by stores that can check their database connection.
type pinger interface {
	Ping(ctx context.Context) error
}

// healthz answers 200 when the database answers within three seconds, otherwise 503.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if p, ok := s.Store.(pinger); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := p.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	_, _ = w.Write([]byte("ok"))
}
