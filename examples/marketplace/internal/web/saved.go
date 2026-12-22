package web

import (
	"net/http"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// toggleSaved saves or unsaves a product for the signed-in buyer, then returns to where they were.
func (s *Server) toggleSaved(w http.ResponseWriter, r *http.Request, u *store.User) {
	next := localPath(r.FormValue("next"))
	if next == "" {
		next = "/account/saved"
	}
	p, err := s.Store.ProductBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		s.notFound(w, r, "product")
		return
	}
	if _, err := s.Store.ToggleSaved(r.Context(), u.ID, p.ID); err != nil {
		s.fail(w, r, "save the item", err)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) savedPage(w http.ResponseWriter, r *http.Request, u *store.User) {
	cards, err := s.Store.SavedCards(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, "load your saved items", err)
		return
	}
	s.render(w, r, "saved", http.StatusOK, map[string]any{"Title": "Saved items", "User": u, "Cards": cards, "Tab": "saved"})
}

// paymentsPage lists what the buyer has paid, one row per order that reached payment.
func (s *Server) paymentsPage(w http.ResponseWriter, r *http.Request, u *store.User) {
	orders, err := s.Store.UserOrders(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, "load your payments", err)
		return
	}
	var paid []store.Order
	for _, o := range orders {
		if o.PaidAt != nil || o.Status == "refunded" {
			paid = append(paid, o)
		}
	}
	s.render(w, r, "payments", http.StatusOK, map[string]any{"Title": "Payments", "User": u, "Rows": paid, "Tab": "payments"})
}

func (s *Server) notificationsPage(w http.ResponseWriter, r *http.Request, u *store.User) {
	list, err := s.Store.BuyerNotifications(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, "load your notifications", err)
		return
	}
	s.render(w, r, "notifications", http.StatusOK, map[string]any{"Title": "Notifications", "User": u, "List": list, "Tab": "notifications"})
}
