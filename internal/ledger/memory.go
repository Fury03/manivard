package ledger

import (
	"context"
	"math/big"
	"slices"
	"sync"

	"github.com/Fury03/manivard/internal/umbra"
)

// Memory is an in-memory Store, for tests and local runs without Postgres.
type Memory struct {
	mu       sync.Mutex
	cursor   Cursor
	hasCur   bool
	deposits []Deposit
	seen     map[depositKey]bool
	balances map[balanceKey]*big.Int
}

type depositKey struct {
	tx    string
	index uint32
}

type balanceKey struct {
	user  uint64
	asset string
}

// NewMemory returns an empty Memory store.
func NewMemory() *Memory {
	return &Memory{seen: map[depositKey]bool{}, balances: map[balanceKey]*big.Int{}}
}

// Cursor implements Store.
func (m *Memory) Cursor(ctx context.Context) (Cursor, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cursor, m.hasCur, ctx.Err()
}

// Record implements Store.
func (m *Memory) Record(ctx context.Context, d Deposit, next Cursor) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := depositKey{d.TxHash, d.EventIndex}
	inserted := !m.seen[k]
	if inserted {
		m.seen[k] = true
		d.Amount = new(big.Int).Set(d.Amount)
		d.Reasons = slices.Clone(d.Reasons)
		m.deposits = append(m.deposits, d)
		if d.Verdict == umbra.Credit && d.UserID != nil {
			bk := balanceKey{*d.UserID, d.Asset}
			if m.balances[bk] == nil {
				m.balances[bk] = new(big.Int)
			}
			m.balances[bk].Add(m.balances[bk], d.Amount)
		}
	}
	m.advance(next)
	return inserted, nil
}

// Advance implements Store.
func (m *Memory) Advance(ctx context.Context, next Cursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advance(next)
	return ctx.Err()
}

func (m *Memory) advance(next Cursor) {
	if !m.hasCur || m.cursor.Before(next) {
		m.cursor, m.hasCur = next, true
	}
}

// Rewind implements Store.
func (m *Memory) Rewind(ctx context.Context, c Cursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cursor, m.hasCur = c, true
	return ctx.Err()
}

// Balance implements Store.
func (m *Memory) Balance(ctx context.Context, userID uint64, asset string) (*big.Int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b := m.balances[balanceKey{userID, asset}]; b != nil {
		return new(big.Int).Set(b), ctx.Err()
	}
	return new(big.Int), ctx.Err()
}

// Deposits implements Store.
func (m *Memory) Deposits(ctx context.Context) ([]Deposit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.deposits), ctx.Err()
}
