package web_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	manivard "github.com/Fury03/manivard/sdk/go"

	"github.com/Fury03/manivard/examples/marketplace/internal/payments"
	"github.com/Fury03/manivard/examples/marketplace/internal/store"
	"github.com/Fury03/manivard/examples/marketplace/internal/storetest"
	"github.com/Fury03/manivard/examples/marketplace/internal/web"
)

// fakeManivard answers the calls checkout makes.
func fakeManivard() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/payment-intents":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			id := "pi_" + in["order_id"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "open", "address": "WTESTADDRESS" + id, "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339)})
		default:
			http.NotFound(w, r)
		}
	})
}

type site struct {
	URL string
	St  *store.Store
	V   store.Variant
}

func newSite(t *testing.T) site {
	t.Helper()
	st := storetest.New(t)
	mv := httptest.NewServer(fakeManivard())
	t.Cleanup(mv.Close)
	g := &payments.Gateway{Client: manivard.New(mv.URL), ManivardURL: mv.URL, PublicURL: "https://shop.example", Asset: manivard.Native,
		PerUSD: big.NewRat(1, 1), Window: 30 * time.Minute, Store: st, Log: slog.New(slog.DiscardHandler)}
	g.Up.Store(true)
	srv, err := web.New(web.Config{Store: st, Pay: g, Log: slog.New(slog.DiscardHandler), Assets: os.DirFS("../.."), PublicURL: "http://shop.test", ManivardURL: mv.URL, Network: "testnet"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	ctx := context.Background()
	hash, _ := web.HashPassword("seller-pass")
	su, _ := st.CreateUser(ctx, "seller@example.com", "Seller", hash, "seller")
	ah, _ := web.HashPassword("admin-pass")
	if _, err := st.CreateUser(ctx, "admin@example.com", "Admin", ah, "admin"); err != nil {
		t.Fatal(err)
	}
	sl, err := st.CreateSeller(ctx, store.Seller{UserID: su.ID, Slug: "clay", Name: "Clay", Location: "Porto", Status: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProduct(ctx, store.Product{SellerID: sl.ID, Slug: "cup", Title: "Cup", Description: "A cup for tea.", Category: "ceramics", PriceCents: 2500, Status: "published"},
		[]store.Variant{{Name: "One size", Stock: 5}})
	if err != nil {
		t.Fatal(err)
	}
	vs, _ := st.Variants(ctx, p.ID)
	return site{ts.URL, st, vs[0]}
}

// browser is a client with its own cookies that does not follow redirects.
func browser(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func get(t *testing.T, c *http.Client, u string) (int, string, http.Header) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func post(t *testing.T, c *http.Client, u string, v url.Values) (int, string, http.Header) {
	t.Helper()
	resp, err := c.PostForm(u, v)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func register(t *testing.T, c *http.Client, base, email string) {
	t.Helper()
	code, body, _ := post(t, c, base+"/register", url.Values{"name": {"Test Buyer"}, "email": {email}, "password": {"correct horse"}})
	if code != http.StatusSeeOther {
		t.Fatalf("register: %d %s", code, body)
	}
}

func TestPublicPagesRender(t *testing.T) {
	s := newSite(t)
	c := browser(t)
	for _, p := range []string{"/", "/shop", "/shop/ceramics", "/shop?q=cup", "/p/cup", "/sellers", "/s/clay", "/cart", "/login", "/register", "/sell", "/help", "/delivery", "/refunds", "/terms", "/privacy", "/fees", "/about", "/healthz"} {
		if code, _, _ := get(t, c, s.URL+p); code != http.StatusOK {
			t.Errorf("GET %s: %d", p, code)
		}
	}
	if code, _, _ := get(t, c, s.URL+"/p/nothing"); code != http.StatusNotFound {
		t.Errorf("unknown product: %d", code)
	}
	if code, _, _ := get(t, c, s.URL+"/shop/nonsense"); code != http.StatusNotFound {
		t.Errorf("unknown category: %d", code)
	}
	_, body, h := get(t, c, s.URL+"/p/cup")
	if !strings.Contains(body, "$25.00") || !strings.Contains(body, "Clay") {
		t.Error("the product page does not show its price and seller")
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("CSP: %q", csp)
	}
}

func TestSearchFindsAndMisses(t *testing.T) {
	s := newSite(t)
	c := browser(t)
	if _, body, _ := get(t, c, s.URL+"/shop?q=cup"); !strings.Contains(body, "/p/cup") {
		t.Error("search for cup did not list it")
	}
	_, body, _ := get(t, c, s.URL+"/shop?q=zzzz")
	if strings.Contains(body, "/p/cup") || !strings.Contains(body, "Nothing matches") {
		t.Error("a search with no match should say so")
	}
}

func TestRolesAreEnforced(t *testing.T) {
	s := newSite(t)
	anon := browser(t)
	for _, p := range []string{"/seller", "/seller/products", "/admin", "/account", "/checkout"} {
		code, _, h := get(t, anon, s.URL+p)
		if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login") {
			t.Errorf("anonymous %s: %d %s", p, code, h.Get("Location"))
		}
	}
	buyer := browser(t)
	register(t, buyer, s.URL, "b@example.com")
	for _, p := range []string{"/seller", "/seller/orders", "/admin", "/admin/orders"} {
		if code, _, _ := get(t, buyer, s.URL+p); code != http.StatusForbidden {
			t.Errorf("buyer %s: %d, want 403", p, code)
		}
	}
	if code, _, _ := post(t, buyer, s.URL+"/admin/sellers/1", url.Values{"do": {"approve"}}); code != http.StatusForbidden {
		t.Errorf("buyer approving a seller: %d", code)
	}
}

func TestCrossSitePostRefused(t *testing.T) {
	s := newSite(t)
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/login", strings.NewReader("email=a@b.c&password=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := browser(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site login: %d", resp.StatusCode)
	}
}

func TestCheckoutCreatesAnUnpaidOrderOnlyItsBuyerSees(t *testing.T) {
	s := newSite(t)
	c := browser(t)
	register(t, c, s.URL, "buyer@example.com")
	if code, _, _ := post(t, c, s.URL+"/cart/add", url.Values{"variant_id": {itoa(s.V.ID)}, "qty": {"2"}}); code != http.StatusSeeOther {
		t.Fatalf("add to cart: %d", code)
	}
	if _, body, _ := get(t, c, s.URL+"/cart"); !strings.Contains(body, "$50.00") {
		t.Error("the cart does not show 2 x $25.00")
	}
	// A missing address is refused with a message, and nothing is ordered.
	code, body, _ := post(t, c, s.URL+"/checkout", url.Values{"name": {"B"}, "email": {"buyer@example.com"}, "delivery": {"standard"}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "Enter the street address") {
		t.Fatalf("incomplete checkout: %d", code)
	}
	code, _, h := post(t, c, s.URL+"/checkout", url.Values{"name": {"B"}, "email": {"buyer@example.com"}, "line1": {"1 Road"}, "city": {"Lagos"}, "postcode": {"1"}, "country": {"NG"}, "delivery": {"standard"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/pay/KK-") {
		t.Fatalf("checkout: %d %q", code, h.Get("Location"))
	}
	pay := h.Get("Location")
	_, body, _ = get(t, c, s.URL+pay)
	if !strings.Contains(body, "WTESTADDRESSpi_") && !strings.Contains(body, "WTESTADD") {
		t.Error("the pay page does not show the intent's address")
	}
	// Opening the page, or a status request, never pays it.
	_, st, _ := get(t, c, s.URL+pay+"/status")
	var js struct{ Status string }
	_ = json.Unmarshal([]byte(st), &js)
	if js.Status != "pending_payment" {
		t.Errorf("status after only viewing: %q", js.Status)
	}
	// Stock was reserved: 5 - 2.
	if vs, _ := s.St.Variants(context.Background(), s.V.ProductID); vs[0].Stock != 3 {
		t.Errorf("stock after order = %d, want 3", vs[0].Stock)
	}
	// Another buyer cannot open it.
	other := browser(t)
	register(t, other, s.URL, "other@example.com")
	if code, _, _ := get(t, other, s.URL+pay); code != http.StatusNotFound {
		t.Errorf("someone else's order: %d, want 404", code)
	}
	// The buyer can cancel the unpaid order and the stock returns.
	id := strings.TrimPrefix(pay, "/pay/")
	if code, _, _ := post(t, c, s.URL+"/account/orders/"+id+"/cancel", nil); code != http.StatusSeeOther {
		t.Errorf("cancel: %d", code)
	}
	if vs, _ := s.St.Variants(context.Background(), s.V.ProductID); vs[0].Stock != 5 {
		t.Errorf("stock after cancel = %d, want 5", vs[0].Stock)
	}
}

func TestSellerOpensShopAndNeedsApproval(t *testing.T) {
	s := newSite(t)
	c := browser(t)
	register(t, c, s.URL, "maker@example.com")
	code, body, _ := post(t, c, s.URL+"/sell", url.Values{"name": {"Hi"}, "about": {"short"}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "3 to 60 characters") {
		t.Fatalf("bad shop: %d", code)
	}
	code, _, _ = post(t, c, s.URL+"/sell", url.Values{"name": {"Maker Studio"}, "about": {"We make small bowls and cups by hand."}, "location": {"Lagos"}})
	if code != http.StatusSeeOther {
		t.Fatalf("open shop: %d", code)
	}
	if code, _, _ := get(t, c, s.URL+"/seller"); code != http.StatusOK {
		t.Fatalf("seller dashboard: %d", code)
	}
	// Pending shops are not public.
	if code, _, _ := get(t, browser(t), s.URL+"/s/maker-studio"); code != http.StatusNotFound {
		t.Errorf("pending shop is public: %d", code)
	}
}

func itoa(n int64) string { return big.NewInt(n).String() }

func login(t *testing.T, c *http.Client, base, email, pass string) {
	t.Helper()
	if code, _, _ := post(t, c, base+"/login", url.Values{"email": {email}, "password": {pass}}); code != http.StatusSeeOther {
		t.Fatalf("login %s: %d", email, code)
	}
}

func TestDisputeThreadIsPrivateToItsParties(t *testing.T) {
	s := newSite(t)
	ctx := context.Background()
	buyer := browser(t)
	register(t, buyer, s.URL, "buyer@example.com")
	post(t, buyer, s.URL+"/cart/add", url.Values{"variant_id": {itoa(s.V.ID)}, "qty": {"1"}})
	_, _, h := post(t, buyer, s.URL+"/checkout", url.Values{"name": {"B"}, "email": {"buyer@example.com"}, "line1": {"1 Road"}, "city": {"Lagos"}, "postcode": {"1"}, "country": {"NG"}, "delivery": {"standard"}})
	orderID := strings.TrimPrefix(h.Get("Location"), "/pay/")
	parts, _ := s.St.Parts(ctx, orderID)
	part := itoa(parts[0].ID)

	// Not paid yet: refused with a message.
	code, _, h := post(t, buyer, s.URL+"/account/orders/"+orderID+"/dispute", url.Values{"part": {part}, "body": {"The cup arrived broken."}})
	if code != http.StatusSeeOther || !strings.Contains(h.Get("Location"), "err=") {
		t.Fatalf("dispute before payment: %d %s", code, h.Get("Location"))
	}
	if _, err := s.St.ApplyPaymentEvent(ctx, "e1", "payment_intent.paid", "pi_"+orderID, ""); err != nil {
		t.Fatal(err)
	}
	code, _, h = post(t, buyer, s.URL+"/account/orders/"+orderID+"/dispute", url.Values{"part": {part}, "body": {"The cup arrived broken."}})
	if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/disputes/") {
		t.Fatalf("open dispute: %d %s", code, h.Get("Location"))
	}
	path := strings.SplitN(h.Get("Location"), "?", 2)[0]

	if _, body, _ := get(t, buyer, s.URL+path); !strings.Contains(body, "arrived broken") {
		t.Error("the buyer cannot read their own dispute")
	}
	seller := browser(t)
	login(t, seller, s.URL, "seller@example.com", "seller-pass")
	if code, body, _ := get(t, seller, s.URL+path); code != http.StatusOK || !strings.Contains(body, "arrived broken") {
		t.Fatalf("the seller cannot read the dispute: %d", code)
	}
	if code, _, _ := post(t, seller, s.URL+path+"/messages", url.Values{"body": {"Please send a photo."}}); code != http.StatusSeeOther {
		t.Errorf("seller reply: %d", code)
	}
	// A stranger sees nothing, and neither buyer nor seller can resolve it.
	other := browser(t)
	register(t, other, s.URL, "other@example.com")
	if code, _, _ := get(t, other, s.URL+path); code != http.StatusNotFound {
		t.Errorf("a stranger reads the dispute: %d", code)
	}
	if code, _, _ := post(t, buyer, s.URL+path+"/resolve", url.Values{"outcome": {"all good"}}); code != http.StatusForbidden {
		t.Errorf("the buyer resolving: %d", code)
	}
	admin := browser(t)
	login(t, admin, s.URL, "admin@example.com", "admin-pass")
	if _, body, _ := get(t, admin, s.URL+path); !strings.Contains(body, "Please send a photo") {
		t.Error("the admin cannot read the thread")
	}
	if code, _, _ := post(t, admin, s.URL+path+"/resolve", url.Values{"outcome": {"Seller replaces the cup."}}); code != http.StatusSeeOther {
		t.Errorf("admin resolving: %d", code)
	}
	if _, body, _ := get(t, buyer, s.URL+path); !strings.Contains(body, "Seller replaces the cup.") || strings.Contains(body, "Your message") {
		t.Error("a resolved dispute should show its outcome and take no more messages")
	}
}

func TestSellerRatingShownOnlyWithReviews(t *testing.T) {
	s := newSite(t)
	_, body, _ := get(t, browser(t), s.URL+"/s/clay")
	if !strings.Contains(body, "No reviews yet") || strings.Contains(body, "★") {
		t.Error("a seller with no reviews must not show a rating")
	}
}
