package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// disputeRole says how the signed-in account relates to a thread: the buyer who opened it, the
// seller it is about, or the admin. Anyone else gets "" and is told there is no such dispute.
func disputeRole(u *store.User, d store.Dispute) string {
	switch {
	case u.Role == "admin":
		return "admin"
	case u.ID == d.BuyerID:
		return "buyer"
	case u.ID == d.SellerUserID:
		return "seller"
	}
	return ""
}

func (s *Server) openDispute(w http.ResponseWriter, r *http.Request, u *store.User) {
	orderID := r.PathValue("id")
	orderPath := "/account/orders/" + orderID
	so, _ := strconv.ParseInt(r.FormValue("part"), 10, 64)
	body := strings.TrimSpace(r.FormValue("body"))
	if len(body) < 10 || len(body) > 2000 {
		back(w, r, orderPath, "err", "Describe what went wrong in at least a sentence (up to 2000 characters).")
		return
	}
	id, err := s.Store.OpenDispute(r.Context(), u.ID, orderID, so, body)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r, "order")
	case errors.Is(err, store.ErrForbidden):
		back(w, r, orderPath, "err", "A dispute can be opened once the order is paid, and not after it was cancelled or refunded.")
	case errors.Is(err, store.ErrConflict):
		back(w, r, orderPath, "err", "There is already an open dispute about this seller's parcel. Add to it instead.")
	case err != nil:
		s.fail(w, r, "open the dispute", err)
	default:
		back(w, r, fmt.Sprintf("/disputes/%d", id), "msg", "Your dispute was opened. The seller and the marketplace team can see it.")
	}
}

func (s *Server) loadDispute(w http.ResponseWriter, r *http.Request, u *store.User) (store.Dispute, string, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d, err := s.Store.Dispute(r.Context(), id)
	if err != nil {
		s.notFound(w, r, "dispute")
		return d, "", false
	}
	role := disputeRole(u, d)
	if role == "" {
		s.notFound(w, r, "dispute")
		return d, "", false
	}
	return d, role, true
}

func (s *Server) disputePage(w http.ResponseWriter, r *http.Request, u *store.User) {
	d, role, ok := s.loadDispute(w, r, u)
	if !ok {
		return
	}
	msgs, _ := s.Store.DisputeMessages(r.Context(), d.ID)
	o, _ := s.Store.Order(r.Context(), d.OrderID)
	s.render(w, r, "dispute", http.StatusOK, map[string]any{"Title": fmt.Sprintf("Dispute about %s", d.OrderID), "D": d, "Msgs": msgs, "Role": role, "O": o, "Open": d.Status == "open"})
}

func (s *Server) disputeReply(w http.ResponseWriter, r *http.Request, u *store.User) {
	d, role, ok := s.loadDispute(w, r, u)
	if !ok {
		return
	}
	path := fmt.Sprintf("/disputes/%d", d.ID)
	body := strings.TrimSpace(r.FormValue("body"))
	if len(body) == 0 || len(body) > 2000 {
		back(w, r, path, "err", "Write a message of up to 2000 characters.")
		return
	}
	switch err := s.Store.AddDisputeMessage(r.Context(), d.ID, u.ID, role, body); {
	case errors.Is(err, store.ErrForbidden):
		back(w, r, path, "err", "This dispute is resolved, so it no longer takes messages. Open a new one if the problem is not fixed.")
	case err != nil:
		s.fail(w, r, "send your message", err)
	default:
		http.Redirect(w, r, path, http.StatusSeeOther)
	}
}

func (s *Server) disputeResolve(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	path := fmt.Sprintf("/disputes/%d", id)
	outcome := strings.TrimSpace(r.FormValue("outcome"))
	if len(outcome) < 5 || len(outcome) > 1000 {
		back(w, r, path, "err", "Say what was decided, in a sentence or two, so both sides can read it.")
		return
	}
	switch err := s.Store.ResolveDispute(r.Context(), id, u.ID, outcome); {
	case errors.Is(err, store.ErrForbidden):
		back(w, r, path, "err", "This dispute is already resolved.")
	case err != nil:
		s.fail(w, r, "resolve the dispute", err)
	default:
		s.audit(r, u, "resolve dispute", "dispute", strconv.FormatInt(id, 10), outcome)
		back(w, r, path, "msg", "Dispute resolved.")
	}
}

func (s *Server) sellerDisputes(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	ds, err := s.Store.DisputesOfSeller(r.Context(), sl.ID)
	if err != nil {
		s.fail(w, r, "load your disputes", err)
		return
	}
	s.render(w, r, "seller_disputes", http.StatusOK, map[string]any{"Title": "Disputes", "S": sl, "Rows": ds})
}

func (s *Server) adminDisputes(w http.ResponseWriter, r *http.Request, u *store.User) {
	ds, err := s.Store.AllDisputes(r.Context())
	if err != nil {
		s.fail(w, r, "load the disputes", err)
		return
	}
	s.render(w, r, "admin_disputes", http.StatusOK, map[string]any{"Title": "Disputes", "Rows": ds})
}
