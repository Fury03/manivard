package ledger

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Fury03/manivard/internal/umbra"
)

//go:embed migrations/001_init.sql
var schema string

// Postgres is a Store in a Postgres database. Its cursor is kept under name, so one
// database can serve several watchers.
type Postgres struct {
	pool *pgxpool.Pool
	name string
}

// OpenPostgres connects to url, creates the tables if needed, and keeps the cursor
// under name (the deposit contract's id).
func OpenPostgres(ctx context.Context, url, name string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if _, err := pool.Exec(ctx, schema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Postgres{pool: pool, name: name}, nil
}

// Close closes the connection pool.
func (p *Postgres) Close() { p.pool.Close() }

// Cursor implements Store.
func (p *Postgres) Cursor(ctx context.Context) (Cursor, bool, error) {
	var c Cursor
	var l int64
	err := p.pool.QueryRow(ctx, `SELECT ledger, event_id FROM cursors WHERE name = $1`, p.name).Scan(&l, &c.EventID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Cursor{}, false, nil
	}
	if err != nil {
		return Cursor{}, false, fmt.Errorf("read cursor: %w", err)
	}
	c.Ledger = uint32(l)
	return c, true, nil
}

// Record implements Store.
func (p *Postgres) Record(ctx context.Context, d Deposit, next Cursor) (bool, error) {
	reasons, err := json.Marshal(d.Reasons)
	if err != nil {
		return false, fmt.Errorf("encode reasons: %w", err)
	}
	if d.Amount == nil || d.Amount.Sign() < 0 {
		return false, fmt.Errorf("deposit %s/%d: amount %v", d.TxHash, d.EventIndex, d.Amount)
	}
	var user *string
	if d.UserID != nil {
		s := strconv.FormatUint(*d.UserID, 10)
		user = &s
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	tag, err := tx.Exec(ctx, `
		INSERT INTO deposits (tx_hash, event_index, event_id, ledger, closed_at, contract, asset,
		                      asset_contract, from_address, user_id, amount, verdict, reasons)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::numeric, $11::numeric, $12, $13)
		ON CONFLICT (tx_hash, event_index) DO NOTHING`,
		d.TxHash, int64(d.EventIndex), d.EventID, int64(d.Ledger), d.ClosedAt, d.Contract, d.Asset,
		d.AssetContract, d.From, user, d.Amount.String(), string(d.Verdict), reasons)
	if err != nil {
		return false, fmt.Errorf("insert deposit: %w", err)
	}
	inserted := tag.RowsAffected() == 1
	if inserted && d.Verdict == umbra.Credit && user != nil {
		_, err = tx.Exec(ctx, `
			INSERT INTO balances (user_id, asset, amount) VALUES ($1::numeric, $2, $3::numeric)
			ON CONFLICT (user_id, asset) DO UPDATE SET amount = balances.amount + EXCLUDED.amount`,
			*user, d.Asset, d.Amount.String())
		if err != nil {
			return false, fmt.Errorf("credit balance: %w", err)
		}
	}
	if err := advance(ctx, tx, p.name, next); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return inserted, nil
}

func advance(ctx context.Context, tx pgx.Tx, name string, next Cursor) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO cursors (name, ledger, event_id) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET ledger = EXCLUDED.ledger, event_id = EXCLUDED.event_id
		WHERE (cursors.ledger, cursors.event_id) < (EXCLUDED.ledger, EXCLUDED.event_id)`,
		name, int64(next.Ledger), next.EventID)
	if err != nil {
		return fmt.Errorf("advance cursor: %w", err)
	}
	return nil
}

// Advance implements Store.
func (p *Postgres) Advance(ctx context.Context, next Cursor) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if err := advance(ctx, tx, p.name, next); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Rewind implements Store.
func (p *Postgres) Rewind(ctx context.Context, c Cursor) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO cursors (name, ledger, event_id) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET ledger = EXCLUDED.ledger, event_id = EXCLUDED.event_id`,
		p.name, int64(c.Ledger), c.EventID)
	if err != nil {
		return fmt.Errorf("rewind cursor: %w", err)
	}
	return nil
}

// Balance implements Store.
func (p *Postgres) Balance(ctx context.Context, userID uint64, asset string) (*big.Int, error) {
	var s string
	err := p.pool.QueryRow(ctx, `SELECT amount::text FROM balances WHERE user_id = $1::numeric AND asset = $2`,
		strconv.FormatUint(userID, 10), asset).Scan(&s)
	if errors.Is(err, pgx.ErrNoRows) {
		return new(big.Int), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read balance: %w", err)
	}
	return parseInt(s)
}

// Deposits implements Store.
func (p *Postgres) Deposits(ctx context.Context) ([]Deposit, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT tx_hash, event_index, event_id, ledger, closed_at, contract, asset, asset_contract,
		       from_address, user_id::text, amount::text, verdict, reasons
		FROM deposits ORDER BY ledger, event_id, id`)
	if err != nil {
		return nil, fmt.Errorf("list deposits: %w", err)
	}
	defer rows.Close()
	var out []Deposit
	for rows.Next() {
		var (
			d           Deposit
			index, l    int64
			user        *string
			amount      string
			verdict     string
			reasonsJSON []byte
		)
		if err := rows.Scan(&d.TxHash, &index, &d.EventID, &l, &d.ClosedAt, &d.Contract, &d.Asset,
			&d.AssetContract, &d.From, &user, &amount, &verdict, &reasonsJSON); err != nil {
			return nil, fmt.Errorf("scan deposit: %w", err)
		}
		d.EventIndex, d.Ledger, d.Verdict = uint32(index), uint32(l), umbra.Kind(verdict)
		if user != nil {
			u, err := strconv.ParseUint(*user, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("user id %q: %w", *user, err)
			}
			d.UserID = &u
		}
		if d.Amount, err = parseInt(amount); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(reasonsJSON, &d.Reasons); err != nil {
			return nil, fmt.Errorf("decode reasons: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func parseInt(s string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("not an integer: %q", s)
	}
	return n, nil
}
