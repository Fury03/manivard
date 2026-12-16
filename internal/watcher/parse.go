package watcher

import (
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/ledger"
	"github.com/Fury03/manivard/internal/rpc"
)

// ErrSkip is wrapped by Parse for events that are not deposits into the contract.
var ErrSkip = errors.New("not a deposit")

// ErrNotSAC is wrapped by Parse when an event names an asset but was not emitted by
// that asset's Stellar Asset Contract: a token posing as another. It also wraps ErrSkip.
var ErrNotSAC = fmt.Errorf("%w: emitter is not the SAC of the asset it names", ErrSkip)

// Parser turns SAC transfer and mint events into deposits to one contract.
type Parser struct {
	// Contract is the deposit contract (C...).
	Contract string
	// Passphrase is the network passphrase, used to derive each asset's SAC id.
	Passphrase string
}

// Parse reads one event. A SAC event looks like this (CAP-67, CAP-84):
//
//	transfer: topics ["transfer", from, to, asset]  data {amount, to_muxed_id} or amount
//	mint:     topics ["mint", to, asset]            data {amount, to_muxed_id} or amount
//
// where to is the plain contract address and to_muxed_id is the user id of a W...
// destination. Events that are not deposits into Contract wrap ErrSkip.
func (p Parser) Parse(ev rpc.Event) (ledger.Deposit, asset.Asset, error) {
	var d ledger.Deposit
	if ev.Type != "contract" {
		return d, asset.Asset{}, fmt.Errorf("%w: event type %q", ErrSkip, ev.Type)
	}
	if ev.InSuccessfulContractCall != nil && !*ev.InSuccessfulContractCall {
		return d, asset.Asset{}, fmt.Errorf("%w: from a failed contract call", ErrSkip)
	}
	topics := make([]xdr.ScVal, len(ev.Topic))
	for i, t := range ev.Topic {
		if err := xdr.SafeUnmarshalBase64(t, &topics[i]); err != nil {
			return d, asset.Asset{}, fmt.Errorf("event %s topic %d: %w", ev.ID, i, err)
		}
	}
	if len(topics) == 0 {
		return d, asset.Asset{}, fmt.Errorf("%w: no topics", ErrSkip)
	}
	name, ok := topics[0].GetSym()
	if !ok {
		return d, asset.Asset{}, fmt.Errorf("%w: first topic is not a symbol", ErrSkip)
	}

	var to, assetName string
	var err error
	switch {
	case name == "transfer" && len(topics) == 4:
		if d.From, err = addressOf(topics[1]); err != nil {
			return d, asset.Asset{}, fmt.Errorf("event %s from: %w", ev.ID, err)
		}
		to, err = addressOf(topics[2])
		if err == nil {
			assetName, err = stringOf(topics[3])
		}
	case name == "mint" && len(topics) == 3:
		to, err = addressOf(topics[1])
		if err == nil {
			assetName, err = stringOf(topics[2])
		}
	default:
		return d, asset.Asset{}, fmt.Errorf("%w: %q event with %d topics", ErrSkip, name, len(topics))
	}
	if err != nil {
		return d, asset.Asset{}, fmt.Errorf("%w: event %s: %v", ErrSkip, ev.ID, err)
	}
	if to != p.Contract {
		return d, asset.Asset{}, fmt.Errorf("%w: sent to %s", ErrSkip, to)
	}

	a, err := asset.Parse(assetName)
	if err != nil {
		return d, asset.Asset{}, fmt.Errorf("%w: %v", ErrSkip, err)
	}
	sac, err := a.ContractID(p.Passphrase)
	if err != nil {
		return d, asset.Asset{}, fmt.Errorf("event %s: %w", ev.ID, err)
	}
	if sac != ev.ContractID {
		return d, asset.Asset{}, fmt.Errorf("%w: %s names %s (SAC %s)", ErrNotSAC, ev.ContractID, a, sac)
	}
	if name == "mint" {
		d.From = a.Issuer // only an issuer mints; native has no issuer
	}

	var value xdr.ScVal
	if err := xdr.SafeUnmarshalBase64(ev.Value, &value); err != nil {
		return d, asset.Asset{}, fmt.Errorf("event %s value: %w", ev.ID, err)
	}
	amount, userID, err := amountAndUser(value)
	if err != nil {
		return d, asset.Asset{}, fmt.Errorf("event %s: %w", ev.ID, err)
	}

	l, index, err := ledger.ParseEventID(ev.ID)
	if err != nil {
		return d, asset.Asset{}, err
	}
	if l != ev.Ledger {
		return d, asset.Asset{}, fmt.Errorf("event %s: id says ledger %d, event says %d", ev.ID, l, ev.Ledger)
	}
	closed, err := time.Parse(time.RFC3339, ev.LedgerClosedAt)
	if err != nil {
		return d, asset.Asset{}, fmt.Errorf("event %s close time: %w", ev.ID, err)
	}

	d.TxHash, d.EventIndex, d.EventID, d.Ledger, d.ClosedAt = ev.TxHash, index, ev.ID, ev.Ledger, closed.UTC()
	d.Contract, d.Asset, d.AssetContract = p.Contract, a.String(), sac
	d.UserID, d.Amount = userID, amount
	return d, a, nil
}

// amountAndUser reads the event data: a bare i128 amount, or a map with "amount" and,
// for a muxed destination, "to_muxed_id".
func amountAndUser(v xdr.ScVal) (*big.Int, *uint64, error) {
	if parts, ok := v.GetI128(); ok {
		amount, err := nonNegative(parts)
		return amount, nil, err
	}
	m, ok := v.GetMap()
	if !ok || m == nil {
		return nil, nil, fmt.Errorf("data is %s, want i128 or map", v.Type)
	}
	var amount *big.Int
	var user *uint64
	for _, e := range *m {
		key, ok := e.Key.GetSym()
		if !ok {
			continue
		}
		switch key {
		case "amount":
			parts, ok := e.Val.GetI128()
			if !ok {
				return nil, nil, fmt.Errorf("amount is %s, want i128", e.Val.Type)
			}
			a, err := nonNegative(parts)
			if err != nil {
				return nil, nil, err
			}
			amount = a
		case "to_muxed_id":
			// Muxed contract destinations always carry a u64 (CAP-84). Any other type
			// leaves the user unknown, and Umbra holds the deposit.
			if id, ok := e.Val.GetU64(); ok {
				u := uint64(id)
				user = &u
			}
		}
	}
	if amount == nil {
		return nil, nil, errors.New("data map has no amount")
	}
	return amount, user, nil
}

func nonNegative(p xdr.Int128Parts) (*big.Int, error) {
	n := new(big.Int).Lsh(big.NewInt(int64(p.Hi)), 64)
	n.Or(n, new(big.Int).SetUint64(uint64(p.Lo)))
	if n.Sign() < 0 {
		return nil, fmt.Errorf("negative amount %s", n)
	}
	return n, nil
}

func addressOf(v xdr.ScVal) (string, error) {
	a, ok := v.GetAddress()
	if !ok {
		return "", fmt.Errorf("topic is %s, want address", v.Type)
	}
	return a.String()
}

func stringOf(v xdr.ScVal) (string, error) {
	s, ok := v.GetStr()
	if !ok {
		return "", fmt.Errorf("topic is %s, want string", v.Type)
	}
	return string(s), nil
}
