// Package storetest gives a test an empty marketplace database.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// New opens a Postgres schema of its own, named for the test, and drops it afterwards. The
// database is MARKETPLACE_TEST_DATABASE_URL, or MANIVARD_TEST_DATABASE_URL if that is unset;
// with neither the test is skipped, and CI sets one and checks the tests ran.
func New(t testing.TB) *store.Store {
	t.Helper()
	url := os.Getenv("MARKETPLACE_TEST_DATABASE_URL")
	if url == "" {
		url = os.Getenv("MANIVARD_TEST_DATABASE_URL")
	}
	if url == "" {
		t.Skip("MARKETPLACE_TEST_DATABASE_URL is not set: marketplace store not tested")
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "mp_" + hex.EncodeToString(b)
	ctx := context.Background()
	st, err := store.OpenSchema(ctx, url, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.Exec(ctx, `drop schema `+name+` cascade`)
		st.Close()
	})
	return st
}
