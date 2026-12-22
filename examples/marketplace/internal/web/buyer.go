package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	popular, _, err := s.Store.Search(ctx, store.Filter{Sort: "popular", PageSize: 4})
	if err != nil {
		s.fail(w, r, "load the shop", err)
		return
	}
	fresh, _, _ := s.Store.Search(ctx, store.Filter{PageSize: 8})
	gifts, _, _ := s.Store.Search(ctx, store.Filter{MaxCents: 3000, Sort: "price_asc", PageSize: 4})
	sellers, _ := s.Store.Sellers(ctx, "approved")
	if len(sellers) > 3 {
		sellers = sellers[:3]
	}
	type featured struct {
		store.Seller
		Cards []store.Card
	}
	var feat []featured
	for _, sl := range sellers {
		cs, _, _ := s.Store.Search(ctx, store.Filter{SellerID: sl.ID, PageSize: 3, Sort: "popular"})
		feat = append(feat, featured{sl, cs})
	}
	s.render(w, r, "home", http.StatusOK, map[string]any{"Popular": popular, "Fresh": fresh, "Gifts": gifts, "Featured": feat})
}

func queryInt(r *http.Request, k string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(k))
	return n
}

// dollars reads "12" or "12.50" as cents; 0 if empty or invalid.
func dollars(s string) int64 {
	s = strings.TrimSpace(strings.TrimPrefix(s, "$"))
	if s == "" {
		return 0
	}
	whole, frac, _ := strings.Cut(s, ".")
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 || len(frac) > 2 {
		return 0
	}
	f := int64(0)
	if frac != "" {
		if f, err = strconv.ParseInt((frac + "0")[:2], 10, 64); err != nil {
			return 0
		}
	}
	return w*100 + f
}

func (s *Server) shop(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	f := store.Filter{Q: strings.TrimSpace(q.Get("q")), Category: r.PathValue("category"), MinCents: dollars(q.Get("min")), MaxCents: dollars(q.Get("max")),
		InStock: q.Get("stock") == "1", Sort: q.Get("sort"), Page: queryInt(r, "page"), PageSize: 12}
	if f.Category == "" {
		f.Category = q.Get("category")
	}
	if f.Category != "" && store.CategoryName(f.Category) == f.Category {
		s.notFound(w, r, "category")
		return
	}
	if sl := q.Get("seller"); sl != "" {
		if sel, err := s.Store.SellerBySlug(ctx, sl); err == nil {
			f.SellerID = sel.ID
		}
	}
	cards, total, err := s.Store.Search(ctx, f)
	if err != nil {
		s.fail(w, r, "search the shop", err)
		return
	}
	sellers, _ := s.Store.Sellers(ctx, "approved")
	pages := (total + f.PageSize - 1) / f.PageSize
	page := max(f.Page, 1)
	// Links to other pages keep the filters.
	keep := func(page int) string {
		v := r.URL.Query()
		v.Set("page", strconv.Itoa(page))
		return r.URL.Path + "?" + v.Encode()
	}
	title := "Shop"
	if f.Category != "" {
		title = store.CategoryName(f.Category)
	}
	s.render(w, r, "shop", http.StatusOK, map[string]any{
		"Title": title, "Cards": cards, "Total": total, "Q": f.Q, "Category": f.Category, "Seller": q.Get("seller"), "Min": q.Get("min"), "Max": q.Get("max"),
		"Stock": f.InStock, "Sort": f.Sort, "Sellers": sellers, "Page": page, "Pages": pages,
		"Prev": keep(page - 1), "Next": keep(page + 1), "Filtered": f.Q != "" || f.MinCents > 0 || f.MaxCents > 0 || f.InStock || q.Get("seller") != "",
	})
}

func (s *Server) product(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.Store.ProductBySlug(ctx, r.PathValue("slug"))
	if err != nil {
		s.notFound(w, r, "product")
		return
	}
	c, err := s.Store.Card(ctx, p.ID)
	if err != nil {
		s.fail(w, r, "load the product", err)
		return
	}
	sl, _ := s.Store.Seller(ctx, p.SellerID)
	u := user(r)
	// Drafts, hidden listings and unapproved sellers are not public; the owner and the admin may look.
	owner := false
	if u != nil && (u.Role == "admin" || u.ID == sl.UserID) {
		owner = true
	}
	if (p.Status != "published" || sl.Status != "approved") && !owner {
		s.notFound(w, r, "product")
		return
	}
	vs, _ := s.Store.Variants(ctx, p.ID)
	imgs, _ := s.Store.ImageIDs(ctx, p.ID)
	reviews, _ := s.Store.Reviews(ctx, p.ID)
	answers, _ := s.Store.ProductAnswers(ctx, p.ID)
	related, _, _ := s.Store.Search(ctx, store.Filter{Category: p.Category, PageSize: 5})
	var rel []store.Card
	for _, x := range related {
		if x.ID != p.ID && len(rel) < 4 {
			rel = append(rel, x)
		}
	}
	can, saved := false, false
	if u != nil {
		can, _ = s.Store.CanReview(ctx, u.ID, p.ID)
		saved, _ = s.Store.IsSaved(ctx, u.ID, p.ID)
	}
	type opt struct {
		store.Variant
		Cents int64
	}
	var opts []opt
	inStock := false
	for _, v := range vs {
		opts = append(opts, opt{v, v.Price(p)})
		inStock = inStock || v.Stock > 0
	}
	s.render(w, r, "product", http.StatusOK, map[string]any{"Title": p.Title, "P": p, "Card": c, "Saved": saved, "Answers": answers, "Seller": sl, "Options": opts, "Images": imgs, "Reviews": reviews,
		"Related": rel, "CanReview": can, "InStock": inStock, "Draft": p.Status != "published" || sl.Status != "approved",
		"Free": store.FreeStandardOver, "Specs": splitLines(p.Specs), "SellerRating": sellerRating(ctx, s.Store, sl.ID)})
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.ProductBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		s.notFound(w, r, "product")
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	if len(reason) < 5 || len(reason) > 1000 {
		back(w, r, "/p/"+p.Slug, "err", "Say what is wrong with the listing, in a sentence or two.")
		return
	}
	var uid int64
	if u := user(r); u != nil {
		uid = u.ID
	}
	if err := s.Store.AddReport(r.Context(), p.ID, uid, reason); err != nil {
		s.fail(w, r, "send your report", err)
		return
	}
	back(w, r, "/p/"+p.Slug, "msg", "Thank you. The marketplace team will look at this listing.")
}

func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	if u == nil {
		http.Redirect(w, r, "/login?next="+r.URL.Path, http.StatusSeeOther)
		return
	}
	p, err := s.Store.ProductBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		s.notFound(w, r, "product")
		return
	}
	rating, _ := strconv.Atoi(r.FormValue("rating"))
	body := strings.TrimSpace(r.FormValue("body"))
	if rating < 1 || rating > 5 || len(body) > 2000 {
		back(w, r, "/p/"+p.Slug, "err", "Choose a rating from 1 to 5. A written review is optional and up to 2000 characters.")
		return
	}
	switch err := s.Store.AddReview(r.Context(), u.ID, p.ID, rating, body); {
	case errors.Is(err, store.ErrForbidden):
		back(w, r, "/p/"+p.Slug, "err", "Only buyers whose order for this item was delivered can review it, once.")
	case err != nil:
		s.fail(w, r, "save your review", err)
	default:
		back(w, r, "/p/"+p.Slug, "msg", "Thank you for your review.")
	}
}

func (s *Server) sellers(w http.ResponseWriter, r *http.Request) {
	sellers, err := s.Store.Sellers(r.Context(), "approved")
	if err != nil {
		s.fail(w, r, "load the sellers", err)
		return
	}
	type row struct {
		store.Seller
		Cards []store.Card
		Count int
	}
	var rows []row
	for _, sl := range sellers {
		cs, n, _ := s.Store.Search(r.Context(), store.Filter{SellerID: sl.ID, PageSize: 3, Sort: "popular"})
		rows = append(rows, row{sl, cs, n})
	}
	ratings, _ := s.Store.SellerRatings(r.Context())
	s.render(w, r, "sellers", http.StatusOK, map[string]any{"Title": "Sellers", "Rows": rows, "Ratings": ratings})
}

func (s *Server) sellerPage(w http.ResponseWriter, r *http.Request) {
	sl, err := s.Store.SellerBySlug(r.Context(), r.PathValue("slug"))
	u := user(r)
	if err != nil || (sl.Status != "approved" && (u == nil || (u.Role != "admin" && u.ID != sl.UserID))) {
		s.notFound(w, r, "seller")
		return
	}
	cards, total, err := s.Store.Search(r.Context(), store.Filter{SellerID: sl.ID, Sort: r.URL.Query().Get("sort"), PageSize: 48, AllStatus: false})
	if err != nil {
		s.fail(w, r, "load the seller", err)
		return
	}
	ratings, _ := s.Store.SellerRatings(r.Context())
	s.render(w, r, "seller", http.StatusOK, map[string]any{"Title": sl.Name, "S": sl, "Cards": cards, "Total": total, "Rating": ratings[sl.ID]})
}

func (s *Server) policy(name string) http.HandlerFunc {
	titles := map[string]string{"help": "Help and contact", "delivery": "Delivery", "refunds": "Refunds and cancellations", "terms": "Terms of use",
		"privacy": "Privacy", "fees": "Selling and fees", "about": "About Kettle & Kiln"}
	return func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, name, http.StatusOK, map[string]any{"Title": titles[name], "Methods": store.DeliveryMethods})
	}
}

func sellerRating(ctx context.Context, st *store.Store, id int64) store.Rating {
	r, _ := st.SellerRatings(ctx)
	return r[id]
}
