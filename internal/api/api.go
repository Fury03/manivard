// Package api serves the demo exchange: a JSON API over the ledger, a Server-Sent
// Events stream of new deposits, QR codes for W... addresses, and the web UI.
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
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/umbra"
)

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
	// Static is the web UI, served at /.
	Static fs.FS
	Log    *slog.Logger
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("POST /api/users", s.newUser)
	mux.HandleFunc("GET /api/users/{id}", s.user)
	mux.HandleFunc("GET /api/deposits", s.deposits)
	mux.HandleFunc("GET /api/qr", s.qr)
	mux.HandleFunc("GET /api/events", s.events)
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
	}
	return mux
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

// Deposit is a recorded deposit as the UI shows it.
type Deposit struct {
	TxHash     string    `json:"tx_hash"`
	TxURL      string    `json:"tx_url"`
	EventIndex uint32    `json:"event_index"`
	DepositRef string    `json:"deposit_ref"` // what the contract's refund takes
	Ledger     uint32    `json:"ledger"`
	ClosedAt   time.Time `json:"closed_at"`
	Asset      Asset     `json:"asset"`
	AssetSAC   string    `json:"asset_contract"`
	From       string    `json:"from"`
	UserID     *string   `json:"user_id"` // a string: u64 does not fit a JS number
	Amount     string    `json:"amount"`  // stroops
	Display    string    `json:"display"` // amount in units, 7 decimals trimmed
	Verdict    string    `json:"verdict"`
	Reasons    []string  `json:"reasons"`
}

func (s *Server) txURL(hash string) string {
	return "https://stellar.expert/explorer/" + s.Network + "/tx/" + hash
}

func (s *Server) depositOf(d ledger.Deposit) Deposit {
	out := Deposit{
		TxHash: d.TxHash, TxURL: s.txURL(d.TxHash), EventIndex: d.EventIndex, DepositRef: DepositRef(d.TxHash, d.EventIndex),
		Ledger: d.Ledger, ClosedAt: d.ClosedAt, Asset: assetOf(d.Asset), AssetSAC: d.AssetContract, From: d.From,
		Amount: d.Amount.String(), Display: Units(d.Amount), Verdict: string(d.Verdict), Reasons: d.Reasons,
	}
	if d.UserID != nil {
		u := strconv.FormatUint(*d.UserID, 10)
		out.UserID = &u
	}
	if out.Reasons == nil {
		out.Reasons = []string{}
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
	bal, err := s.Store.Balances(ctx, id)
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
		if d.UserID != nil && *d.UserID == id {
			out.Deposits = append(out.Deposits, s.depositOf(d))
		}
	}
	if !ok && len(out.Deposits) == 0 {
		writeError(w, http.StatusNotFound, fmt.Sprintf("there is no account %d on this exchange", id))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// deposits lists deposits for the operator: ?verdict=hold,quarantine (default), newest first.
func (s *Server) deposits(w http.ResponseWriter, r *http.Request) {
	want := map[string]bool{}
	for _, v := range strings.Split(r.URL.Query().Get("verdict"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			want[v] = true
		}
	}
	if len(want) == 0 {
		want[string(umbra.Hold)], want[string(umbra.Quarantine)] = true, true
	}
	all, err := s.Store.Deposits(r.Context())
	if err != nil {
		s.fail(w, r, "read deposits", err)
		return
	}
	out := []Deposit{}
	for _, d := range slices.Backward(all) {
		if want[string(d.Verdict)] {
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
