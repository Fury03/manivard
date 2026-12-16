// Package ledgertest gives tests the stores to run against: Memory always, and Postgres
// when MANIVARD_TEST_DATABASE_URL is set, each test in its own schema.
package ledgertest

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Fury03/manivard/internal/ledger"
)

// EnvDatabaseURL names the variable holding a Postgres URL for tests.
const EnvDatabaseURL = "MANIVARD_TEST_DATABASE_URL"

// Stores returns a constructor per store kind to test.
func Stores(t *testing.T) map[string]func(t *testing.T) ledger.Store {
	out := map[string]func(t *testing.T) ledger.Store{
		"memory": func(*testing.T) ledger.Store { return ledger.NewMemory() },
	}
	if dsn := os.Getenv(EnvDatabaseURL); dsn != "" {
		out["postgres"] = func(t *testing.T) ledger.Store { return Postgres(t, dsn) }
	} else {
		t.Logf("%s not set: Postgres store not tested", EnvDatabaseURL)
	}
	return out
}

var seq atomic.Int64

// Postgres opens a store in a fresh schema of dsn, dropped when t ends.
func Postgres(t testing.TB, dsn string) *ledger.Postgres {
	t.Helper()
	ctx := context.Background()
	schema := fmt.Sprintf("t_%d_%d", time.Now().UnixNano(), seq.Add(1))
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvDatabaseURL, err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	p, err := ledger.OpenPostgres(ctx, u.String(), "CTEST")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		p.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	return p
}
