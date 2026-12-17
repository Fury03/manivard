package api

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/http"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/chainread"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

// ChainConfirmer reads the contract's events for one transaction (internal/chainread).
type ChainConfirmer interface {
	Refunds(ctx context.Context, tx string) ([]chainread.Refund, error)
	Sweeps(ctx context.Context, tx string) ([]chainread.Swept, error)
}

// confirmRefund checks that tx holds a refunded event for exactly this deposit: its
// deposit_ref, asset, recipient and amount. It writes the response and returns false if not.
func (s *Server) confirmRefund(w http.ResponseWriter, r *http.Request, d lifecycle.Deposit, tx string) bool {
	if s.Chain == nil {
		return true
	}
	events, err := s.Chain.Refunds(r.Context(), tx)
	if errors.Is(err, chainread.ErrUnconfirmed) {
		writeError(w, http.StatusUnprocessableEntity, err.Error()+". Check the hash, wait for the transaction to be included, and try again.")
		return false
	}
	if err != nil {
		s.fail(w, r, "confirm the refund", err)
		return false
	}
	ref := DepositRef(d.TxHash, d.EventIndex)
	for _, e := range events {
		if e.DepositRef == ref && e.Asset == d.AssetContract && e.To == d.From && e.Amount.Cmp(d.Amount) == 0 {
			return true
		}
	}
	writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf(
		"transaction %s has no refund of %s of this deposit to %s (deposit_ref %s). Check that you ran the refund the page shows.", tx, d.Amount, d.From, ref))
	return false
}

// confirmSweep checks that tx swept exactly amount of the asset to some treasury.
func (s *Server) confirmSweep(w http.ResponseWriter, r *http.Request, assetID, tx string, amount *big.Int) bool {
	if s.Chain == nil {
		return true
	}
	a, err := asset.Parse(assetID)
	if err != nil {
		writeError(w, http.StatusBadRequest, `asset is "native" or "CODE:ISSUER"`)
		return false
	}
	sac, err := a.ContractID(s.Passphrase)
	if err != nil {
		s.fail(w, r, "derive the asset contract", err)
		return false
	}
	events, err := s.Chain.Sweeps(r.Context(), tx)
	if errors.Is(err, chainread.ErrUnconfirmed) {
		writeError(w, http.StatusUnprocessableEntity, err.Error()+". Check the hash, wait for the transaction to be included, and try again.")
		return false
	}
	if err != nil {
		s.fail(w, r, "confirm the sweep", err)
		return false
	}
	for _, e := range events {
		if e.Asset == sac && e.Amount.Cmp(amount) == 0 {
			return true
		}
	}
	writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("transaction %s did not sweep %s of %s from the deposit contract.", tx, amount, assetID))
	return false
}
