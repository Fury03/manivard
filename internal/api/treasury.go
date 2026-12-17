package api

import (
	"math/big"
	"net/http"
	"sort"
	"strings"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

// TreasuryAsset is the journal's view of one asset the contract has held.
type TreasuryAsset struct {
	Asset Asset `json:"asset"`
	// Custody is what the journal says the contract holds. Customers, Held, Quarantine and
	// Unattributed say whose it is; Treasury is what has been swept.
	Custody      string `json:"custody"`
	Customers    string `json:"customers"`
	Held         string `json:"held"`
	Quarantine   string `json:"quarantine"`
	Unattributed string `json:"unattributed"`
	Treasury     string `json:"treasury"`
	// Sweepable is what a sweep may take: custody less held, quarantine and unattributed.
	Sweepable string `json:"sweepable"`
}

// treasury is GET /v1/treasury: for each asset, where the contract's funds sit in the
// journal and how much a sweep may take.
func (s *Server) treasury(w http.ResponseWriter, r *http.Request) {
	balances, err := s.Store.AccountBalances(r.Context())
	if err != nil {
		s.fail(w, r, "read the account balances", err)
		return
	}
	type sums struct{ custody, customers, held, quarantine, unattributed, treasury big.Int }
	by := map[string]*sums{}
	for _, b := range balances {
		x := by[b.Asset]
		if x == nil {
			x = &sums{}
			by[b.Asset] = x
		}
		debit := new(big.Int).Sub(b.Debits, b.Credits)
		owed := new(big.Int).Neg(debit)
		switch {
		case b.Account == lifecycle.AccountCustody:
			x.custody.Set(debit)
		case b.Account == lifecycle.AccountTreasury:
			x.treasury.Set(debit)
		case b.Account == lifecycle.AccountHeld:
			x.held.Set(owed)
		case b.Account == lifecycle.AccountQuarantine:
			x.quarantine.Set(owed)
		case b.Account == lifecycle.AccountUnattributed:
			x.unattributed.Set(owed)
		case strings.HasPrefix(b.Account, "customer:"):
			x.customers.Add(&x.customers, owed)
		}
	}
	out := []TreasuryAsset{}
	for id, x := range by {
		if x.custody.Sign() == 0 && x.treasury.Sign() == 0 {
			continue
		}
		free := new(big.Int).Sub(&x.custody, &x.held)
		free.Sub(free, &x.quarantine).Sub(free, &x.unattributed)
		if free.Sign() < 0 {
			free.SetInt64(0)
		}
		a := assetOf(id)
		if p, err := asset.Parse(id); err == nil {
			if sac, err := p.ContractID(s.Passphrase); err == nil {
				a.SAC = sac
			}
		}
		out = append(out, TreasuryAsset{Asset: a, Custody: x.custody.String(), Customers: x.customers.String(), Held: x.held.String(),
			Quarantine: x.quarantine.String(), Unattributed: x.unattributed.String(), Treasury: x.treasury.String(), Sweepable: free.String()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Asset.ID < out[j].Asset.ID })
	writeJSON(w, http.StatusOK, map[string]any{"contract": s.Contract, "assets": out})
}
