// Package storetest gives every test an empty database schema of its own.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// Open needs a database in TRACKER_TEST_DATABASE and skips the test without it.
func Open(t *testing.T) *store.Store {
	t.Helper()
	url := os.Getenv("TRACKER_TEST_DATABASE")
	if url == "" {
		t.Skip("TRACKER_TEST_DATABASE is not set")
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	schema := "tracker_test_" + hex.EncodeToString(suffix)
	s, err := store.Open(t.Context(), url, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		ctx := context.Background()
		db, err := pgx.Connect(ctx, url)
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close(ctx)
		if _, err := db.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	return s
}
