// Package cursor is a position in the RPC event stream, shared by the watcher, the
// lifecycle and the ledger that stores it.
package cursor

import (
	"fmt"
	"strconv"
	"strings"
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
