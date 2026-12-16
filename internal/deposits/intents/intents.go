// Package intents holds payment intents and the rules that match a payment to one.
//
// Each intent gets its own W... address: the deposit contract plus a mux id from a range
// that starts at FirstMuxID (2^32), above every top-up account id, so an intent's
// address can never belong to a customer account. Matching is pure: Pay and Expire take
// an intent and return the next one, and the store applies them inside the transaction
// that credits the deposit. The rules are in docs/deposit-lifecycle.md, section 5.
package intents

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/asset"
)

// FirstMuxID is the first mux id given to an intent. Ids below it are top-up accounts.
const FirstMuxID uint64 = 1 << 32

// IsIntentMux reports whether a mux id is in the intent range.
func IsIntentMux(id uint64) bool { return id >= FirstMuxID }

// Status is where an intent stands.
type Status string

const (
	Open          Status = "open"
	PartiallyPaid Status = "partially_paid"
	Paid          Status = "paid"
	Expired       Status = "expired"
)

// Match is how one credited payment related to its intent.
type Match string

const (
	Exact      Match = "exact"
	Under      Match = "under"
	Over       Match = "over"
	WrongAsset Match = "wrong_asset"
	Late       Match = "late"
	TopUp      Match = "top_up" // a customer account address: no amount to match
)

// Intent is a request to be paid an amount of one asset by a deadline.
type Intent struct {
	ID         string
	MuxID      uint64
	CustomerID string
	OrderID    string
	Asset      string   // "native" or "CODE:ISSUER"
	Amount     *big.Int // stroops
	Received   *big.Int // stroops credited in the right asset before the deadline
	Status     Status
	ExpiresAt  time.Time
	CreatedAt  time.Time
	PaidAt     *time.Time
}

// Payment is a credited deposit to an intent's address.
type Payment struct {
	Asset  string
	Amount *big.Int
	// At is the close time of the ledger the payment is in: chain time, so a replay
	// judges lateness the same way.
	At time.Time
}

// Result is what one payment did.
type Result struct {
	Intent Intent
	Match  Match
	// Paid and Expired are set when this payment moved the intent into that status.
	Paid, Expired bool
}

// Pay applies a credited payment.
func Pay(in Intent, p Payment) Result {
	out := in
	out.Received = new(big.Int).Set(in.Received)
	switch {
	case p.Asset != in.Asset:
		return Result{Intent: out, Match: WrongAsset}
	case p.At.After(in.ExpiresAt):
		r := Result{Intent: out, Match: Late}
		if in.Status == Open || in.Status == PartiallyPaid {
			r.Intent.Status, r.Expired = Expired, true
		}
		return r
	}
	out.Received.Add(out.Received, p.Amount)
	r := Result{Intent: out}
	switch c := out.Received.Cmp(in.Amount); {
	case in.Status == Paid:
		r.Match = Over
	case c < 0:
		r.Match = Under
		if in.Status == Open {
			r.Intent.Status = PartiallyPaid
		}
	default:
		r.Match = Exact
		if c > 0 {
			r.Match = Over
		}
		// Paid in time, even if the runner already marked it expired because the watcher
		// was behind.
		at := p.At
		r.Intent.Status, r.Intent.PaidAt, r.Paid = Paid, &at, true
	}
	return r
}

// Expire marks an unpaid intent expired once now is past its deadline.
func Expire(in Intent, now time.Time) (Intent, bool) {
	if (in.Status == Open || in.Status == PartiallyPaid) && now.After(in.ExpiresAt) {
		in.Status = Expired
		return in, true
	}
	return in, false
}

// Limits on a new intent.
const (
	DefaultTTL = time.Hour
	MaxTTL     = 30 * 24 * time.Hour
	maxIDLen   = 128
)

// ErrInvalid is wrapped by every validation error; its message is for the API caller.
var ErrInvalid = errors.New("invalid payment intent")

// ErrDuplicateOrder means the customer already has an intent with this order_id.
var ErrDuplicateOrder = errors.New("this customer already has a payment intent for this order_id")

// Request is what a caller asks for.
type Request struct {
	CustomerID string
	OrderID    string
	Asset      string
	Amount     string // units, up to 7 decimals
	ExpiresAt  *time.Time
}

// New validates a request and returns the intent to store, without its mux id.
func New(r Request, now time.Time) (Intent, error) {
	bad := func(format string, a ...any) (Intent, error) {
		return Intent{}, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
	}
	r.CustomerID, r.OrderID = strings.TrimSpace(r.CustomerID), strings.TrimSpace(r.OrderID)
	switch {
	case r.CustomerID == "":
		return bad("customer_id is required")
	case len(r.CustomerID) > maxIDLen || len(r.OrderID) > maxIDLen:
		return bad("customer_id and order_id are at most %d characters", maxIDLen)
	case strings.ContainsAny(r.CustomerID, ":\x00") || strings.Contains(r.OrderID, "\x00"):
		return bad("customer_id may not contain ':'")
	}
	a, err := asset.Parse(r.Asset)
	if err != nil {
		return bad("asset must be \"native\" or CODE:ISSUER (a code alone is ambiguous): %q", r.Asset)
	}
	amount, err := ParseUnits(r.Amount)
	if err != nil || amount.Sign() <= 0 {
		return bad("amount must be a positive number with at most 7 decimals, as a string: %q", r.Amount)
	}
	expires := now.Add(DefaultTTL)
	if r.ExpiresAt != nil {
		expires = *r.ExpiresAt
	}
	switch {
	case !expires.After(now):
		return bad("expires_at is in the past")
	case expires.Sub(now) > MaxTTL:
		return bad("expires_at is more than 30 days away")
	}
	return Intent{
		ID: NewID(), CustomerID: r.CustomerID, OrderID: r.OrderID, Asset: a.String(), Amount: amount,
		Received: new(big.Int), Status: Open, ExpiresAt: expires.UTC().Truncate(time.Microsecond),
		CreatedAt: now.UTC().Truncate(time.Microsecond),
	}, nil
}

// NewID returns a fresh intent id, "pi_" and 32 hex digits.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "pi_" + hex.EncodeToString(b)
}

// ParseUnits reads "12.5" as 125000000 stroops. More than 7 decimals is an error.
func ParseUnits(s string) (*big.Int, error) {
	whole, frac, _ := strings.Cut(strings.TrimSpace(s), ".")
	if whole == "" || len(frac) > 7 || strings.HasPrefix(whole, "-") || strings.HasPrefix(whole, "+") {
		return nil, fmt.Errorf("%q is not an amount", s)
	}
	n, ok := new(big.Int).SetString(whole+frac+strings.Repeat("0", 7-len(frac)), 10)
	if !ok {
		return nil, fmt.Errorf("%q is not an amount", s)
	}
	return n, nil
}
