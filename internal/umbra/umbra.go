// Package umbra decides what happens to each deposit: credit, hold, quarantine or
// refund. It fails closed: anything it cannot decide is a hold, never a credit, and
// every verdict carries the reasons for it.
//
// This is the M3 version: an allow list keyed on issuer and code. The Assay check lands
// in M4 behind the same Decider interface.
package umbra

import (
	"context"
	"fmt"
	"math/big"

	"github.com/Fury03/manivard/internal/asset"
)

// Kind is a verdict.
type Kind string

const (
	Credit     Kind = "credit"
	Hold       Kind = "hold"
	Quarantine Kind = "quarantine"
	Refund     Kind = "refund"
)

// Verdict is a decision and why.
type Verdict struct {
	Kind    Kind
	Reasons []string
}

// Input is what Umbra knows about a deposit.
type Input struct {
	Asset  asset.Asset
	Amount *big.Int
	// UserID is the deposit's mux id; nil when it was sent to the plain contract address.
	UserID *uint64
}

// Decider returns a verdict for a deposit.
type Decider interface {
	Decide(ctx context.Context, in Input) Verdict
}

// AllowList credits deposits of the listed assets to a known user and holds the rest.
type AllowList struct {
	assets map[asset.Asset]bool
}

// NewAllowList returns a Decider that credits only these assets.
func NewAllowList(assets ...asset.Asset) *AllowList {
	m := make(map[asset.Asset]bool, len(assets))
	for _, a := range assets {
		m[a] = true
	}
	return &AllowList{assets: m}
}

// Decide implements Decider.
func (l *AllowList) Decide(ctx context.Context, in Input) Verdict {
	if err := ctx.Err(); err != nil {
		return Verdict{Kind: Hold, Reasons: []string{"no decision before the deadline: " + err.Error()}}
	}
	if in.UserID == nil {
		return Verdict{Kind: Hold, Reasons: []string{"sent to the contract address without a user id"}}
	}
	if in.Amount == nil || in.Amount.Sign() <= 0 {
		return Verdict{Kind: Hold, Reasons: []string{fmt.Sprintf("amount %v is not positive", in.Amount)}}
	}
	if !l.assets[in.Asset] {
		return Verdict{Kind: Hold, Reasons: []string{in.Asset.String() + " is not on the allow list, and the Assay check is not built yet"}}
	}
	return Verdict{Kind: Credit, Reasons: []string{in.Asset.String() + " is on the allow list"}}
}
