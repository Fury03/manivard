package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/address"
	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/umbra"
)

type intentRequest struct {
	CustomerID string `json:"customer_id"`
	OrderID    string `json:"order_id"`
	Asset      string `json:"asset"`
	Amount     string `json:"amount"`
	ExpiresAt  string `json:"expires_at"`
}

// Intent is a payment intent as the API shows it.
type Intent struct {
	ID              string     `json:"id"`
	Status          string     `json:"status"`
	CustomerID      string     `json:"customer_id"`
	OrderID         string     `json:"order_id"`
	Asset           Asset      `json:"asset"`
	Amount          string     `json:"amount"` // stroops
	Display         string     `json:"display"`
	Received        string     `json:"received"`
	ReceivedDisplay string     `json:"received_display"`
	MuxID           string     `json:"mux_id"`
	Address         string     `json:"address"` // the intent's own W... address
	ExpiresAt       time.Time  `json:"expires_at"`
	CreatedAt       time.Time  `json:"created_at"`
	PaidAt          *time.Time `json:"paid_at"`
	Deposits        []Deposit  `json:"deposits"`
}

func (s *Server) intentOf(in intents.Intent, deposits []Deposit) (Intent, error) {
	addr, err := address.Derive(s.Contract, in.MuxID)
	if err != nil {
		return Intent{}, err
	}
	status := in.Status
	// The runner marks expiries every few seconds; never show one as open past its deadline.
	if (status == intents.Open || status == intents.PartiallyPaid) && time.Now().After(in.ExpiresAt) {
		status = intents.Expired
	}
	if deposits == nil {
		deposits = []Deposit{}
	}
	return Intent{
		ID: in.ID, Status: string(status), CustomerID: in.CustomerID, OrderID: in.OrderID, Asset: assetOf(in.Asset),
		Amount: in.Amount.String(), Display: Units(in.Amount), Received: in.Received.String(),
		ReceivedDisplay: Units(in.Received), MuxID: strconv.FormatUint(in.MuxID, 10), Address: addr,
		ExpiresAt: in.ExpiresAt, CreatedAt: in.CreatedAt, PaidAt: in.PaidAt, Deposits: deposits,
	}, nil
}

// createIntent is POST /v1/payment-intents.
func (s *Server) createIntent(w http.ResponseWriter, r *http.Request) {
	var req intentRequest
	if !readJSON(w, r, &req) {
		return
	}
	ir := intents.Request{CustomerID: req.CustomerID, OrderID: req.OrderID, Asset: req.Asset, Amount: req.Amount}
	if req.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, req.ExpiresAt)
		if err != nil {
			writeError(w, http.StatusBadRequest, "expires_at must be an RFC 3339 time, such as 2026-12-20T18:00:00Z")
			return
		}
		ir.ExpiresAt = &t
	}
	in, err := intents.New(ir, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), intents.ErrInvalid.Error()+": "))
		return
	}
	if in, err = s.Store.CreateIntent(r.Context(), in); errors.Is(err, intents.ErrDuplicateOrder) {
		writeError(w, http.StatusConflict, err.Error()+"; fetch the existing one, or use another order_id")
		return
	} else if err != nil {
		s.fail(w, r, "create the payment intent", err)
		return
	}
	out, err := s.intentOf(in, nil)
	if err != nil {
		s.fail(w, r, "derive the intent's address", err)
		return
	}
	w.Header().Set("Location", "/v1/payment-intents/"+in.ID)
	writeJSON(w, http.StatusCreated, out)
}

// listIntents is GET /v1/payment-intents: every intent, newest first, with the amount
// received so far and no deposit list (read one intent for that).
func (s *Server) listIntents(w http.ResponseWriter, r *http.Request) {
	all, err := s.Store.Intents(r.Context())
	if err != nil {
		s.fail(w, r, "read the payment intents", err)
		return
	}
	out := []Intent{}
	for _, in := range all {
		x, err := s.intentOf(in, nil)
		if err != nil {
			s.fail(w, r, "derive an intent's address", err)
			return
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"payment_intents": out})
}

// getIntent is GET /v1/payment-intents/{id}.
func (s *Server) getIntent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	in, err := s.Store.Intent(ctx, r.PathValue("id"))
	if errors.Is(err, lifecycle.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no payment intent "+r.PathValue("id"))
		return
	}
	if err != nil {
		s.fail(w, r, "read the payment intent", err)
		return
	}
	ds, err := s.Store.IntentDeposits(ctx, in.ID)
	if err != nil {
		s.fail(w, r, "read the intent's deposits", err)
		return
	}
	var deposits []Deposit
	for _, d := range ds {
		deposits = append(deposits, s.depositOf(d))
	}
	out, err := s.intentOf(in, deposits)
	if err != nil {
		s.fail(w, r, "derive the intent's address", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type transition struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type line struct {
	Account string `json:"account"`
	Side    string `json:"side"`
	Amount  string `json:"amount"`
	Display string `json:"display"`
}

type entry struct {
	ID            int64     `json:"id"`
	Kind          string    `json:"kind"`
	Asset         Asset     `json:"asset"`
	Memo          string    `json:"memo"`
	DecisionID    int64     `json:"decision_id,omitempty"`
	PolicyID      string    `json:"policy_id,omitempty"`
	PolicyVersion int       `json:"policy_version,omitempty"`
	Lines         []line    `json:"lines"`
	CreatedAt     time.Time `json:"created_at"`
}

type decision struct {
	ID int64 `json:"id"`
	umbra.Decision
}

type depositDetail struct {
	Deposit     Deposit      `json:"deposit"`
	Transitions []transition `json:"transitions"`
	Decisions   []decision   `json:"decisions"`
	Entries     []entry      `json:"entries"`
	Webhooks    []Delivery   `json:"webhooks"`
}

// getDeposit is GET /v1/deposits/{id}: the deposit, its lifecycle, every decision
// record with its evidence, its journal entries and its webhook deliveries.
func (s *Server) getDeposit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "a deposit id is a whole number")
		return
	}
	d, err := s.Store.Deposit(ctx, id)
	if errors.Is(err, lifecycle.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no deposit "+r.PathValue("id"))
		return
	}
	if err != nil {
		s.fail(w, r, "read the deposit", err)
		return
	}
	out := depositDetail{Deposit: s.depositOf(d), Transitions: []transition{}, Decisions: []decision{}, Entries: []entry{}, Webhooks: []Delivery{}}
	hist, err := s.Store.Transitions(ctx, id)
	if err != nil {
		s.fail(w, r, "read the deposit's history", err)
		return
	}
	for _, t := range hist {
		out.Transitions = append(out.Transitions, transition{From: string(t.From), To: string(t.To), Actor: string(t.Actor), Reason: t.Reason, At: t.At})
	}
	recs, err := s.Store.Decisions(ctx, id)
	if err != nil {
		s.fail(w, r, "read the decision records", err)
		return
	}
	for _, rec := range recs {
		out.Decisions = append(out.Decisions, decision{ID: rec.ID, Decision: rec.Decision})
	}
	entries, err := s.Store.Entries(ctx, id)
	if err != nil {
		s.fail(w, r, "read the journal", err)
		return
	}
	for _, e := range entries {
		x := entry{ID: e.ID, Kind: e.Kind, Asset: assetOf(e.Asset), Memo: e.Memo, DecisionID: e.DecisionID,
			PolicyID: e.PolicyID, PolicyVersion: e.PolicyVersion, CreatedAt: e.CreatedAt}
		for _, l := range e.Lines {
			x.Lines = append(x.Lines, line{Account: l.Account, Side: string(l.Side), Amount: l.Amount.String(), Display: Units(l.Amount)})
		}
		out.Entries = append(out.Entries, x)
	}
	ds, err := s.Store.Deliveries(ctx, events.Filter{DepositID: id})
	if err != nil {
		s.fail(w, r, "read the webhook deliveries", err)
		return
	}
	for _, wd := range ds {
		out.Webhooks = append(out.Webhooks, deliveryOf(wd))
	}
	writeJSON(w, http.StatusOK, out)
}
