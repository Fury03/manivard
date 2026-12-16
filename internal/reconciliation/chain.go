package reconciliation

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
)

// Chain reads what the deposit contract holds of an asset: the asset's contract id and any
// funded account to simulate from.
type Chain interface {
	Balance(ctx context.Context, assetContract, source string) (*big.Int, error)
}

// chainSighting is a mismatch seen on an earlier pass.
type chainSighting struct {
	chain, journal *big.Int
	since          time.Time
}

// chainBalance compares, for each asset the contract has received, what it holds on chain
// with the journal's custody balance. A difference is flagged only if the same pair of
// numbers is seen again StuckAfter later, so a deposit the watcher has not read yet, or a
// credit in flight, does not raise it; an asset with a deposit still in flight is skipped.
// One task covers all assets. The check reads the chain and changes nothing.
func (r *Reconciler) chainBalance(ctx context.Context, rep *Report) error {
	if r.Chain == nil {
		return nil
	}
	if r.seen == nil {
		r.seen = map[string]chainSighting{}
	}
	balances, err := r.Store.AccountBalances(ctx)
	if err != nil {
		return err
	}
	journal := map[string]*big.Int{}
	for _, b := range balances {
		if b.Account == lifecycle.AccountCustody {
			journal[b.Asset] = new(big.Int).Sub(b.Debits, b.Credits)
		}
	}
	type src struct{ sac, from string }
	assets := map[string]src{}
	inFlight := map[string]bool{}
	var states []lifecycle.State
	states = append(states, lifecycle.States...)
	all, err := r.Store.DepositsIn(ctx, states...)
	if err != nil {
		return err
	}
	for _, d := range all {
		rep.CheckedDeposits++
		if d.AssetContract != "" && d.From != "" {
			assets[d.Asset] = src{d.AssetContract, d.From}
		}
		switch d.State {
		case lifecycle.Detected, lifecycle.Attributed, lifecycle.VerificationPending, lifecycle.Verified, lifecycle.CreditPending, lifecycle.CreditFailed:
			inFlight[d.Asset] = true
		}
	}
	stuck := orDefault(r.StuckAfter, 2*time.Minute)
	var lines []string
	var errs []error
	for asset, s := range assets {
		if inFlight[asset] {
			delete(r.seen, asset)
			continue
		}
		onChain, err := r.Chain.Balance(ctx, s.sac, s.from)
		if err != nil {
			errs = append(errs, fmt.Errorf("read the contract's %s balance: %w", asset, err))
			continue
		}
		held := journal[asset]
		if held == nil {
			held = new(big.Int)
		}
		if onChain.Cmp(held) == 0 {
			delete(r.seen, asset)
			continue
		}
		prev, ok := r.seen[asset]
		if !ok || prev.chain.Cmp(onChain) != 0 || prev.journal.Cmp(held) != 0 {
			r.seen[asset] = chainSighting{chain: onChain, journal: held, since: r.now()}
			continue
		}
		if r.now().Sub(prev.since) >= stuck {
			lines = append(lines, fmt.Sprintf("%s: the contract holds %s, the journal says %s (difference %s) since %s",
				asset, onChain, held, new(big.Int).Sub(onChain, held), prev.since.UTC().Format(time.RFC3339)))
		}
	}
	bad := map[int64]string{}
	if len(lines) > 0 {
		slices.Sort(lines)
		bad[0] = strings.Join(lines, "; ")
	}
	if err := r.settle(ctx, lifecycle.TaskChainBalanceMismatch, bad, rep, "the contract's balance matches the journal again"); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
