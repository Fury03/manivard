package api

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

var txHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

type refundRequest struct {
	Operator string `json:"operator"`
	// RefundTx is the transaction in which the operator ran the contract's refund.
	RefundTx string `json:"refund_tx"`
}

// recordRefund is POST /v1/deposits/{id}/refund. The operator runs the deposit contract's
// refund with the admin key and tells Manivard which transaction did it; the deposit goes
// from quarantined to refunded and its journal entry and event are written together. The
// transaction hash is recorded as given: anyone can look it up on the explorer, and the
// contract refuses a second refund of the same deposit.
func (s *Server) recordRefund(w http.ResponseWriter, r *http.Request) {
	if s.Machine == nil {
		writeError(w, http.StatusServiceUnavailable, "recording refunds is not switched on for this server")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "a deposit id is a whole number")
		return
	}
	var req refundRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.Operator, req.RefundTx = strings.TrimSpace(req.Operator), strings.ToLower(strings.TrimSpace(req.RefundTx))
	if req.Operator == "" {
		writeError(w, http.StatusBadRequest, "operator is the name of the person who ran the refund")
		return
	}
	if !txHash.MatchString(req.RefundTx) {
		writeError(w, http.StatusBadRequest, "refund_tx is the 64-character hash of the refund transaction")
		return
	}
	d, err := s.Store.Deposit(r.Context(), id)
	if errors.Is(err, lifecycle.ErrNotFound) {
		writeError(w, http.StatusNotFound, "there is no deposit "+r.PathValue("id"))
		return
	}
	if err != nil {
		s.fail(w, r, "read the deposit", err)
		return
	}
	// Only a quarantined deposit can be refunded; Machine.Refunded says so with a 409 below.
	if d.State == lifecycle.Quarantined && !s.confirmRefund(w, r, d, req.RefundTx) {
		return
	}
	if _, err := s.Machine.Refunded(r.Context(), id, req.Operator, req.RefundTx); err != nil {
		switch {
		case errors.Is(err, lifecycle.ErrNotFound):
			writeError(w, http.StatusNotFound, "there is no deposit "+r.PathValue("id"))
		case errors.Is(err, lifecycle.ErrIllegal), errors.Is(err, lifecycle.ErrConflict):
			writeError(w, http.StatusConflict, err.Error())
		default:
			s.fail(w, r, "record the refund", err)
		}
		return
	}
	s.getDeposit(w, r)
}
