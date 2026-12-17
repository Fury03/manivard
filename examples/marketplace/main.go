// Command marketplace is Kettle & Kiln, a small demo shop that is a customer of Manivard.
// It is built only on the Go SDK (sdk/go): checkout creates a payment intent, the order page
// shows the intent's own W... address and QR code, and the order is marked paid when
// Manivard's signed payment_intent.paid webhook arrives. The shop knows nothing about
// Stellar beyond that address.
//
// Settings (environment):
//
//	MANIVARD_URL      the Manivard server (default http://127.0.0.1:8080)
//	SHOP_ADDR         where the shop listens (default 127.0.0.1:8081)
//	SHOP_PUBLIC_URL   how Manivard reaches the shop (default http://127.0.0.1:8081)
//	SHOP_ASSET        the asset prices are in: native, or CODE:ISSUER (default Circle's testnet USDC)
//	SHOP_STATE        file holding the webhook subscription and its secret (default ./kettle-and-kiln.json)
//
// The "Demo controls" page has a switch that takes the shop's webhook endpoint down (it answers
// 503), so a webhook failure and its recovery can be watched. The shop is a demo: it sells nothing.
package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	manivard "github.com/Fury03/manivard/sdk/go"
)

//go:embed static templates
var assets embed.FS

type product struct {
	ID, Name, Note string
	Price          string // in units of the shop's asset
}

var catalogue = []product{
	{"mug", "Stoneware mug", "Hand-thrown, 350 ml, glazed inside.", "2"},
	{"tote", "Linen tote", "Natural linen, one inside pocket.", "3"},
	{"board", "Ash serving board", "Oiled ash, 40 cm.", "5"},
}

type order struct {
	ID         string
	Product    product
	Customer   string
	IntentID   string
	Address    string
	Amount     string
	AssetCode  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	Status     string // awaiting payment, part paid, under review, paid, refunded, expired
	Log        []logLine
	seenStatus map[string]bool
}

type logLine struct {
	At   time.Time
	Text string
}

type received struct {
	At     time.Time
	ID     string
	Type   string
	Result string
}

type shop struct {
	client    *manivard.Client
	secret    string
	assetID   string
	assetCode string
	sac       string
	publicURL string
	manivard  string

	up atomic.Bool // the webhook endpoint answers

	mu       sync.Mutex
	orders   map[string]*order
	byIntent map[string]*order
	list     []*order
	seen     map[string]bool
	log      []received
	tpl      *template.Template
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("marketplace stopped", "err", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s := &shop{
		client:    manivard.New(env("MANIVARD_URL", "http://127.0.0.1:8080")),
		assetID:   env("SHOP_ASSET", manivard.USDCTestnet),
		publicURL: strings.TrimRight(env("SHOP_PUBLIC_URL", "http://127.0.0.1:8081"), "/"),
		manivard:  strings.TrimRight(env("MANIVARD_URL", "http://127.0.0.1:8080"), "/"),
		orders:    map[string]*order{}, byIntent: map[string]*order{}, seen: map[string]bool{},
	}
	s.up.Store(true)
	s.assetCode = "XLM"
	if s.assetID != manivard.Native {
		s.assetCode, _, _ = strings.Cut(s.assetID, ":")
	}
	s.loadTemplates()

	if err := s.learnAsset(ctx); err != nil {
		log.Warn("could not read the asset's contract id from Manivard; the CLI hint is left out", "err", err)
	}
	if err := s.subscribe(ctx, env("SHOP_STATE", "kettle-and-kiln.json"), log); err != nil {
		return fmt.Errorf("subscribe to Manivard webhooks: %w", err)
	}

	addr := env("SHOP_ADDR", "127.0.0.1:8081")
	srv := &http.Server{Addr: addr, Handler: routes(s), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("Kettle & Kiln listening", "addr", addr, "manivard", s.manivard, "asset", s.assetID, "webhook", s.publicURL+"/hooks/manivard")
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *shop) loadTemplates() {
	s.tpl = template.Must(template.New("").Funcs(template.FuncMap{
		"ago": func(t time.Time) string { return t.Local().Format("15:04:05") },
	}).ParseFS(assets, "templates/*.html"))
}

// routes is the shop's HTTP surface.
func routes(s *shop) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(assets))
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("POST /checkout", s.checkout)
	mux.HandleFunc("GET /orders", s.orderList)
	mux.HandleFunc("GET /orders/{id}", s.orderPage)
	mux.HandleFunc("GET /orders/{id}/status", s.orderStatus)
	mux.HandleFunc("GET /qr", s.qr)
	mux.HandleFunc("GET /demo", s.demo)
	mux.HandleFunc("POST /demo/endpoint", s.setEndpoint)
	mux.HandleFunc("GET /demo/state", s.state)
	mux.Handle("POST /hooks/manivard", s.hook())
	return mux
}

// learnAsset reads the asset's contract id from Manivard's public config, for the CLI hint.
func (s *shop) learnAsset(ctx context.Context) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.manivard+"/api/config", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var cfg struct {
		Allow []struct{ ID, SAC string } `json:"allow"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return err
	}
	for _, a := range cfg.Allow {
		if a.ID == s.assetID {
			s.sac = a.SAC
		}
	}
	return nil
}

type savedState struct {
	Manivard string `json:"manivard"`
	Webhook  string `json:"webhook"`
	Secret   string `json:"secret"`
}

// subscribe keeps one webhook subscription: it reuses the saved one if it was made for this
// Manivard and this shop address, and otherwise makes a new one and saves its secret.
func (s *shop) subscribe(ctx context.Context, path string, log *slog.Logger) error {
	hook := s.publicURL + "/hooks/manivard"
	if b, err := os.ReadFile(path); err == nil {
		var st savedState
		if json.Unmarshal(b, &st) == nil && st.Secret != "" && st.Manivard == s.manivard && st.Webhook == hook {
			s.secret = st.Secret
			log.Info("reusing the saved webhook subscription", "state", path)
			return nil
		}
	}
	sub, err := s.client.CreateWebhookSubscription(ctx, hook)
	if err != nil {
		return err
	}
	s.secret = sub.Secret
	b, _ := json.Marshal(savedState{Manivard: s.manivard, Webhook: hook, Secret: sub.Secret})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	log.Info("subscribed to Manivard webhooks", "subscription", sub.ID, "url", hook)
	return nil
}

// ---------- pages ----------

func (s *shop) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		slog.Error("render", "template", name, "err", err)
	}
}

func (s *shop) home(w http.ResponseWriter, r *http.Request) {
	s.render(w, "home.html", map[string]any{"Products": catalogue, "Code": s.assetCode, "Error": r.URL.Query().Get("error")})
}

func (s *shop) checkout(w http.ResponseWriter, r *http.Request) {
	var p *product
	for i := range catalogue {
		if catalogue[i].ID == r.FormValue("product") {
			p = &catalogue[i]
		}
	}
	if p == nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape("Choose one of the items."), http.StatusSeeOther)
		return
	}
	customer := strings.TrimSpace(r.FormValue("customer"))
	if customer == "" {
		customer = "guest"
	}
	// Orders live in memory, so a counter would restart at the same numbers after a restart and
	// collide with intents Manivard still holds (it refuses a second intent for one order id).
	id := newOrderID()
	pi, err := s.client.CreatePaymentIntent(r.Context(), manivard.PaymentIntentParams{
		CustomerID: customer, OrderID: id, Asset: s.assetID, Amount: p.Price})
	if err != nil {
		http.Redirect(w, r, "/?error="+url.QueryEscape("Manivard did not create the payment: "+err.Error()+". Check that it is running, then try again."), http.StatusSeeOther)
		return
	}
	o := &order{ID: id, Product: *p, Customer: customer, IntentID: pi.ID, Address: pi.Address, Amount: pi.Display,
		AssetCode: s.assetCode, CreatedAt: time.Now(), ExpiresAt: pi.ExpiresAt, Status: "awaiting payment", seenStatus: map[string]bool{}}
	o.Log = append(o.Log, logLine{time.Now(), "Order placed; Manivard made payment intent " + pi.ID})
	s.mu.Lock()
	s.orders[id], s.byIntent[pi.ID] = o, o
	s.list = append(s.list, o)
	s.mu.Unlock()
	http.Redirect(w, r, "/orders/"+id, http.StatusSeeOther)
}

func (s *shop) find(id string) (*order, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	return o, ok
}

type orderView struct {
	*order
	Log  []logLine
	CLI  string
	Code string
	Up   bool
}

func (s *shop) view(o *order) orderView {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := orderView{order: o, Log: append([]logLine(nil), o.Log...), Code: s.assetCode, Up: s.up.Load()}
	if s.sac != "" {
		v.CLI = fmt.Sprintf("stellar contract invoke --network testnet --source YOUR_KEY --id %s -- \\\n  transfer --from YOUR_KEY --to %s --amount <%s in stroops>", s.sac, o.Address, o.Amount)
	}
	return v
}

func (s *shop) orderPage(w http.ResponseWriter, r *http.Request) {
	o, ok := s.find(r.PathValue("id"))
	if !ok {
		http.Error(w, "There is no such order. Go back to the shop and start again.", http.StatusNotFound)
		return
	}
	s.render(w, "order.html", s.view(o))
}

func (s *shop) orderStatus(w http.ResponseWriter, r *http.Request) {
	o, ok := s.find(r.PathValue("id"))
	if !ok {
		http.Error(w, "no such order", http.StatusNotFound)
		return
	}
	s.mu.Lock()
	out := map[string]any{"id": o.ID, "status": o.Status, "log": len(o.Log), "intent_id": o.IntentID, "address": o.Address, "amount": o.Amount}
	lines := make([]string, 0, len(o.Log))
	for _, l := range o.Log {
		lines = append(lines, l.At.Local().Format("15:04:05")+"  "+l.Text)
	}
	out["lines"] = lines
	s.mu.Unlock()
	// ?check=1 asks Manivard itself, which is what an order would show if webhooks were down.
	if r.URL.Query().Get("check") == "1" {
		pi, err := s.client.GetPaymentIntent(r.Context(), o.IntentID)
		if err != nil {
			out["manivard_error"] = err.Error()
		} else {
			out["manivard_status"] = pi.Status
			out["manivard_received"] = pi.ReceivedDisplay
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *shop) orderList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	list := append([]*order(nil), s.list...)
	s.mu.Unlock()
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	s.render(w, "orders.html", map[string]any{"Orders": list})
}

// qr proxies Manivard's QR image, so the page loads everything from the shop's own origin.
func (s *shop) qr(w http.ResponseWriter, r *http.Request) {
	data := r.URL.Query().Get("data")
	if data == "" || len(data) > 200 {
		http.Error(w, "no data", http.StatusBadRequest)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, s.manivard+"/api/qr?data="+url.QueryEscape(data), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		http.Error(w, "the QR code is not available", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	_, _ = io.Copy(w, resp.Body)
}

// ---------- demo controls ----------

func (s *shop) demo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	log := append([]received(nil), s.log...)
	s.mu.Unlock()
	for i, j := 0, len(log)-1; i < j; i, j = i+1, j-1 {
		log[i], log[j] = log[j], log[i]
	}
	s.render(w, "demo.html", map[string]any{"Up": s.up.Load(), "Log": log, "URL": s.publicURL + "/hooks/manivard"})
}

func (s *shop) setEndpoint(w http.ResponseWriter, r *http.Request) {
	switch r.FormValue("state") {
	case "down":
		s.up.Store(false)
	case "up":
		s.up.Store(true)
	default:
		http.Error(w, "state is up or down", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/demo", http.StatusSeeOther)
}

func (s *shop) state(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	st := "up"
	if !s.up.Load() {
		st = "down"
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"endpoint": st})
}

// ---------- webhooks ----------

func (s *shop) hook() http.Handler {
	verified := manivard.WebhookHandler(s.secret, func(_ *http.Request, ev manivard.Event) error {
		s.handle(ev)
		return nil
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.up.Load() {
			s.note(received{At: time.Now(), ID: r.Header.Get(manivard.EventIDHeader), Type: r.Header.Get(manivard.EventTypeHeader), Result: "refused: the endpoint is switched off (HTTP 503)"})
			http.Error(w, "the shop's webhook endpoint is switched off", http.StatusServiceUnavailable)
			return
		}
		verified.ServeHTTP(w, r)
	})
}

func (s *shop) note(r received) {
	s.mu.Lock()
	s.log = append(s.log, r)
	if len(s.log) > 50 {
		s.log = s.log[len(s.log)-50:]
	}
	s.mu.Unlock()
}

// handle applies one verified event. It is idempotent: Manivard delivers at least once, so a
// repeat of the same event id changes nothing.
func (s *shop) handle(ev manivard.Event) {
	var d struct {
		IntentID string `json:"intent_id"`
		Match    string `json:"intent_match"`
	}
	_ = json.Unmarshal(ev.Data, &d)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[ev.ID] {
		s.log = append(s.log, received{At: time.Now(), ID: ev.ID, Type: ev.Type, Result: "already applied; ignored"})
		return
	}
	s.seen[ev.ID] = true
	o := s.byIntent[d.IntentID]
	res := "verified; not about an order"
	if o != nil {
		res = "verified; applied to order " + o.ID
		now := time.Now()
		switch ev.Type {
		case manivard.EventPaymentIntentPaid:
			o.Status = "paid"
			o.Log = append(o.Log, logLine{now, "Manivard says the payment intent is paid; order paid"})
		case manivard.EventDepositCredited:
			if o.Status == "awaiting payment" && d.Match == "under" {
				o.Status = "part paid"
			}
			o.Log = append(o.Log, logLine{now, "A deposit to the order's address was credited (" + d.Match + ")"})
		case manivard.EventDepositQuarantined, manivard.EventDepositHeld:
			if o.Status != "paid" {
				o.Status = "under review"
			}
			o.Log = append(o.Log, logLine{now, "A deposit to the order's address was " + strings.TrimPrefix(ev.Type, "deposit.") + " by Umbra; nothing is credited"})
		case manivard.EventDepositRefunded:
			if o.Status != "paid" {
				o.Status = "refunded"
			}
			o.Log = append(o.Log, logLine{now, "The deposit was refunded to its sender"})
		case manivard.EventPaymentIntentExpired:
			if o.Status != "paid" {
				o.Status = "expired"
			}
			o.Log = append(o.Log, logLine{now, "The payment intent expired"})
		default:
			res = "verified; recorded, no change to the order"
		}
	}
	s.log = append(s.log, received{At: time.Now(), ID: ev.ID, Type: ev.Type, Result: res})
	if len(s.log) > 50 {
		s.log = s.log[len(s.log)-50:]
	}
}

// newOrderID returns "KK-" and five characters that are easy to read out: no 0, 1, I or O.
func newOrderID() string {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "KK-" + string(b)
}
