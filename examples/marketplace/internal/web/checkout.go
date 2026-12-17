package web

import (
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

type deliveryChoice struct {
	store.DeliveryMethod
	Total   int64
	Parcels int
	Checked bool
}

func choices(groups []cartGroup, selected string) []deliveryChoice {
	var out []deliveryChoice
	for _, m := range store.DeliveryMethods {
		var total int64
		for _, g := range groups {
			total += store.DeliveryCents(m, g.Subtotal)
		}
		out = append(out, deliveryChoice{m, total, len(groups), m.Slug == selected || (selected == "" && m.Slug == "standard")})
	}
	return out
}

func (s *Server) checkoutData(r *http.Request, u *store.User) (map[string]any, bool, error) {
	id := s.cartID(nil, r, false)
	var lines []store.CartLine
	if id != "" {
		var err error
		if lines, err = s.Store.CartLines(r.Context(), id); err != nil {
			return nil, false, err
		}
	}
	groups, subtotal, ok := groupLines(lines)
	return map[string]any{"Title": "Checkout", "Groups": groups, "Subtotal": subtotal, "Empty": len(lines) == 0, "AllAvailable": ok,
		"Rate": s.Pay.RateText(), "Values": map[string]string{"name": u.Name, "email": u.Email, "country": ""}}, ok, nil
}

func (s *Server) checkout(w http.ResponseWriter, r *http.Request, u *store.User) {
	data, _, err := s.checkoutData(r, u)
	if err != nil {
		s.fail(w, r, "load checkout", err)
		return
	}
	if data["Empty"].(bool) {
		http.Redirect(w, r, "/cart?err=Your+cart+is+empty.", http.StatusSeeOther)
		return
	}
	data["Delivery"] = choices(data["Groups"].([]cartGroup), "")
	s.render(w, r, "checkout", http.StatusOK, data)
}

func (s *Server) placeOrder(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	data, ok, err := s.checkoutData(r, u)
	if err != nil {
		s.fail(w, r, "load checkout", err)
		return
	}
	if data["Empty"].(bool) {
		http.Redirect(w, r, "/cart?err=Your+cart+is+empty.", http.StatusSeeOther)
		return
	}
	if !ok {
		http.Redirect(w, r, "/cart?err=Something+in+your+cart+is+no+longer+available.+Update+it+and+try+again.", http.StatusSeeOther)
		return
	}
	v := map[string]string{}
	for _, k := range []string{"name", "email", "phone", "line1", "city", "region", "postcode", "country", "delivery"} {
		v[k] = strings.TrimSpace(r.FormValue(k))
	}
	errs := map[string]string{}
	need := map[string]string{"name": "Enter the name the parcel is addressed to.", "line1": "Enter the street address.", "city": "Enter the town or city.",
		"postcode": "Enter the postcode.", "country": "Enter the country."}
	for k, msg := range need {
		if v[k] == "" {
			errs[k] = msg
		}
	}
	if _, err := mail.ParseAddress(v["email"]); err != nil || strings.Contains(v["email"], " ") {
		errs["email"] = "Enter an email address like name@example.com, for the order receipt."
	}
	method, found := store.DeliveryMethodBySlug(v["delivery"])
	if !found {
		errs["delivery"] = "Choose how you want it delivered."
	}
	if len(errs) > 0 {
		data["Errors"], data["Values"] = errs, v
		data["Delivery"] = choices(data["Groups"].([]cartGroup), v["delivery"])
		s.render(w, r, "checkout", http.StatusUnprocessableEntity, data)
		return
	}
	order, err := s.Store.CreateOrder(ctx, store.NewOrderParams{UserID: u.ID, Email: v["email"], ShipName: v["name"], Line1: v["line1"], City: v["city"],
		Region: v["region"], Postcode: v["postcode"], Country: v["country"], Phone: v["phone"], Delivery: method, Cart: s.cartID(w, r, false),
		Expires: time.Now().Add(s.Pay.Window), Quote: s.Pay.Quote})
	if err == store.ErrOutOfStock {
		http.Redirect(w, r, "/cart?err=Something+in+your+cart+sold+out+while+you+were+checking+out.+Nothing+was+charged.", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.fail(w, r, "place your order", err)
		return
	}
	if err := s.Pay.CreateIntent(ctx, order); err != nil {
		s.Log.Error("create payment intent", "order", order.ID, "err", err)
		_ = s.Store.Abandon(ctx, order.ID, "The payment service could not be reached, so the order was not placed. Nothing was charged.")
		data["Delivery"] = choices(data["Groups"].([]cartGroup), v["delivery"])
		data["Values"] = v
		data["Error"] = "We could not set up the payment, so the order was not placed and nothing was charged. Your cart is unchanged. Try again in a moment."
		// The items were released with the order; put them back in the cart.
		for _, g := range data["Groups"].([]cartGroup) {
			for _, l := range g.Lines {
				_ = s.Store.CartAdd(ctx, s.cartID(w, r, true), l.VariantID, l.Qty)
			}
		}
		s.render(w, r, "checkout", http.StatusBadGateway, data)
		return
	}
	http.Redirect(w, r, "/pay/"+order.ID, http.StatusSeeOther)
}

func (s *Server) ownOrder(w http.ResponseWriter, r *http.Request, u *store.User) (store.Order, bool) {
	o, err := s.Store.Order(r.Context(), r.PathValue("id"))
	if err != nil || (o.UserID != u.ID && u.Role != "admin") {
		s.notFound(w, r, "order")
		return store.Order{}, false
	}
	return o, true
}

// stroops turns an amount in units, such as "31.5", into stroops.
func stroops(units string) string {
	r, ok := new(big.Rat).SetString(units)
	if !ok {
		return "0"
	}
	r.Mul(r, big.NewRat(10_000_000, 1))
	return new(big.Int).Quo(r.Num(), r.Denom()).String()
}

func (s *Server) payPage(w http.ResponseWriter, r *http.Request, u *store.User) {
	o, ok := s.ownOrder(w, r, u)
	if !ok {
		return
	}
	if o.Status == "paid" || o.Status == "refunded" {
		http.Redirect(w, r, "/account/orders/"+o.ID, http.StatusSeeOther)
		return
	}
	evs, _ := s.Store.OrderEvents(r.Context(), o.ID)
	parts, _ := s.Store.Parts(r.Context(), o.ID)
	cli := ""
	if s.SAC != "" && o.PayAddress != "" {
		cli = fmt.Sprintf("stellar contract invoke --network %s --source YOUR_KEY --id %s -- \\\n  transfer --from YOUR_KEY --to %s --amount %s",
			s.Network, s.SAC, o.PayAddress, stroops(o.Amount))
	}
	s.render(w, r, "pay", http.StatusOK, map[string]any{"Title": "Pay for " + o.ID, "O": o, "Events": evs, "Parts": parts, "CLI": cli,
		"Open": o.Status == "pending_payment" || o.Status == "verifying"})
}

func (s *Server) payStatus(w http.ResponseWriter, r *http.Request, u *store.User) {
	o, ok := s.ownOrder(w, r, u)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	evs, _ := s.Store.OrderEvents(r.Context(), o.ID)
	last := ""
	if len(evs) > 0 {
		last = evs[len(evs)-1].Text
	}
	intent := ""
	if o.IntentID != nil {
		intent = *o.IntentID
	}
	fmt.Fprintf(w, `{"status":%q,"flag":%q,"label":%q,"events":%d,"last":%q,"address":%q,"intent_id":%q,"amount":%q}`,
		o.Status, o.Flag, orDefault(orderWords[o.Status], o.Status), len(evs), last, o.PayAddress, intent, o.Amount+" "+s.Pay.Code())
}
