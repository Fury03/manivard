package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
	"github.com/Fury03/manivard/examples/marketplace/internal/storetest"
)

type fixture struct {
	st               *store.Store
	buyer            store.User
	sellerA, sellerB store.Seller
	mug, tote        store.Product
	mugVar, toteVar  store.Variant
}

func setup(t *testing.T) fixture {
	t.Helper()
	st := storetest.New(t)
	ctx := context.Background()
	mk := func(email, role string) store.User {
		u, err := st.CreateUser(ctx, email, email, "x", role)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f := fixture{st: st, buyer: mk("buyer@example.com", "buyer")}
	seller := func(slug string) store.Seller {
		u := mk(slug+"@example.com", "seller")
		s, err := st.CreateSeller(ctx, store.Seller{UserID: u.ID, Slug: slug, Name: slug, Status: "approved"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	f.sellerA, f.sellerB = seller("clay-house"), seller("studio-north")
	product := func(s store.Seller, slug string, price int64, stock int) (store.Product, store.Variant) {
		p, err := st.CreateProduct(ctx, store.Product{SellerID: s.ID, Slug: slug, Title: slug, Category: "ceramics", PriceCents: price, Status: "published"},
			[]store.Variant{{Name: "Standard", Stock: stock}})
		if err != nil {
			t.Fatal(err)
		}
		vs, _ := st.Variants(ctx, p.ID)
		return p, vs[0]
	}
	f.mug, f.mugVar = product(f.sellerA, "mug", 2400, 5)
	f.tote, f.toteVar = product(f.sellerB, "tote", 6500, 1)
	return f
}

func (f fixture) order(t *testing.T, cart string) store.Order {
	t.Helper()
	std, _ := store.DeliveryMethodBySlug("standard")
	o, err := f.st.CreateOrder(context.Background(), store.NewOrderParams{UserID: f.buyer.ID, Email: f.buyer.Email, ShipName: "B", Line1: "1 Road", City: "Town",
		Postcode: "X1", Country: "NG", Delivery: std, Cart: cart, Expires: time.Now().Add(time.Hour),
		Quote: func(c int64) (string, string, string) { return "native", "1", "1" }})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// TestMultiSellerOrder: one checkout with two sellers becomes one order and two seller
// orders; stock is reserved; delivery and fees are per seller.
func TestMultiSellerOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, add := range []struct {
		v store.Variant
		q int
	}{{f.mugVar, 2}, {f.toteVar, 1}} {
		if err := f.st.CartAdd(ctx, "c1", add.v.ID, add.q); err != nil {
			t.Fatal(err)
		}
	}
	o := f.order(t, "c1")
	parts, err := f.st.Parts(ctx, o.ID)
	if err != nil || len(parts) != 2 {
		t.Fatalf("parts %v, %v; want two seller orders", parts, err)
	}
	// Mug: 2 x $24 = $48 + $6 delivery. Tote: $65 + $6. Neither passes the $75 free line.
	if o.SubtotalCents != 4800+6500 || o.DeliveryCents != 1200 || o.TotalCents != 4800+6500+1200 {
		t.Errorf("totals %+v", o)
	}
	var sum int64
	for _, p := range parts {
		sum += p.TotalCents()
		if p.FeeCents != p.SubtotalCents*6/100 {
			t.Errorf("fee %d for subtotal %d", p.FeeCents, p.SubtotalCents)
		}
		if p.Status != "pending_payment" || len(p.Items) != 1 {
			t.Errorf("part %+v", p)
		}
	}
	if sum != o.TotalCents {
		t.Errorf("the parts add up to %d, the order is %d: a deposit must settle every part exactly", sum, o.TotalCents)
	}
	if v, _ := f.st.Variants(ctx, f.tote.ID); v[0].Stock != 0 {
		t.Errorf("tote stock %d, want 0 (reserved)", v[0].Stock)
	}
	if n, _ := f.st.CartCount(ctx, "c1"); n != 0 {
		t.Errorf("the cart still has %d items", n)
	}
	// The last tote is gone: a second buyer cannot have it.
	if err := f.st.CartAdd(ctx, "c2", f.toteVar.ID, 1); !errors.Is(err, store.ErrOutOfStock) {
		t.Errorf("adding a sold-out item: %v", err)
	}
}

// TestPaymentEvents: only an applied event pays; a repeated event id changes nothing; an
// expiry releases stock; a payment after expiry is flagged, not lost.
func TestPaymentEvents(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_ = f.st.CartAdd(ctx, "c1", f.toteVar.ID, 1)
	o := f.order(t, "c1")
	if err := f.st.SetIntent(ctx, o.ID, "pi_1", "WADDR", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	status := func() string { x, _ := f.st.Order(ctx, o.ID); return x.Status }

	if res, err := f.st.ApplyPaymentEvent(ctx, "evt_a", "deposit.detected", "pi_1", ""); err != nil || status() != "verifying" {
		t.Fatalf("detected: %q, %v, status %s", res, err, status())
	}
	if res, _ := f.st.ApplyPaymentEvent(ctx, "evt_b", "payment_intent.paid", "pi_1", ""); status() != "paid" {
		t.Fatalf("paid: %q, status %s", res, status())
	}
	parts, _ := f.st.Parts(ctx, o.ID)
	if parts[0].Status != "paid" {
		t.Errorf("seller order %s, want paid", parts[0].Status)
	}
	// Delivered twice: changes nothing, says so.
	if res, _ := f.st.ApplyPaymentEvent(ctx, "evt_b", "payment_intent.paid", "pi_1", ""); res != "already applied; ignored" {
		t.Errorf("repeat: %q", res)
	}
	evs, _ := f.st.OrderEvents(ctx, o.ID)
	paidLines := 0
	for _, e := range evs {
		if e.Text == "Payment received and verified by Manivard." {
			paidLines++
		}
	}
	if paidLines != 1 {
		t.Errorf("the paid line appears %d times", paidLines)
	}
	// An event about nothing we sold is recorded and ignored.
	if res, _ := f.st.ApplyPaymentEvent(ctx, "evt_c", "payment_intent.paid", "pi_unknown", ""); res != "verified; not about an order" {
		t.Errorf("unknown intent: %q", res)
	}

	// Expiry releases the stock; a payment that then arrives is kept and flagged.
	_ = f.st.CartAdd(ctx, "c3", f.mugVar.ID, 2)
	o2 := f.order(t, "c3")
	_ = f.st.SetIntent(ctx, o2.ID, "pi_2", "WADDR2", time.Now().Add(-time.Minute))
	if n, err := f.st.ExpireDue(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("ExpireDue: %d, %v", n, err)
	}
	if v, _ := f.st.Variants(ctx, f.mug.ID); v[0].Stock != 5 {
		t.Errorf("mug stock %d after expiry, want 5", v[0].Stock)
	}
	_, _ = f.st.ApplyPaymentEvent(ctx, "evt_d", "payment_intent.paid", "pi_2", "")
	x, _ := f.st.Order(ctx, o2.ID)
	if x.Status != "paid" || x.Flag != "paid_after_expired" {
		t.Errorf("late payment: status %s flag %q", x.Status, x.Flag)
	}
	if all, _ := f.st.AdminOrders(ctx, true); len(all) != 1 || all[0].ID != o2.ID {
		t.Errorf("the admin attention list is %v, want the late-paid order", all)
	}
}

// TestFulfilmentAndRefund walks a seller order forward, refuses a skipped step, and refunds a cancelled one.
func TestFulfilmentAndRefund(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_ = f.st.CartAdd(ctx, "c1", f.mugVar.ID, 1)
	o := f.order(t, "c1")
	_ = f.st.SetIntent(ctx, o.ID, "pi_1", "W", time.Now().Add(time.Hour))
	_, _ = f.st.ApplyPaymentEvent(ctx, "e1", "payment_intent.paid", "pi_1", "")
	parts, _ := f.st.Parts(ctx, o.ID)
	so := parts[0]

	if err := f.st.SetFulfilment(ctx, so.ID, f.sellerB.ID, "processing", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another seller moving the order: %v", err)
	}
	if err := f.st.SetFulfilment(ctx, so.ID, f.sellerA.ID, "shipped", ""); !errors.Is(err, store.ErrForbidden) {
		t.Errorf("skipping processing: %v", err)
	}
	for _, to := range []string{"processing", "shipped", "delivered"} {
		if err := f.st.SetFulfilment(ctx, so.ID, f.sellerA.ID, to, "TRK1"); err != nil {
			t.Fatalf("to %s: %v", to, err)
		}
	}
	if err := f.st.Cancel(ctx, o.ID, f.buyer.ID); !errors.Is(err, store.ErrForbidden) {
		t.Errorf("cancelling a delivered order: %v", err)
	}
	st, _ := f.st.SellerStats(ctx, f.sellerA.ID)
	want := int64(2400 - 2400*6/100 + 600)
	if st.ReadyToSettle != want || st.Sales != 2400 || st.Fees != 144 {
		t.Errorf("stats %+v, want ready to settle %d", st, want)
	}
	if ok, _ := f.st.CanReview(ctx, f.buyer.ID, f.mug.ID); !ok {
		t.Error("a buyer with a delivered order cannot review it")
	}
	if ok, _ := f.st.CanReview(ctx, f.buyer.ID, f.tote.ID); ok {
		t.Error("a buyer can review something they did not receive")
	}

	// A second order, cancelled by the buyer after payment: refund pending, stock back, then refunded.
	_ = f.st.CartAdd(ctx, "c2", f.mugVar.ID, 2)
	o2 := f.order(t, "c2")
	_ = f.st.SetIntent(ctx, o2.ID, "pi_2", "W2", time.Now().Add(time.Hour))
	_, _ = f.st.ApplyPaymentEvent(ctx, "e2", "payment_intent.paid", "pi_2", "")
	if err := f.st.Cancel(ctx, o2.ID, f.buyer.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.st.Variants(ctx, f.mug.ID); v[0].Stock != 4 {
		t.Errorf("mug stock %d, want 4 (5, minus the delivered one, the cancelled two came back)", v[0].Stock)
	}
	p2, _ := f.st.Parts(ctx, o2.ID)
	if p2[0].Status != "refund_pending" {
		t.Fatalf("part %s, want refund_pending", p2[0].Status)
	}
	if err := f.st.MarkRefunded(ctx, p2[0].ID, "tx abc"); err != nil {
		t.Fatal(err)
	}
	if x, _ := f.st.Order(ctx, o2.ID); x.Status != "refunded" {
		t.Errorf("order %s, want refunded", x.Status)
	}
	if err := f.st.MarkRefunded(ctx, p2[0].ID, "again"); !errors.Is(err, store.ErrForbidden) {
		t.Errorf("refunding twice: %v", err)
	}
}

func TestSearch(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cards, total, err := f.st.Search(ctx, store.Filter{})
	if err != nil || total != 2 || len(cards) != 2 {
		t.Fatalf("all: %d cards, total %d, %v", len(cards), total, err)
	}
	if c, _, _ := f.st.Search(ctx, store.Filter{Q: "TOT"}); len(c) != 1 || c[0].Slug != "tote" {
		t.Errorf("search tot: %+v", c)
	}
	if c, _, _ := f.st.Search(ctx, store.Filter{Q: "100%"}); len(c) != 0 {
		t.Errorf("a percent sign is a literal, not a wildcard: %d matches", len(c))
	}
	if c, _, _ := f.st.Search(ctx, store.Filter{MinCents: 5000}); len(c) != 1 || c[0].Slug != "tote" {
		t.Errorf("min price: %+v", c)
	}
	if c, _, _ := f.st.Search(ctx, store.Filter{SellerID: f.sellerA.ID}); len(c) != 1 || c[0].Slug != "mug" {
		t.Errorf("seller: %+v", c)
	}
	if c, _, _ := f.st.Search(ctx, store.Filter{Sort: "price_desc"}); c[0].Slug != "tote" {
		t.Errorf("price desc: %s first", c[0].Slug)
	}
	// Moderation and approval take a listing off the public pages.
	_ = f.st.SetProductStatus(ctx, f.mug.ID, "hidden")
	if c, _, _ := f.st.Search(ctx, store.Filter{}); len(c) != 1 {
		t.Errorf("a hidden listing is public: %d", len(c))
	}
	_ = f.st.SetSellerStatus(ctx, f.sellerB.ID, "suspended", false)
	if c, _, _ := f.st.Search(ctx, store.Filter{}); len(c) != 0 {
		t.Errorf("a suspended seller's listing is public: %d", len(c))
	}
	if c, _, _ := f.st.Search(ctx, store.Filter{AllStatus: true}); len(c) != 2 {
		t.Errorf("the admin view lost listings: %d", len(c))
	}
	if err := f.st.CartAdd(ctx, "c9", f.mugVar.ID, 1); !errors.Is(err, store.ErrOutOfStock) {
		t.Errorf("adding a hidden listing: %v", err)
	}
}

func TestDisputeThread(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_ = f.st.CartAdd(ctx, "c1", f.mugVar.ID, 1)
	o := f.order(t, "c1")
	parts, _ := f.st.Parts(ctx, o.ID)
	so := parts[0]
	// An unpaid part cannot be disputed.
	if _, err := f.st.OpenDispute(ctx, f.buyer.ID, o.ID, so.ID, "it never came"); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("dispute on an unpaid part: %v", err)
	}
	_ = f.st.SetIntent(ctx, o.ID, "pi_d", "W", time.Now().Add(time.Hour))
	_, _ = f.st.ApplyPaymentEvent(ctx, "ed", "payment_intent.paid", "pi_d", "")
	// Someone else's order is not found.
	if _, err := f.st.OpenDispute(ctx, f.sellerA.UserID, o.ID, so.ID, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another account opening a dispute: %v", err)
	}
	id, err := f.st.OpenDispute(ctx, f.buyer.ID, o.ID, so.ID, "The mug arrived chipped.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.OpenDispute(ctx, f.buyer.ID, o.ID, so.ID, "again"); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a second open dispute on the same part: %v", err)
	}
	if err := f.st.AddDisputeMessage(ctx, id, f.sellerA.UserID, "seller", "Sorry, send a photo and I will replace it."); err != nil {
		t.Fatal(err)
	}
	d, _ := f.st.Dispute(ctx, id)
	if d.Status != "open" || d.SellerUserID != f.sellerA.UserID || d.BuyerID != f.buyer.ID {
		t.Errorf("dispute %+v", d)
	}
	if st, _ := f.st.AdminStats(ctx); st.OpenDisputes != 1 {
		t.Errorf("open disputes = %d, want 1", st.OpenDisputes)
	}
	admin, _ := f.st.CreateUser(ctx, "admin@example.com", "Admin", "x", "admin")
	if err := f.st.ResolveDispute(ctx, id, admin.ID, "Seller will send a replacement."); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddDisputeMessage(ctx, id, f.buyer.ID, "buyer", "more"); !errors.Is(err, store.ErrForbidden) {
		t.Errorf("a message on a resolved dispute: %v", err)
	}
	if err := f.st.ResolveDispute(ctx, id, admin.ID, "again"); !errors.Is(err, store.ErrForbidden) {
		t.Errorf("resolving twice: %v", err)
	}
	msgs, _ := f.st.DisputeMessages(ctx, id)
	if len(msgs) != 3 || msgs[0].Role != "buyer" || msgs[2].Role != "admin" {
		t.Errorf("thread %+v", msgs)
	}
	// A resolved part can be disputed again.
	if _, err := f.st.OpenDispute(ctx, f.buyer.ID, o.ID, so.ID, "still wrong"); err != nil {
		t.Errorf("a new dispute after resolution: %v", err)
	}
}

func TestSellerRatingsOnlyFromRealReviews(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if r, _ := f.st.SellerRatings(ctx); len(r) != 0 {
		t.Errorf("ratings with no reviews: %v", r)
	}
	_ = f.st.CartAdd(ctx, "c1", f.mugVar.ID, 1)
	o := f.order(t, "c1")
	_ = f.st.SetIntent(ctx, o.ID, "pi_r", "W", time.Now().Add(time.Hour))
	_, _ = f.st.ApplyPaymentEvent(ctx, "er", "payment_intent.paid", "pi_r", "")
	parts, _ := f.st.Parts(ctx, o.ID)
	for _, to := range []string{"processing", "shipped", "delivered"} {
		_ = f.st.SetFulfilment(ctx, parts[0].ID, f.sellerA.ID, to, "")
	}
	if err := f.st.AddReview(ctx, f.buyer.ID, f.mug.ID, 4, "Good."); err != nil {
		t.Fatal(err)
	}
	r, _ := f.st.SellerRatings(ctx)
	if got := r[f.sellerA.ID]; got.Count != 1 || got.Avg != 4 {
		t.Errorf("rating %+v, want 4 from 1 review", got)
	}
}

// TestSavedItems: saving twice toggles, and a product taken off sale leaves the list.
func TestSavedItems(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if on, err := f.st.ToggleSaved(ctx, f.buyer.ID, f.mug.ID); err != nil || !on {
		t.Fatalf("first toggle: on=%v err=%v", on, err)
	}
	if _, err := f.st.ToggleSaved(ctx, f.buyer.ID, f.tote.ID); err != nil {
		t.Fatal(err)
	}
	cards, err := f.st.SavedCards(ctx, f.buyer.ID)
	if err != nil || len(cards) != 2 || cards[0].Slug != "tote" {
		t.Fatalf("want 2 cards, newest first: %v %v", cards, err)
	}
	if on, _ := f.st.ToggleSaved(ctx, f.buyer.ID, f.mug.ID); on {
		t.Fatal("second toggle should remove")
	}
	if saved, _ := f.st.IsSaved(ctx, f.buyer.ID, f.mug.ID); saved {
		t.Fatal("still saved")
	}
	if _, err := f.st.DB.Exec(ctx, `update products set status = 'hidden' where id = $1`, f.tote.ID); err != nil {
		t.Fatal(err)
	}
	if cards, _ := f.st.SavedCards(ctx, f.buyer.ID); len(cards) != 0 {
		t.Fatalf("hidden product should drop off: %v", cards)
	}
}

// TestSellerAnalytics: only paid parcels count, days are filled with zeros, and the top list ranks by value.
func TestSellerAnalytics(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.st.CartAdd(ctx, "c1", f.mugVar.ID, 2); err != nil {
		t.Fatal(err)
	}
	o := f.order(t, "c1")
	days, err := f.st.SellerDays(ctx, f.sellerA.ID, 30)
	if err != nil || len(days) != 30 {
		t.Fatalf("want 30 days: %d %v", len(days), err)
	}
	for _, d := range days {
		if d.Cents != 0 {
			t.Fatalf("an unpaid order counted: %+v", d)
		}
	}
	if _, err := f.st.MarkPaidVerified(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	days, _ = f.st.SellerDays(ctx, f.sellerA.ID, 30)
	last := days[len(days)-1]
	if last.Cents != 4800 || last.Orders != 1 {
		t.Fatalf("today should hold the mug order: %+v", last)
	}
	top, err := f.st.SellerTop(ctx, f.sellerA.ID, 30, 5)
	if err != nil || len(top) != 1 || top[0].Units != 2 || top[0].Cents != 4800 {
		t.Fatalf("top %+v %v", top, err)
	}
	if other, _ := f.st.SellerTop(ctx, f.sellerB.ID, 30, 5); len(other) != 0 {
		t.Fatalf("another seller's sales leaked: %+v", other)
	}
}

// TestEnquiries: a question reaches the right seller, only that seller can answer it, once, and the answer is public.
func TestEnquiries(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.st.AskSeller(ctx, f.buyer.ID, f.mug.ID, "   "); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("blank question: %v", err)
	}
	if err := f.st.AskSeller(ctx, f.buyer.ID, f.mug.ID, "Is the mug dishwasher safe?"); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.st.UnansweredCount(ctx, f.sellerA.ID); n != 1 {
		t.Fatalf("seller A should have 1 waiting, has %d", n)
	}
	if n, _ := f.st.UnansweredCount(ctx, f.sellerB.ID); n != 0 {
		t.Fatalf("seller B should have none, has %d", n)
	}
	list, _ := f.st.SellerEnquiries(ctx, f.sellerA.ID)
	if len(list) != 1 {
		t.Fatalf("list %v", list)
	}
	if err := f.st.AnswerEnquiry(ctx, f.sellerB.ID, list[0].ID, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another seller answered: %v", err)
	}
	if pa, _ := f.st.ProductAnswers(ctx, f.mug.ID); len(pa) != 0 {
		t.Fatal("an unanswered question is public")
	}
	if err := f.st.AnswerEnquiry(ctx, f.sellerA.ID, list[0].ID, "Yes, top rack."); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AnswerEnquiry(ctx, f.sellerA.ID, list[0].ID, "Changed my mind."); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second answer should be refused: %v", err)
	}
	pa, _ := f.st.ProductAnswers(ctx, f.mug.ID)
	if len(pa) != 1 || pa[0].Answer != "Yes, top rack." {
		t.Fatalf("public answers %+v", pa)
	}
	if mine, _ := f.st.BuyerEnquiries(ctx, f.buyer.ID); len(mine) != 1 || mine[0].AnsweredAt == nil {
		t.Fatalf("buyer's list %+v", mine)
	}
}

// TestAuditLogAndUsers: entries come back newest first with the actor's name, and the user list counts orders.
func TestAuditLogAndUsers(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	admin, err := f.st.CreateUser(ctx, "admin@example.com", "Ada Admin", "x", "admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"approve", "suspend"} {
		if err := f.st.Audit(ctx, admin.ID, a, "seller", "clay-house", "Clay House"); err != nil {
			t.Fatal(err)
		}
	}
	log, err := f.st.AuditLog(ctx, 10)
	if err != nil || len(log) != 2 || log[0].Action != "suspend" || log[0].ActorName != "Ada Admin" {
		t.Fatalf("log %+v %v", log, err)
	}
	if err := f.st.CartAdd(ctx, "c9", f.mugVar.ID, 1); err != nil {
		t.Fatal(err)
	}
	f.order(t, "c9")
	users, err := f.st.AdminUsers(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.ID == f.buyer.ID && u.Orders != 1 {
			t.Errorf("buyer has %d orders, want 1", u.Orders)
		}
		if u.ID == f.sellerA.UserID && u.ShopName != "clay-house" {
			t.Errorf("seller's shop %q", u.ShopName)
		}
	}
}

// TestBuyerNotifications: order events and a seller's answer both reach the buyer, and another buyer sees neither.
func TestBuyerNotifications(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.st.CartAdd(ctx, "c8", f.mugVar.ID, 1); err != nil {
		t.Fatal(err)
	}
	o := f.order(t, "c8")
	if _, err := f.st.DB.Exec(ctx, `insert into order_events (order_id, text) values ($1, 'Payment confirmed.')`, o.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AskSeller(ctx, f.buyer.ID, f.mug.ID, "Does it come boxed?"); err != nil {
		t.Fatal(err)
	}
	q, _ := f.st.BuyerEnquiries(ctx, f.buyer.ID)
	if err := f.st.AnswerEnquiry(ctx, f.sellerA.ID, q[0].ID, "Yes."); err != nil {
		t.Fatal(err)
	}
	list, err := f.st.BuyerNotifications(ctx, f.buyer.ID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, n := range list {
		kinds[n.Kind] = true
	}
	if !kinds["order"] || !kinds["answer"] {
		t.Fatalf("want an order and an answer notification: %+v", list)
	}
	other, _ := f.st.CreateUser(ctx, "other@example.com", "Other", "x", "buyer")
	if l, _ := f.st.BuyerNotifications(ctx, other.ID); len(l) != 0 {
		t.Fatalf("another buyer's notifications leaked: %+v", l)
	}
}
