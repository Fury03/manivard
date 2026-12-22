package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// ask records a signed-in buyer's question about a product.
func (s *Server) ask(w http.ResponseWriter, r *http.Request, u *store.User) {
	p, err := s.Store.ProductBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		s.notFound(w, r, "product")
		return
	}
	switch err := s.Store.AskSeller(r.Context(), u.ID, p.ID, r.FormValue("question")); {
	case errors.Is(err, store.ErrInvalid):
		back(w, r, "/p/"+p.Slug, "err", "Write a question of 1 to 1000 characters. Nothing was sent.")
	case err != nil:
		s.fail(w, r, "send your question", err)
	default:
		back(w, r, "/account/enquiries", "msg", "Sent to the seller. Their answer appears here and on the product page.")
	}
}

func (s *Server) buyerEnquiries(w http.ResponseWriter, r *http.Request, u *store.User) {
	list, err := s.Store.BuyerEnquiries(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, "load your questions", err)
		return
	}
	s.render(w, r, "enquiries", http.StatusOK, map[string]any{"Title": "Your questions", "User": u, "List": list, "Tab": "enquiries"})
}

func (s *Server) sellerEnquiries(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	list, err := s.Store.SellerEnquiries(r.Context(), sl.ID)
	if err != nil {
		s.fail(w, r, "load your enquiries", err)
		return
	}
	s.render(w, r, "seller_enquiries", http.StatusOK, map[string]any{"Title": "Enquiries", "S": sl, "List": list})
}

func (s *Server) answerEnquiry(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	switch err := s.Store.AnswerEnquiry(r.Context(), sl.ID, id, r.FormValue("answer")); {
	case errors.Is(err, store.ErrInvalid):
		back(w, r, "/seller/enquiries", "err", "Write an answer of 1 to 2000 characters. Nothing was sent.")
	case errors.Is(err, store.ErrNotFound):
		back(w, r, "/seller/enquiries", "err", "That question is not yours to answer, or it was already answered.")
	case err != nil:
		s.fail(w, r, "send your answer", err)
	default:
		back(w, r, "/seller/enquiries", "msg", "Answer sent. It now shows on the product page.")
	}
}
