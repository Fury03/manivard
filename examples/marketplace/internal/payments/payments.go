// Package payments is the marketplace's only contact with Manivard. It creates a payment
// intent for an order, receives Manivard's signed webhooks, and asks Manivard directly about
// an order whose webhook never came. It uses the public Go SDK and nothing else of Manivard:
// the marketplace never reads or writes Manivard's database.
package payments

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	manivard "github.com/Fury03/manivard/sdk/go"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// Gateway turns an order into a Manivard payment intent and applies Manivard's events.
type Gateway struct {
	Client *manivard.Client
	// ManivardURL is the base URL of Manivard, for the QR image.
	ManivardURL string
	// PublicURL is how Manivard reaches this marketplace.
	PublicURL string
	// Asset is "native" or "CODE:ISSUER".
	Asset string
	// PerUSD is how many units of the asset one US dollar is worth. For USDC it is 1. For XLM
	// it is a fixed demo rate, shown to the buyer at checkout; there is no price feed.
	PerUSD *big.Rat
	// Window is how long a buyer has to pay.
	Window time.Duration
	Store  *store.Store
	Log    *slog.Logger

	secret string
	// Up is false when the demo switch has turned the webhook endpoint off (it then answers 503).
	Up atomic.Bool

	mu  sync.Mutex
	log []Received
}

// Received is one webhook request as the marketplace handled it.
type Received struct {
	At     time.Time
	ID     string
	Type   string
	Result string
}

// Code is the asset's code, "XLM" for the native asset.
func (g *Gateway) Code() string {
	if g.Asset == manivard.Native {
		return "XLM"
	}
	code, _, _ := strings.Cut(g.Asset, ":")
	return code
}

// RateText says how dollars become the asset, for the checkout page.
func (g *Gateway) RateText() string {
	r := strings.TrimRight(strings.TrimRight(g.PerUSD.FloatString(7), "0"), ".")
	if g.Asset == manivard.Native {
		return fmt.Sprintf("%s XLM per US dollar. This is a fixed rate for the testnet demo, not a market price.", r)
	}
	return fmt.Sprintf("%s %s per US dollar.", r, g.Code())
}

// Quote prices a total in US cents in the asset: amount in units (7 decimals, rounded down).
func (g *Gateway) Quote(totalCents int64) (asset, amount, rate string) {
	units := new(big.Rat).Mul(new(big.Rat).SetFrac64(totalCents, 100), g.PerUSD)
	stroops := new(big.Int).Quo(new(big.Int).Mul(units.Num(), big.NewInt(10_000_000)), units.Denom())
	if stroops.Sign() == 0 {
		stroops = big.NewInt(1)
	}
	q, r := new(big.Int).QuoRem(stroops, big.NewInt(10_000_000), new(big.Int))
	amount = q.String()
	if r.Sign() != 0 {
		amount += "." + strings.TrimRight(fmt.Sprintf("%07d", r.Int64()), "0")
	}
	return g.Asset, amount, strings.TrimSuffix(g.RateText(), ".")
}

// CreateIntent asks Manivard for a payment intent for the order and records its address on the
// order. The intent's customer is the buyer's account id and its order id is the order's.
func (g *Gateway) CreateIntent(ctx context.Context, o store.Order) error {
	expires := o.ExpiresAt
	pi, err := g.Client.CreatePaymentIntent(ctx, manivard.PaymentIntentParams{
		CustomerID: fmt.Sprintf("buyer-%d", o.UserID), OrderID: o.ID, Asset: o.Asset, Amount: o.Amount, ExpiresAt: &expires})
	if err != nil {
		return err
	}
	return g.Store.SetIntent(ctx, o.ID, pi.ID, pi.Address, pi.ExpiresAt)
}

type savedSubscription struct {
	Manivard string `json:"manivard"`
	Webhook  string `json:"webhook"`
	Secret   string `json:"secret"`
}

// Subscribe makes sure Manivard sends this marketplace its events, and keeps the signing secret
// in the marketplace's own database. It reuses a saved subscription made for the same Manivard
// and the same public address.
func (g *Gateway) Subscribe(ctx context.Context) error {
	hook := strings.TrimRight(g.PublicURL, "/") + "/hooks/manivard"
	if raw, err := g.Store.Setting(ctx, "manivard_subscription"); err == nil && raw != "" {
		var sv savedSubscription
		if json.Unmarshal([]byte(raw), &sv) == nil && sv.Secret != "" && sv.Manivard == g.ManivardURL && sv.Webhook == hook {
			g.secret = sv.Secret
			g.Log.Info("reusing the saved Manivard webhook subscription")
			return nil
		}
	}
	sub, err := g.Client.CreateWebhookSubscription(ctx, hook)
	if err != nil {
		return err
	}
	g.secret = sub.Secret
	b, _ := json.Marshal(savedSubscription{Manivard: g.ManivardURL, Webhook: hook, Secret: sub.Secret})
	if err := g.Store.SetSetting(ctx, "manivard_subscription", string(b)); err != nil {
		return err
	}
	g.Log.Info("subscribed to Manivard webhooks", "subscription", sub.ID, "url", hook)
	return nil
}

// Handler receives Manivard's webhooks. A request is applied only after its signature checks
// out against the subscription secret; a bad one is refused and changes nothing. A failure to
// apply answers 500 so Manivard retries; a repeat of an applied event changes nothing.
func (g *Gateway) Handler() http.Handler {
	verified := manivard.WebhookHandler(g.secret, func(r *http.Request, ev manivard.Event) error {
		var d struct {
			IntentID string `json:"intent_id"`
			Match    string `json:"intent_match"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		res, err := g.Store.ApplyPaymentEvent(r.Context(), ev.ID, ev.Type, d.IntentID, d.Match)
		if err != nil {
			g.note(Received{At: time.Now(), ID: ev.ID, Type: ev.Type, Result: "not applied: " + err.Error()})
			g.Log.Error("apply webhook", "event", ev.ID, "type", ev.Type, "err", err)
			return err
		}
		g.note(Received{At: time.Now(), ID: ev.ID, Type: ev.Type, Result: res})
		return nil
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.Up.Load() {
			g.note(Received{At: time.Now(), ID: r.Header.Get(manivard.EventIDHeader), Type: r.Header.Get(manivard.EventTypeHeader), Result: "refused: the endpoint is switched off (HTTP 503)"})
			http.Error(w, "the marketplace's webhook endpoint is switched off", http.StatusServiceUnavailable)
			return
		}
		verified.ServeHTTP(w, r)
	})
}

func (g *Gateway) note(r Received) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.log = append(g.log, r)
	if len(g.log) > 50 {
		g.log = g.log[len(g.log)-50:]
	}
}

// Recent returns the recent webhook requests, newest first.
func (g *Gateway) Recent() []Received {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]Received, 0, len(g.log))
	for i := len(g.log) - 1; i >= 0; i-- {
		out = append(out, g.log[i])
	}
	return out
}

// Reconcile runs until ctx ends. Each round it expires orders past their payment window, and
// asks Manivard about orders still unpaid after minAge: if Manivard itself says the intent is
// paid, the order is marked paid. This is for a webhook that never arrived; it is the same
// fact the webhook carries, read server to server, never taken from a browser.
func (g *Gateway) Reconcile(ctx context.Context, every, minAge time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			g.ReconcileOnce(ctx, minAge)
		}
	}
}

// ReconcileOnce is one round of Reconcile; it returns how many orders it marked paid.
func (g *Gateway) ReconcileOnce(ctx context.Context, minAge time.Duration) int {
	if _, err := g.Store.ExpireDue(ctx, time.Now()); err != nil {
		g.Log.Error("expire orders", "err", err)
	}
	orders, err := g.Store.UnpaidOlderThan(ctx, time.Now().Add(-minAge))
	if err != nil {
		g.Log.Error("list unpaid orders", "err", err)
		return 0
	}
	paid := 0
	for _, o := range orders {
		if o.IntentID == nil {
			continue
		}
		pi, err := g.Client.GetPaymentIntent(ctx, *o.IntentID)
		if err != nil {
			g.Log.Warn("ask Manivard about an order", "order", o.ID, "err", err)
			continue
		}
		if pi.Status != "paid" {
			continue
		}
		if ok, err := g.Store.MarkPaidVerified(ctx, o.ID); err != nil {
			g.Log.Error("mark paid", "order", o.ID, "err", err)
		} else if ok {
			paid++
			g.Log.Info("order confirmed by asking Manivard", "order", o.ID)
		}
	}
	return paid
}
