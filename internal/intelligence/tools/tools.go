// Package tools is the fixed, read-only catalogue the intelligence layer answers from.
// Each tool reads through an intelligence.Reader, which has no write method, takes a small
// typed input (no SQL, no free text reaches the database), and returns data with the ids
// of the records it came from, so an answer can cite them.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/intelligence"
)

// Result is what a tool returns: data for the answer and the records it came from.
type Result struct {
	Data  any      `json:"data"`
	Cites []string `json:"cites"`
}

// Tool describes one entry of the catalogue, as the model is shown it.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
}

// ErrUnknown is returned for a tool name that is not in the catalogue.
var ErrUnknown = errors.New("tools: no such tool")

// ErrInput is returned when a tool's input does not match its schema.
var ErrInput = errors.New("tools: invalid input")

// Catalogue runs the tools over one Reader.
type Catalogue struct {
	R      intelligence.Reader
	Config intelligence.Config
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (c *Catalogue) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

const stateEnum = `["detected","attributed","unattributed","verification_pending","verified","held","quarantined","credit_pending","credited","credit_failed","refunded","reconciliation_required"]`

// List returns the catalogue, in a stable order.
func List() []Tool {
	return []Tool{
		{"list_deposits", "List recent deposits, newest first, optionally only those in one lifecycle state.",
			json.RawMessage(`{"type":"object","properties":{"state":{"type":"string","enum":` + stateEnum + `},"limit":{"type":"integer","minimum":1,"maximum":50}},"additionalProperties":false}`)},
		{"explain_deposit", "Explain one deposit from its records: attribution, Umbra decisions with policy version and evidence, lifecycle, journal entries and webhook deliveries.",
			json.RawMessage(`{"type":"object","properties":{"deposit_id":{"type":"integer","minimum":1}},"required":["deposit_id"],"additionalProperties":false}`)},
		{"list_intents", "List payment intents, newest first, optionally only one status.",
			json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["open","paid","expired"]},"limit":{"type":"integer","minimum":1,"maximum":50}},"additionalProperties":false}`)},
		{"get_intent", "Read one payment intent and the deposits made to its address.",
			json.RawMessage(`{"type":"object","properties":{"intent_id":{"type":"string"}},"required":["intent_id"],"additionalProperties":false}`)},
		{"list_deliveries", "List webhook deliveries, optionally only one status or one deposit's.",
			json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["pending","delivered","failed"]},"deposit_id":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1,"maximum":50}},"additionalProperties":false}`)},
		{"list_reconciliation_tasks", "List reconciliation tasks, optionally only open or closed ones.",
			json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["open","closed"]}},"additionalProperties":false}`)},
		{"list_anomalies", "Evaluate the anomaly rules now and return the ones that fired, with their counts, thresholds and evidence.",
			json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)},
		{"get_balances", "Read the journal's account balances by account and asset.",
			json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)},
	}
}

// Call runs one tool. An unknown name is ErrUnknown, a bad input ErrInput. No tool writes.
func (c *Catalogue) Call(ctx context.Context, name string, args json.RawMessage) (Result, error) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	switch name {
	case "list_deposits":
		var in struct {
			State string `json:"state"`
			Limit int    `json:"limit"`
		}
		if err := decode(args, &in); err != nil {
			return Result{}, err
		}
		return c.listDeposits(ctx, in.State, in.Limit)
	case "explain_deposit":
		var in struct {
			DepositID int64 `json:"deposit_id"`
		}
		if err := decode(args, &in); err != nil || in.DepositID < 1 {
			return Result{}, fmt.Errorf("%w: deposit_id is a positive whole number", ErrInput)
		}
		ex, err := intelligence.Explain(ctx, c.R, in.DepositID)
		if errors.Is(err, lifecycle.ErrNotFound) {
			return Result{Data: map[string]string{"error": "there is no deposit " + strconv.FormatInt(in.DepositID, 10)}}, nil
		}
		if err != nil {
			return Result{}, err
		}
		return Result{Data: ex, Cites: ex.Cites}, nil
	case "list_intents":
		var in struct {
			Status string `json:"status"`
			Limit  int    `json:"limit"`
		}
		if err := decode(args, &in); err != nil {
			return Result{}, err
		}
		return c.listIntents(ctx, in.Status, in.Limit)
	case "get_intent":
		var in struct {
			IntentID string `json:"intent_id"`
		}
		if err := decode(args, &in); err != nil || in.IntentID == "" {
			return Result{}, fmt.Errorf("%w: intent_id is required", ErrInput)
		}
		return c.getIntent(ctx, in.IntentID)
	case "list_deliveries":
		var in struct {
			Status    string `json:"status"`
			DepositID int64  `json:"deposit_id"`
			Limit     int    `json:"limit"`
		}
		if err := decode(args, &in); err != nil {
			return Result{}, err
		}
		return c.listDeliveries(ctx, in.Status, in.DepositID, in.Limit)
	case "list_reconciliation_tasks":
		var in struct {
			Status string `json:"status"`
		}
		if err := decode(args, &in); err != nil {
			return Result{}, err
		}
		return c.listTasks(ctx, in.Status)
	case "list_anomalies":
		as, err := intelligence.Detect(ctx, c.R, c.Config, c.now())
		if err != nil {
			return Result{}, err
		}
		var cites []string
		for _, a := range as {
			for _, e := range a.Evidence {
				if !slices.Contains(cites, e.String()) {
					cites = append(cites, e.String())
				}
			}
		}
		if as == nil {
			as = []intelligence.Anomaly{}
		}
		return Result{Data: as, Cites: cites}, nil
	case "get_balances":
		bs, err := c.R.AccountBalances(ctx)
		if err != nil {
			return Result{}, err
		}
		type row struct {
			Account string `json:"account"`
			Asset   string `json:"asset"`
			Debits  string `json:"debits_stroops"`
			Credits string `json:"credits_stroops"`
			Net     string `json:"net_credit_stroops"`
		}
		out := []row{}
		for _, b := range bs {
			out = append(out, row{b.Account, b.Asset, b.Debits.String(), b.Credits.String(), new(big.Int).Sub(b.Credits, b.Debits).String()})
		}
		return Result{Data: out}, nil
	}
	return Result{}, fmt.Errorf("%w: %q", ErrUnknown, name)
}

func decode(args json.RawMessage, into any) error {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("%w: %v", ErrInput, err)
	}
	return nil
}

func limitOf(n int) int {
	if n < 1 || n > 50 {
		return 20
	}
	return n
}

type depositRow struct {
	ID       int64  `json:"id"`
	State    string `json:"state"`
	Asset    string `json:"asset"`
	Amount   string `json:"amount_stroops"`
	Verdict  string `json:"verdict,omitempty"`
	Customer string `json:"customer,omitempty"`
	Intent   string `json:"intent,omitempty"`
	ClosedAt string `json:"closed_at"`
}

func (c *Catalogue) listDeposits(ctx context.Context, state string, limit int) (Result, error) {
	all, err := c.R.Deposits(ctx)
	if err != nil {
		return Result{}, err
	}
	out, cites := []depositRow{}, []string{}
	for i := len(all) - 1; i >= 0 && len(out) < limitOf(limit); i-- {
		d := all[i]
		if state != "" && string(d.State) != state {
			continue
		}
		out = append(out, depositRow{ID: d.ID, State: string(d.State), Asset: d.Asset, Amount: d.Amount.String(), Verdict: string(d.Verdict),
			Customer: d.CustomerID, Intent: d.IntentID, ClosedAt: d.ClosedAt.UTC().Format(time.RFC3339)})
		cites = append(cites, "deposit:"+strconv.FormatInt(d.ID, 10))
	}
	return Result{Data: out, Cites: cites}, nil
}

func (c *Catalogue) listIntents(ctx context.Context, status string, limit int) (Result, error) {
	all, err := c.R.Intents(ctx)
	if err != nil {
		return Result{}, err
	}
	type row struct {
		ID       string `json:"id"`
		OrderID  string `json:"order_id"`
		Status   string `json:"status"`
		Asset    string `json:"asset"`
		Amount   string `json:"amount_stroops"`
		Received string `json:"received_stroops"`
		Expires  string `json:"expires_at"`
	}
	out, cites := []row{}, []string{}
	for _, in := range all {
		if len(out) >= limitOf(limit) {
			break
		}
		if status != "" && string(in.Status) != status {
			continue
		}
		recv := "0"
		if in.Received != nil {
			recv = in.Received.String()
		}
		out = append(out, row{in.ID, in.OrderID, string(in.Status), in.Asset, in.Amount.String(), recv, in.ExpiresAt.UTC().Format(time.RFC3339)})
		cites = append(cites, "intent:"+in.ID)
	}
	return Result{Data: out, Cites: cites}, nil
}

func (c *Catalogue) getIntent(ctx context.Context, id string) (Result, error) {
	in, err := c.R.Intent(ctx, id)
	if errors.Is(err, lifecycle.ErrNotFound) {
		return Result{Data: map[string]string{"error": "there is no intent " + id}}, nil
	}
	if err != nil {
		return Result{}, err
	}
	ds, err := c.R.IntentDeposits(ctx, id)
	if err != nil {
		return Result{}, err
	}
	cites := []string{"intent:" + id}
	rows := []depositRow{}
	for _, d := range ds {
		rows = append(rows, depositRow{ID: d.ID, State: string(d.State), Asset: d.Asset, Amount: d.Amount.String(), Verdict: string(d.Verdict),
			Customer: d.CustomerID, Intent: d.IntentID, ClosedAt: d.ClosedAt.UTC().Format(time.RFC3339)})
		cites = append(cites, "deposit:"+strconv.FormatInt(d.ID, 10))
	}
	recv := "0"
	if in.Received != nil {
		recv = in.Received.String()
	}
	return Result{Data: map[string]any{"id": in.ID, "order_id": in.OrderID, "status": string(in.Status), "asset": in.Asset,
		"amount_stroops": in.Amount.String(), "received_stroops": recv, "expires_at": in.ExpiresAt.UTC().Format(time.RFC3339), "deposits": rows}, Cites: cites}, nil
}

func (c *Catalogue) listDeliveries(ctx context.Context, status string, depositID int64, limit int) (Result, error) {
	switch status {
	case "", events.Pending, events.Delivered, events.Failed:
	default:
		return Result{}, fmt.Errorf("%w: status is pending, delivered or failed", ErrInput)
	}
	ds, err := c.R.Deliveries(ctx, events.Filter{Status: status, DepositID: depositID})
	if err != nil {
		return Result{}, err
	}
	type row struct {
		ID        int64  `json:"id"`
		EventType string `json:"event_type"`
		Status    string `json:"status"`
		Attempts  int    `json:"attempts"`
		LastError string `json:"last_error,omitempty"`
		CreatedAt string `json:"created_at"`
	}
	out, cites := []row{}, []string{}
	for i := len(ds) - 1; i >= 0 && len(out) < limitOf(limit); i-- {
		d := ds[i]
		out = append(out, row{d.ID, d.EventType, d.Status, d.Attempts, d.LastError, d.CreatedAt.UTC().Format(time.RFC3339)})
		cites = append(cites, "delivery:"+strconv.FormatInt(d.ID, 10))
	}
	return Result{Data: out, Cites: cites}, nil
}

func (c *Catalogue) listTasks(ctx context.Context, status string) (Result, error) {
	if status != "" && status != "open" && status != "closed" {
		return Result{}, fmt.Errorf("%w: status is open or closed", ErrInput)
	}
	all, err := c.R.Tasks(ctx)
	if err != nil {
		return Result{}, err
	}
	type row struct {
		ID        int64  `json:"id"`
		Type      string `json:"type"`
		Status    string `json:"status"`
		DepositID int64  `json:"deposit_id,omitempty"`
		Detail    string `json:"detail"`
	}
	out, cites := []row{}, []string{}
	for i := len(all) - 1; i >= 0 && len(out) < 50; i-- {
		t := all[i]
		if status != "" && t.Status != status {
			continue
		}
		out = append(out, row{t.ID, t.Type, t.Status, t.DepositID, t.Detail})
		cites = append(cites, "task:"+strconv.FormatInt(t.ID, 10))
	}
	return Result{Data: out, Cites: cites}, nil
}
