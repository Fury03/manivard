package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		s = "item"
	}
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	return s
}

func (s *Server) sellLanding(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	data := map[string]any{"Title": "Sell on Kettle & Kiln", "Fee": store.FeePercent, "FreeOver": store.Money(store.FreeStandardOver)}
	if u != nil && u.Role == "seller" {
		http.Redirect(w, r, "/seller", http.StatusSeeOther)
		return
	}
	if u != nil && u.Role == "admin" {
		data["Admin"] = true
	}
	s.render(w, r, "sell", http.StatusOK, data)
}

func (s *Server) openStore(w http.ResponseWriter, r *http.Request, u *store.User) {
	if u.Role != "buyer" {
		http.Redirect(w, r, "/seller", http.StatusSeeOther)
		return
	}
	v := map[string]string{}
	for _, k := range []string{"name", "tagline", "about", "location", "contact"} {
		v[k] = strings.TrimSpace(r.FormValue(k))
	}
	errs := map[string]string{}
	if len(v["name"]) < 3 || len(v["name"]) > 60 {
		errs["name"] = "Give your store a name of 3 to 60 characters."
	}
	if len(v["about"]) < 20 {
		errs["about"] = "Tell buyers about your work in a couple of sentences (at least 20 characters)."
	}
	if v["contact"] == "" {
		v["contact"] = u.Email
	}
	if len(errs) > 0 {
		s.render(w, r, "sell", http.StatusUnprocessableEntity, map[string]any{"Title": "Sell on Kettle & Kiln", "Errors": errs, "Values": v, "Fee": store.FeePercent, "FreeOver": store.Money(store.FreeStandardOver)})
		return
	}
	slug := slugify(v["name"])
	var sl store.Seller
	var err error
	for i := 0; i < 20; i++ {
		cand := slug
		if i > 0 {
			cand = fmt.Sprintf("%s-%d", slug, i+1)
		}
		sl, err = s.Store.CreateSeller(r.Context(), store.Seller{UserID: u.ID, Slug: cand, Name: v["name"], Tagline: v["tagline"], About: v["about"], Location: v["location"], ContactEmail: v["contact"]})
		if !errors.Is(err, store.ErrConflict) {
			break
		}
	}
	if err != nil {
		s.fail(w, r, "open your store", err)
		return
	}
	if err := s.Store.SetRole(r.Context(), u.ID, "seller"); err != nil {
		s.fail(w, r, "open your store", err)
		return
	}
	_ = sl
	back(w, r, "/seller", "msg", "Your store is open. It will be listed once the marketplace has approved it; you can add products now.")
}

// mine returns the signed-in seller's storefront.
func (s *Server) mine(w http.ResponseWriter, r *http.Request, u *store.User) (store.Seller, bool) {
	sl, err := s.Store.SellerByUser(r.Context(), u.ID)
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "No store yet", "This account has no store. Open one from the Sell page.")
		return store.Seller{}, false
	}
	return sl, true
}

func (s *Server) sellerDashboard(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	st, err := s.Store.SellerStats(ctx, sl.ID)
	if err != nil {
		s.fail(w, r, "load your dashboard", err)
		return
	}
	orders, _ := s.Store.SellerOrders(ctx, sl.ID)
	var todo []store.SellerOrderRow
	for _, o := range orders {
		if o.Status == "paid" || o.Status == "processing" || o.Status == "refund_pending" {
			todo = append(todo, o)
		}
	}
	cards, _, _ := s.Store.Search(ctx, store.Filter{SellerID: sl.ID, AllStatus: true, PageSize: 100})
	type low struct {
		store.Card
		Variants []store.Variant
	}
	var lows []low
	for _, c := range cards {
		if c.Status != "published" {
			continue
		}
		vs, _ := s.Store.Variants(ctx, c.ID)
		var l []store.Variant
		for _, v := range vs {
			if v.Stock <= 3 {
				l = append(l, v)
			}
		}
		if len(l) > 0 {
			lows = append(lows, low{c, l})
		}
	}
	s.render(w, r, "seller_dashboard", http.StatusOK, map[string]any{"Title": "Dashboard", "S": sl, "Stats": st, "Todo": todo, "Low": lows})
}

func (s *Server) sellerProducts(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	cards, _, err := s.Store.Search(r.Context(), store.Filter{SellerID: sl.ID, AllStatus: true, PageSize: 100})
	if err != nil {
		s.fail(w, r, "load your products", err)
		return
	}
	s.render(w, r, "seller_products", http.StatusOK, map[string]any{"Title": "Your products", "S": sl, "Cards": cards})
}

func (s *Server) productForm(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	data := map[string]any{"S": sl, "Kinds": ArtKinds, "Values": map[string]string{"art": "mug", "color": "#b5654a"}}
	if idStr := r.PathValue("id"); idStr != "" {
		id, _ := strconv.ParseInt(idStr, 10, 64)
		p, err := s.Store.Product(r.Context(), id)
		if err != nil || p.SellerID != sl.ID {
			s.notFound(w, r, "product")
			return
		}
		vs, _ := s.Store.Variants(r.Context(), p.ID)
		imgs, _ := s.Store.ImageIDs(r.Context(), p.ID)
		data["P"], data["Variants"], data["Images"] = p, vs, imgs
		data["Values"] = map[string]string{"title": p.Title, "category": p.Category, "price": fmt.Sprintf("%.2f", float64(p.PriceCents)/100), "description": p.Description, "specs": p.Specs,
			"art": p.Art, "color": "#" + strings.TrimPrefix(p.ArtColor, "#")}
		data["Title"] = "Edit " + p.Title
	} else {
		data["Title"] = "New product"
	}
	s.render(w, r, "seller_product", http.StatusOK, data)
}

func (s *Server) productSave(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	var existing *store.Product
	if idStr := r.PathValue("id"); idStr != "" {
		id, _ := strconv.ParseInt(idStr, 10, 64)
		p, err := s.Store.Product(ctx, id)
		if err != nil || p.SellerID != sl.ID {
			s.notFound(w, r, "product")
			return
		}
		existing = &p
	}
	v := map[string]string{}
	for _, k := range []string{"title", "category", "price", "description", "specs", "art", "color"} {
		v[k] = strings.TrimSpace(r.FormValue(k))
	}
	errs := map[string]string{}
	if len(v["title"]) < 3 || len(v["title"]) > 90 {
		errs["title"] = "Give the product a title of 3 to 90 characters."
	}
	if store.CategoryName(v["category"]) == v["category"] {
		errs["category"] = "Choose a category."
	}
	price := dollars(v["price"])
	if price < 100 || price > 500000 {
		errs["price"] = "Enter a price between 1 and 5000 dollars, such as 24 or 24.50."
	}
	if len(v["description"]) < 20 {
		errs["description"] = "Describe the product in at least a couple of sentences, so buyers know what they are getting."
	}
	var variants []store.Variant
	ids, names, stocks, prices := r.Form["v_id"], r.Form["v_name"], r.Form["v_stock"], r.Form["v_price"]
	for i := range names {
		name := strings.TrimSpace(names[i])
		if name == "" {
			continue
		}
		stock, err := strconv.Atoi(strings.TrimSpace(at(stocks, i)))
		if err != nil || stock < 0 || stock > 100000 {
			errs["variants"] = "Each option needs a stock number, 0 or more."
			continue
		}
		vr := store.Variant{Name: name, Stock: stock}
		vr.ID, _ = strconv.ParseInt(at(ids, i), 10, 64)
		if p := dollars(at(prices, i)); p > 0 {
			vr.PriceCents = &p
		}
		variants = append(variants, vr)
	}
	if len(variants) == 0 && errs["variants"] == "" {
		errs["variants"] = "Add at least one option, even if it is just \"Standard\", with how many you have."
	}
	if len(errs) > 0 {
		data := map[string]any{"S": sl, "Kinds": ArtKinds, "Errors": errs, "Values": v, "Title": "Fix the product details"}
		if existing != nil {
			vs, _ := s.Store.Variants(ctx, existing.ID)
			imgs, _ := s.Store.ImageIDs(ctx, existing.ID)
			data["P"], data["Variants"], data["Images"] = *existing, vs, imgs
		}
		s.render(w, r, "seller_product", http.StatusUnprocessableEntity, data)
		return
	}
	color := strings.TrimPrefix(v["color"], "#")
	if _, ok := parseHex(color); !ok {
		color = "b5654a"
	}
	if existing == nil {
		p := store.Product{SellerID: sl.ID, Slug: slugify(v["title"]), Title: v["title"], Description: v["description"], Specs: v["specs"], Category: v["category"], PriceCents: price,
			Status: "draft", Art: v["art"], ArtColor: color}
		var created store.Product
		var err error
		for i := 0; i < 20; i++ {
			if i > 0 {
				p.Slug = fmt.Sprintf("%s-%d", slugify(v["title"]), i+1)
			}
			if created, err = s.Store.CreateProduct(ctx, p, variants); !errors.Is(err, store.ErrConflict) {
				break
			}
		}
		if err != nil {
			s.fail(w, r, "save the product", err)
			return
		}
		back(w, r, fmt.Sprintf("/seller/products/%d", created.ID), "msg", "Saved as a draft. Add photos if you have them, then publish when it is ready.")
		return
	}
	if err := s.Store.UpdateProduct(ctx, existing.ID, sl.ID, v["title"], v["description"], v["specs"], v["category"], price); err != nil {
		s.fail(w, r, "save the product", err)
		return
	}
	if err := s.Store.SetVariants(ctx, existing.ID, sl.ID, variants); err != nil {
		s.fail(w, r, "save the options", err)
		return
	}
	back(w, r, fmt.Sprintf("/seller/products/%d", existing.ID), "msg", "Saved.")
}

func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return ""
}

func (s *Server) productStatus(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := s.Store.Product(r.Context(), id)
	if err != nil || p.SellerID != sl.ID {
		s.notFound(w, r, "product")
		return
	}
	to := r.FormValue("to")
	path := fmt.Sprintf("/seller/products/%d", id)
	switch {
	case p.Status == "hidden":
		back(w, r, path, "err", "The marketplace hid this listing. Contact support to have it looked at again.")
	case to != "published" && to != "draft":
		back(w, r, path, "err", "Choose publish or unpublish.")
	default:
		if to == "published" {
			vs, _ := s.Store.Variants(r.Context(), id)
			stock := 0
			for _, v := range vs {
				stock += v.Stock
			}
			if stock == 0 {
				back(w, r, path, "err", "Add stock to at least one option before publishing.")
				return
			}
		}
		if err := s.Store.SetProductStatus(r.Context(), id, to); err != nil {
			s.fail(w, r, "change the listing", err)
			return
		}
		msg := "Published. It is in the shop" + map[bool]string{true: "", false: " once your store is approved"}[sl.Status == "approved"] + "."
		if to == "draft" {
			msg = "Unpublished. It is hidden from the shop and can be published again."
		}
		back(w, r, path, "msg", msg)
	}
}

func (s *Server) productImage(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	path := fmt.Sprintf("/seller/products/%d", id)
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	f, _, err := r.FormFile("image")
	if err != nil {
		back(w, r, path, "err", "Choose a photo to upload (JPEG, PNG or WebP, up to 3 MB).")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 3<<20+1))
	if err != nil || len(data) > 3<<20 {
		back(w, r, path, "err", "That photo is larger than 3 MB. Resize it and try again.")
		return
	}
	ct := http.DetectContentType(data)
	if ct != "image/jpeg" && ct != "image/png" && ct != "image/webp" {
		back(w, r, path, "err", "That file is not a JPEG, PNG or WebP photo.")
		return
	}
	if n, _ := s.Store.ImageIDs(r.Context(), id); len(n) >= 6 {
		back(w, r, path, "err", "A product can have up to 6 photos. Remove one first.")
		return
	}
	if _, err := s.Store.AddImage(r.Context(), id, sl.ID, ct, data); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r, "product")
			return
		}
		s.fail(w, r, "save the photo", err)
		return
	}
	back(w, r, path, "msg", "Photo added.")
}

func (s *Server) productImageDelete(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	pid, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	img, _ := strconv.ParseInt(r.PathValue("img"), 10, 64)
	if err := s.Store.DeleteImage(r.Context(), img, sl.ID); err != nil {
		s.fail(w, r, "remove the photo", err)
		return
	}
	back(w, r, fmt.Sprintf("/seller/products/%d", pid), "msg", "Photo removed.")
}

func (s *Server) sellerOrders(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	rows, err := s.Store.SellerOrders(r.Context(), sl.ID)
	if err != nil {
		s.fail(w, r, "load your orders", err)
		return
	}
	s.render(w, r, "seller_orders", http.StatusOK, map[string]any{"Title": "Orders", "S": sl, "Rows": rows})
}

func (s *Server) sellerOrder(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	row, err := s.Store.SellerOrder(r.Context(), id, sl.ID)
	if err != nil || row.Status == "pending_payment" {
		s.notFound(w, r, "order")
		return
	}
	next := map[string]string{"paid": "processing", "processing": "shipped", "shipped": "delivered"}[row.Status]
	disputes, _ := s.Store.DisputesOfSellerOrder(r.Context(), row.ID)
	s.render(w, r, "seller_order", http.StatusOK, map[string]any{"Disputes": disputes, "Title": "Order " + row.OrderID, "S": sl, "Row": row, "Next": next,
		"NextLabel": map[string]string{"processing": "Start preparing", "shipped": "Mark as shipped", "delivered": "Mark as delivered"}[next],
		"CanCancel": row.Status == "paid" || row.Status == "processing"})
}

func (s *Server) fulfil(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	path := fmt.Sprintf("/seller/orders/%d", id)
	to, tracking := r.FormValue("to"), strings.TrimSpace(r.FormValue("tracking"))
	if len(tracking) > 120 {
		back(w, r, path, "err", "The tracking reference is too long. Use the carrier's tracking number.")
		return
	}
	switch err := s.Store.SetFulfilment(r.Context(), id, sl.ID, to, tracking); {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r, "order")
	case errors.Is(err, store.ErrForbidden):
		back(w, r, path, "err", "That step is not allowed from the order's current state. Reload the page to see what is next.")
	case err != nil:
		s.fail(w, r, "update the order", err)
	default:
		back(w, r, path, "msg", "Order updated. The buyer sees it on their order page.")
	}
}

func (s *Server) storeForm(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	s.render(w, r, "seller_store", http.StatusOK, map[string]any{"Title": "Store details", "S": sl,
		"Values": map[string]string{"name": sl.Name, "tagline": sl.Tagline, "about": sl.About, "location": sl.Location, "contact": sl.ContactEmail, "accent": sl.Accent}})
}

func (s *Server) storeSave(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	v := map[string]string{}
	for _, k := range []string{"name", "tagline", "about", "location", "contact", "accent"} {
		v[k] = strings.TrimSpace(r.FormValue(k))
	}
	errs := map[string]string{}
	if len(v["name"]) < 3 || len(v["name"]) > 60 {
		errs["name"] = "Give your store a name of 3 to 60 characters."
	}
	if len(v["about"]) < 20 {
		errs["about"] = "Tell buyers about your work in at least 20 characters."
	}
	if _, ok := parseHex(v["accent"]); !ok {
		v["accent"] = sl.Accent
	}
	if len(errs) > 0 {
		s.render(w, r, "seller_store", http.StatusUnprocessableEntity, map[string]any{"Title": "Store details", "S": sl, "Errors": errs, "Values": v})
		return
	}
	if err := s.Store.UpdateSeller(r.Context(), sl.ID, v["name"], v["tagline"], v["about"], v["location"], v["contact"], v["accent"]); err != nil {
		s.fail(w, r, "save your store", err)
		return
	}
	back(w, r, "/seller/store", "msg", "Saved.")
}

func (s *Server) finances(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	st, err := s.Store.SellerStats(r.Context(), sl.ID)
	if err != nil {
		s.fail(w, r, "load your finances", err)
		return
	}
	rows, _ := s.Store.SellerOrders(r.Context(), sl.ID)
	s.render(w, r, "seller_finances", http.StatusOK, map[string]any{"Title": "Finances", "S": sl, "Stats": st, "Rows": rows, "Fee": store.FeePercent})
}
