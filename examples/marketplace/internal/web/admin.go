package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

func (s *Server) adminHome(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	st, err := s.Store.AdminStats(ctx)
	if err != nil {
		s.fail(w, r, "load the overview", err)
		return
	}
	attention, _ := s.Store.AdminOrders(ctx, true)
	pending, _ := s.Store.Sellers(ctx, "pending")
	reports, _ := s.Store.Reports(ctx)
	var open []store.Report
	for _, rp := range reports {
		if rp.Status == "open" {
			open = append(open, rp)
		}
	}
	s.render(w, r, "admin", http.StatusOK, map[string]any{"Title": "Admin", "Stats": st, "Attention": attention, "Pending": pending, "Reports": open})
}

func (s *Server) adminSellers(w http.ResponseWriter, r *http.Request, u *store.User) {
	all, err := s.Store.Sellers(r.Context(), "")
	if err != nil {
		s.fail(w, r, "load the sellers", err)
		return
	}
	s.render(w, r, "admin_sellers", http.StatusOK, map[string]any{"Title": "Sellers", "Sellers": all})
}

func (s *Server) adminSellerSet(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	sl, err := s.Store.Seller(r.Context(), id)
	if err != nil {
		s.notFound(w, r, "seller")
		return
	}
	status, verified := sl.Status, sl.Verified
	switch r.FormValue("do") {
	case "approve":
		status = "approved"
	case "suspend":
		status = "suspended"
	case "verify":
		verified = true
	case "unverify":
		verified = false
	default:
		back(w, r, "/admin/sellers", "err", "Choose an action.")
		return
	}
	if err := s.Store.SetSellerStatus(r.Context(), id, status, verified); err != nil {
		s.fail(w, r, "update the seller", err)
		return
	}
	s.audit(r, u, r.FormValue("do"), "seller", sl.Slug, sl.Name)
	back(w, r, "/admin/sellers", "msg", sl.Name+" updated.")
}

func (s *Server) adminProducts(w http.ResponseWriter, r *http.Request, u *store.User) {
	cards, total, err := s.Store.Search(r.Context(), store.Filter{AllStatus: true, PageSize: 100, Q: r.URL.Query().Get("q"), Page: queryInt(r, "page")})
	if err != nil {
		s.fail(w, r, "load the products", err)
		return
	}
	reports, _ := s.Store.Reports(r.Context())
	s.render(w, r, "admin_products", http.StatusOK, map[string]any{"Title": "Products", "Cards": cards, "Total": total, "Q": r.URL.Query().Get("q"), "Reports": reports})
}

func (s *Server) adminProductSet(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := s.Store.Product(r.Context(), id)
	if err != nil {
		s.notFound(w, r, "product")
		return
	}
	to := "hidden"
	if r.FormValue("do") == "restore" {
		to = "draft" // the seller publishes again
	}
	if err := s.Store.SetProductStatus(r.Context(), id, to); err != nil {
		s.fail(w, r, "moderate the product", err)
		return
	}
	msg := p.Title + " is hidden from the shop."
	if to == "draft" {
		msg = p.Title + " was restored as a draft; its seller can publish it again."
	}
	s.audit(r, u, map[string]string{"hidden": "hide", "draft": "restore"}[to], "product", p.Slug, p.Title)
	back(w, r, "/admin/products", "msg", msg)
}

func (s *Server) adminOrders(w http.ResponseWriter, r *http.Request, u *store.User) {
	attention := r.URL.Query().Get("show") != "all"
	orders, err := s.Store.AdminOrders(r.Context(), attention)
	if err != nil {
		s.fail(w, r, "load the orders", err)
		return
	}
	type row struct {
		store.Order
		Parts []store.SellerOrder
	}
	var rows []row
	for _, o := range orders {
		parts, _ := s.Store.Parts(r.Context(), o.ID)
		rows = append(rows, row{o, parts})
	}
	s.render(w, r, "admin_orders", http.StatusOK, map[string]any{"Title": "Orders", "Rows": rows, "Attention": attention, "Now": time.Now()})
}

func (s *Server) adminOrderSet(w http.ResponseWriter, r *http.Request, u *store.User) {
	id := r.PathValue("id")
	switch r.FormValue("do") {
	case "refunded":
		so, _ := strconv.ParseInt(r.FormValue("part"), 10, 64)
		ref := strings.TrimSpace(r.FormValue("ref"))
		if ref == "" || len(ref) > 200 {
			back(w, r, "/admin/orders", "err", "Enter the reference of the refund you sent, such as the transaction hash.")
			return
		}
		if err := s.Store.MarkRefunded(r.Context(), so, ref); err != nil {
			back(w, r, "/admin/orders", "err", "That part is not waiting for a refund.")
			return
		}
		s.audit(r, u, "record refund", "order", id, ref)
		back(w, r, "/admin/orders", "msg", "Refund recorded for order "+id+".")
	case "clear":
		if err := s.Store.ClearFlag(r.Context(), id); err != nil {
			s.fail(w, r, "clear the flag", err)
			return
		}
		s.audit(r, u, "clear flag", "order", id, "")
		back(w, r, "/admin/orders", "msg", "Order "+id+" marked as handled.")
	default:
		back(w, r, "/admin/orders", "err", "Choose an action.")
	}
}

func (s *Server) adminReportClose(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.Store.CloseReport(r.Context(), id); err != nil {
		s.fail(w, r, "close the report", err)
		return
	}
	s.audit(r, u, "close report", "report", strconv.FormatInt(id, 10), "")
	back(w, r, "/admin", "msg", "Report closed.")
}

func (s *Server) demo(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "demo", http.StatusOK, map[string]any{"Title": "Demo controls", "Up": s.Pay.Up.Load(), "Log": s.Pay.Recent(), "URL": strings.TrimRight(s.PublicURL, "/") + "/hooks/manivard"})
}

func (s *Server) demoEndpoint(w http.ResponseWriter, r *http.Request) {
	switch r.FormValue("state") {
	case "down":
		s.Pay.Up.Store(false)
	case "up":
		s.Pay.Up.Store(true)
	default:
		http.Error(w, "state is up or down", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/demo", http.StatusSeeOther)
}

func (s *Server) demoState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	st := "up"
	if !s.Pay.Up.Load() {
		st = "down"
	}
	_, _ = w.Write([]byte(`{"endpoint":"` + st + `"}`))
}

// audit records what an admin just did. A failure to write the log is logged, not shown: the action itself already happened.
func (s *Server) audit(r *http.Request, u *store.User, action, targetType, targetID, detail string) {
	if err := s.Store.Audit(r.Context(), u.ID, action, targetType, targetID, detail); err != nil {
		s.Log.Error("audit log write failed", "action", action, "target", targetType+" "+targetID, "err", err)
	}
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, u *store.User) {
	log, err := s.Store.AuditLog(r.Context(), 200)
	if err != nil {
		s.fail(w, r, "load the audit log", err)
		return
	}
	s.render(w, r, "admin_audit", http.StatusOK, map[string]any{"Title": "Audit log", "Log": log})
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, u *store.User) {
	list, err := s.Store.AdminUsers(r.Context(), 200)
	if err != nil {
		s.fail(w, r, "load the accounts", err)
		return
	}
	s.render(w, r, "admin_users", http.StatusOK, map[string]any{"Title": "Accounts", "Users": list})
}
