// Package ledger stores deposits, user balances and the watcher's cursor.
//
// Crediting is idempotent: a deposit is keyed on (tx_hash, event_index), so seeing the
// same event again changes nothing. Recording a deposit, crediting its balance and
// moving the cursor happen in one transaction, so a crash leaves either all three or
// none, and a restart resumes after the last event that was fully recorded.
package ledger

import (
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/umbra"
)

// Cursor is a position in the event stream: just after EventID, or at the start of
// Ledger when EventID is empty. Event ids are zero-padded, so they order as strings.
type Cursor struct {
	Ledger  uint32
	EventID string
}

// Before reports whether c is earlier in the stream than o.
func (c Cursor) Before(o Cursor) bool {
	if c.Ledger != o.Ledger {
		return c.Ledger < o.Ledger
	}
	return c.EventID < o.EventID
}

// IsZero reports whether no position is set.
func (c Cursor) IsZero() bool { return c.Ledger == 0 && c.EventID == "" }

// After returns the cursor just after the event with this id.
func After(eventID string) (Cursor, error) {
	l, _, err := ParseEventID(eventID)
	if err != nil {
		return Cursor{}, err
	}
	return Cursor{Ledger: l, EventID: eventID}, nil
}

// ParseEventID splits an RPC event id ("<19-digit TOID>-<10-digit index>") into the
// ledger it is in and the event's index.
func ParseEventID(id string) (ledger uint32, index uint32, err error) {
	toid, idx, ok := strings.Cut(id, "-")
	if !ok || len(toid) != 19 || len(idx) != 10 {
		return 0, 0, fmt.Errorf("event id %q: want 19 digits, '-', 10 digits", id)
	}
	t, err := strconv.ParseInt(toid, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("event id %q: %w", id, err)
	}
	i, err := strconv.ParseUint(idx, 10, 32)
	if err != nil {
		return 0, 0, fmt.Errorf("event id %q: %w", id, err)
	}
	return uint32(t >> 32), uint32(i), nil
}

// Deposit is one token transfer into the deposit contract, with Umbra's verdict.
type Deposit struct {
	TxHash     string
	EventIndex uint32
	EventID    string
	Ledger     uint32
	ClosedAt   time.Time
	// Contract is the deposit contract (C...).
	Contract string
	// Asset is "native" or "CODE:ISSUER"; AssetContract is its SAC (C...).
	Asset         string
	AssetContract string
	From          string
	// UserID is the mux id of the W... address; nil for the plain contract address.
	UserID  *uint64
	Amount  *big.Int
	Verdict umbra.Kind
	Reasons []string
}

// Store keeps the ledger. Implementations must make Record atomic.
type Store interface {
	// Cursor returns the stored position, or ok false when there is none.
	Cursor(ctx context.Context) (c Cursor, ok bool, err error)
	// Record stores d unless a deposit with the same (TxHash, EventIndex) exists, credits
	// its amount to the user's balance if it is new and its verdict is credit, and moves
	// the cursor to next if next is later. It reports whether d was new.
	Record(ctx context.Context, d Deposit, next Cursor) (inserted bool, err error)
	// Advance moves the cursor to next if next is later.
	Advance(ctx context.Context, next Cursor) error
	// Rewind sets the cursor to c, even if c is earlier. For operators and replay tests.
	Rewind(ctx context.Context, c Cursor) error
	// Balance returns a user's credited balance of an asset.
	Balance(ctx context.Context, userID uint64, asset string) (*big.Int, error)
	// Deposits returns every recorded deposit, oldest first.
	Deposits(ctx context.Context) ([]Deposit, error)
	// Balances returns a user's credited balances, keyed by asset.
	Balances(ctx context.Context, userID uint64) (map[string]*big.Int, error)
	// NewUser creates a demo account and returns its id (the mux id of its W... address).
	NewUser(ctx context.Context) (uint64, error)
	// UserExists reports whether NewUser created this id.
	UserExists(ctx context.Context, userID uint64) (bool, error)
}
