// Package store is the marketplace's own database: users, sellers, products, carts, orders
// and the payment events it has applied. It knows nothing about Manivard's database; the
// payments package is the only place the marketplace talks to Manivard, over HTTP.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema_2.sql
var schema2 string

//go:embed schema.sql
var schema string

// Errors the web layer turns into messages.
var (
	ErrNotFound   = errors.New("store: not found")
	ErrConflict   = errors.New("store: conflict")
	ErrOutOfStock = errors.New("store: not enough stock")
	ErrForbidden  = errors.New("store: not allowed")
)

// Store is the marketplace's database.
type Store struct {
	DB *pgxpool.Pool
}

// Open connects and applies the schema if the database has none.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	s := &Store{DB: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// OpenSchema is Open with every table in its own Postgres schema, created if missing. Tests use
// it to get an empty database each; the schema name must be a plain identifier.
func OpenSchema(ctx context.Context, url, schemaName string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("store: parse url: %w", err)
	}
	boot, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if _, err := boot.Exec(ctx, `create schema if not exists `+pgx.Identifier{schemaName}.Sanitize()); err != nil {
		boot.Close()
		return nil, fmt.Errorf("store: create schema: %w", err)
	}
	boot.Close()
	cfg.ConnConfig.RuntimeParams["search_path"] = schemaName
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{DB: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the pool.
func (s *Store) Close() { s.DB.Close() }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.DB.Exec(ctx, `create table if not exists schema_version (version int primary key)`); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Migrations apply in order, each once.
	for i, sql := range []string{schema, schema2} {
		v := i + 1
		var have int
		if err := tx.QueryRow(ctx, `select count(*) from schema_version where version = $1`, v).Scan(&have); err != nil {
			return err
		}
		if have > 0 {
			continue
		}
		if _, err := tx.Exec(ctx, sql); err != nil {
			return fmt.Errorf("store: apply schema %d: %w", v, err)
		}
		if _, err := tx.Exec(ctx, `insert into schema_version values ($1)`, v); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func now() time.Time { return time.Now().UTC() }
