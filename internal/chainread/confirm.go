package chainread

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/rpc"
)

// ErrUnconfirmed means the network could not say what the transaction did: it is not
// found (too old for the node's retention, or not yet included), it failed, or the node
// could not be reached. It is not the same as "the transaction did something else".
var ErrUnconfirmed = errors.New("the network could not confirm the transaction")

// Source is the part of the RPC client the confirmer uses.
type Source interface {
	GetTransaction(ctx context.Context, hash string) (rpc.TxResult, error)
	GetEvents(ctx context.Context, r rpc.GetEventsRequest) (rpc.GetEventsResult, error)
}

// Confirmer reads the deposit contract's own events for one transaction, so a refund or a
// sweep an operator reports can be checked against what really happened on chain.
type Confirmer struct {
	RPC      Source
	Contract string
}

// Refund is a `refunded` event: asset (its SAC id) and recipient are topics.
type Refund struct {
	Asset, To  string
	Amount     *big.Int
	DepositRef string // hex
}

// Swept is a `swept` event.
type Swept struct {
	Asset, Treasury string
	Amount          *big.Int
}

// Refunds returns the `refunded` events the contract emitted in transaction tx.
func (c *Confirmer) Refunds(ctx context.Context, tx string) ([]Refund, error) {
	evs, err := c.events(ctx, tx, "refunded")
	if err != nil {
		return nil, err
	}
	var out []Refund
	for _, e := range evs {
		if len(e.topics) != 3 {
			continue
		}
		asset, aerr := addr(e.topics[1])
		to, terr := addr(e.topics[2])
		amount, ref, verr := fields(e.value)
		if aerr != nil || terr != nil || verr != nil || ref == "" {
			continue
		}
		out = append(out, Refund{Asset: asset, To: to, Amount: amount, DepositRef: ref})
	}
	return out, nil
}

// Sweeps returns the `swept` events the contract emitted in transaction tx.
func (c *Confirmer) Sweeps(ctx context.Context, tx string) ([]Swept, error) {
	evs, err := c.events(ctx, tx, "swept")
	if err != nil {
		return nil, err
	}
	var out []Swept
	for _, e := range evs {
		if len(e.topics) != 3 {
			continue
		}
		asset, aerr := addr(e.topics[1])
		treasury, terr := addr(e.topics[2])
		amount, _, verr := fields(e.value)
		if aerr != nil || terr != nil || verr != nil {
			continue
		}
		out = append(out, Swept{Asset: asset, Treasury: treasury, Amount: amount})
	}
	return out, nil
}

type contractEvent struct {
	topics []xdr.ScVal
	value  xdr.ScVal
}

// events returns the contract's events named name in transaction tx. The transaction must
// have succeeded.
func (c *Confirmer) events(ctx context.Context, tx, name string) ([]contractEvent, error) {
	res, err := c.RPC.GetTransaction(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnconfirmed, err)
	}
	if res.Status != "SUCCESS" {
		return nil, fmt.Errorf("%w: the network reports %s", ErrUnconfirmed, res.Status)
	}
	req := rpc.GetEventsRequest{StartLedger: res.Ledger, Limit: 200,
		Filters: []rpc.GetEventsFilter{{Type: "contract", ContractIDs: []string{c.Contract}}}}
	var out []contractEvent
	for range 20 { // a ledger holds few events from one contract; this bounds the walk
		page, err := c.RPC.GetEvents(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnconfirmed, err)
		}
		past := false
		for _, e := range page.Events {
			if e.Ledger > res.Ledger {
				past = true
				break
			}
			if e.TxHash != tx {
				continue
			}
			if e.InSuccessfulContractCall != nil && !*e.InSuccessfulContractCall {
				continue
			}
			ev := contractEvent{topics: make([]xdr.ScVal, len(e.Topic))}
			bad := false
			for i, t := range e.Topic {
				if xdr.SafeUnmarshalBase64(t, &ev.topics[i]) != nil {
					bad = true
				}
			}
			if bad || len(ev.topics) == 0 || xdr.SafeUnmarshalBase64(e.Value, &ev.value) != nil {
				continue
			}
			if sym, ok := ev.topics[0].GetSym(); ok && string(sym) == name {
				out = append(out, ev)
			}
		}
		if past || len(page.Events) < req.Limit || page.Cursor == "" {
			return out, nil
		}
		req = rpc.GetEventsRequest{Cursor: page.Cursor, Limit: req.Limit, Filters: req.Filters}
	}
	return out, nil
}

func addr(v xdr.ScVal) (string, error) {
	a, ok := v.GetAddress()
	if !ok {
		return "", fmt.Errorf("topic is %s, want address", v.Type)
	}
	return a.String()
}

// fields reads the event data map: amount (i128) and, for a refund, deposit_ref (bytes).
func fields(v xdr.ScVal) (*big.Int, string, error) {
	m, ok := v.GetMap()
	if !ok || m == nil {
		return nil, "", fmt.Errorf("data is %s, want a map", v.Type)
	}
	var amount *big.Int
	var ref string
	for _, e := range *m {
		key, ok := e.Key.GetSym()
		if !ok {
			continue
		}
		switch string(key) {
		case "amount":
			p, ok := e.Val.GetI128()
			if !ok {
				return nil, "", errors.New("amount is not an i128")
			}
			n := new(big.Int).Lsh(big.NewInt(int64(p.Hi)), 64)
			n.Or(n, new(big.Int).SetUint64(uint64(p.Lo)))
			amount = n
		case "deposit_ref":
			if b, ok := e.Val.GetBytes(); ok {
				ref = hex.EncodeToString(b)
			}
		}
	}
	if amount == nil {
		return nil, "", errors.New("no amount")
	}
	return amount, ref, nil
}
