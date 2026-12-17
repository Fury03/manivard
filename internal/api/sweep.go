package api

import (
	"errors"
	"math/big"
	"net/http"
	"strings"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

type sweepRequest struct {
	Operator string `json:"operator"`
	// Asset is the asset as Manivard names it: "native" or "CODE:ISSUER".
	Asset string `json:"asset"`
	// Amount is the swept amount in the asset's smallest unit (stroops), as a decimal string.
	Amount string `json:"amount"`
	// SweepTx is the transaction in which the operator ran the contract's sweep.
	SweepTx string `json:"sweep_tx"`
}

// recordSweep is POST /v1/treasury/sweeps. The operator runs the deposit contract's sweep
// with the admin key and tells Manivard which transaction did it; the journal entry
// (treasury debited, custody credited) and the treasury.swept event are written together.
// No deposit changes state. A sweep that would take what is held, quarantined or
// unattributed is refused, and so is the same transaction twice. The transaction hash is
// recorded as given; the contract refuses a flagged asset on its own.
func (s *Server) recordSweep(w http.ResponseWriter, r *http.Request) {
	if s.Machine == nil {
		writeError(w, http.StatusServiceUnavailable, "recording sweeps is not switched on for this server")
		return
	}
	var req sweepRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.Operator, req.Asset = strings.TrimSpace(req.Operator), strings.TrimSpace(req.Asset)
	req.SweepTx = strings.ToLower(strings.TrimSpace(req.SweepTx))
	amount, ok := new(big.Int).SetString(strings.TrimSpace(req.Amount), 10)
	switch {
	case req.Operator == "":
		writeError(w, http.StatusBadRequest, "operator is the name of the person who ran the sweep")
	case req.Asset == "":
		writeError(w, http.StatusBadRequest, `asset is "native" or "CODE:ISSUER"`)
	case !ok || amount.Sign() <= 0:
		writeError(w, http.StatusBadRequest, "amount is a positive whole number in stroops, as a string")
	case !txHash.MatchString(req.SweepTx):
		writeError(w, http.StatusBadRequest, "sweep_tx is the 64-character hash of the sweep transaction")
	default:
		if !s.confirmSweep(w, r, req.Asset, req.SweepTx, amount) {
			return
		}
		e, err := s.Machine.Swept(r.Context(), lifecycle.Sweep{Asset: req.Asset, Amount: amount, TxHash: req.SweepTx, Operator: req.Operator})
		switch {
		case errors.Is(err, lifecycle.ErrConflict), errors.Is(err, lifecycle.ErrIllegal):
			writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			s.fail(w, r, "record the sweep", err)
		default:
			writeJSON(w, http.StatusCreated, map[string]any{"entry_id": e.ID, "kind": e.Kind, "asset": e.Asset,
				"amount": amount.String(), "tx_hash": e.TxHash, "memo": e.Memo})
		}
	}
}
