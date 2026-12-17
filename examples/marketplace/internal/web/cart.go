package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

type cartGroup struct {
	SellerID   int64
	SellerName string
	SellerSlug string
	Lines      []store.CartLine
	Subtotal   int64
	FreeLeft   int64 // how much more makes standard delivery free; 0 once it is
}

func groupLines(lines []store.CartLine) (groups []cartGroup, subtotal int64, ok bool) {
	ok = true
	idx := map[int64]int{}
	for _, l := range lines {
		i, seen := idx[l.SellerID]
		if !seen {
			i = len(groups)
			idx[l.SellerID] = i
			groups = append(groups, cartGroup{SellerID: l.SellerID, SellerName: l.SellerName, SellerSlug: l.SellerSlug})
		}
		groups[i].Lines = append(groups[i].Lines, l)
		groups[i].Subtotal += l.LineCents()
		subtotal += l.LineCents()
		ok = ok && l.Available()
	}
	for i := range groups {
		if groups[i].Subtotal < store.FreeStandardOver {
			groups[i].FreeLeft = store.FreeStandardOver - groups[i].Subtotal
		}
	}
	return groups, subtotal, ok
}

func (s *Server) cart(w http.ResponseWriter, r *http.Request) {
	var lines []store.CartLine
	if id := s.cartID(w, r, false); id != "" {
		var err error
		if lines, err = s.Store.CartLines(r.Context(), id); err != nil {
			s.fail(w, r, "load your cart", err)
			return
		}
	}
	groups, subtotal, ok := groupLines(lines)
	s.render(w, r, "cart", http.StatusOK, map[string]any{"Title": "Your cart", "Groups": groups, "Subtotal": subtotal, "AllAvailable": ok, "Empty": len(lines) == 0})
}

func (s *Server) cartAdd(w http.ResponseWriter, r *http.Request) {
	vid, _ := strconv.ParseInt(r.FormValue("variant_id"), 10, 64)
	qty, _ := strconv.Atoi(r.FormValue("qty"))
	if qty < 1 {
		qty = 1
	}
	next := localPath(r.FormValue("next"))
	if next == "" {
		next = "/cart"
	}
	err := s.Store.CartAdd(r.Context(), s.cartID(w, r, true), vid, qty)
	switch {
	case errors.Is(err, store.ErrOutOfStock):
		back(w, r, next, "err", "That item is sold out or no longer for sale. Nothing was added.")
	case errors.Is(err, store.ErrNotFound):
		back(w, r, next, "err", "That option does not exist. Choose one from the list.")
	case err != nil:
		s.fail(w, r, "add to your cart", err)
	default:
		http.Redirect(w, r, "/cart?msg=Added+to+your+cart.", http.StatusSeeOther)
	}
}

func (s *Server) cartUpdate(w http.ResponseWriter, r *http.Request) {
	id := s.cartID(w, r, false)
	vid, _ := strconv.ParseInt(r.FormValue("variant_id"), 10, 64)
	qty, _ := strconv.Atoi(r.FormValue("qty"))
	if r.FormValue("action") == "remove" {
		qty = 0
	}
	if id != "" {
		if err := s.Store.CartSet(r.Context(), id, vid, qty); err != nil {
			s.fail(w, r, "update your cart", err)
			return
		}
	}
	http.Redirect(w, r, "/cart", http.StatusSeeOther)
}
