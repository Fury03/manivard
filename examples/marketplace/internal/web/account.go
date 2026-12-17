package web

import (
	"errors"
	"net/http"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

func (s *Server) account(w http.ResponseWriter, r *http.Request, u *store.User) {
	orders, err := s.Store.UserOrders(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, "load your orders", err)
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
	s.render(w, r, "account", http.StatusOK, map[string]any{"Title": "Your account", "Rows": rows})
}

func (s *Server) orderDetail(w http.ResponseWriter, r *http.Request, u *store.User) {
	o, ok := s.ownOrder(w, r, u)
	if !ok {
		return
	}
	parts, _ := s.Store.Parts(r.Context(), o.ID)
	evs, _ := s.Store.OrderEvents(r.Context(), o.ID)
	cancellable := o.Status == "pending_payment" || o.Status == "verifying"
	if o.Status == "paid" {
		for _, p := range parts {
			cancellable = cancellable || p.Status == "paid" || p.Status == "processing"
		}
	}
	reviewable := map[int64]bool{}
	for _, p := range parts {
		if p.Status != "delivered" {
			continue
		}
		for _, it := range p.Items {
			if can, _ := s.Store.CanReview(r.Context(), o.UserID, it.ProductID); can {
				reviewable[it.ProductID] = true
			}
		}
	}
	disputes := map[int64][]store.Dispute{}
	if ds, err := s.Store.DisputesOfOrder(r.Context(), o.ID); err == nil {
		for _, d := range ds {
			disputes[d.SellerOrderID] = append(disputes[d.SellerOrderID], d)
		}
	}
	s.render(w, r, "order", http.StatusOK, map[string]any{"Disputes": disputes, "Title": "Order " + o.ID, "O": o, "Parts": parts, "Events": evs, "Cancellable": cancellable,
		"Reviewable": reviewable, "Pending": o.Status == "pending_payment" || o.Status == "verifying"})
}

func (s *Server) cancelOrder(w http.ResponseWriter, r *http.Request, u *store.User) {
	id := r.PathValue("id")
	switch err := s.Store.Cancel(r.Context(), id, u.ID); {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r, "order")
	case errors.Is(err, store.ErrForbidden):
		back(w, r, "/account/orders/"+id, "err", "This order can no longer be cancelled: its items have shipped or it is already closed.")
	case err != nil:
		s.fail(w, r, "cancel the order", err)
	default:
		back(w, r, "/account/orders/"+id, "msg", "Your order was cancelled.")
	}
}
