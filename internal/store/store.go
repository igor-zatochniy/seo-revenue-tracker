// Package store keeps everything in PostgreSQL: days from Google, leads and
// payments from the CRM, and the latest audit.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Schemas of the real data and of the demo. They never mix, even in one database.
const (
	MainSchema = "tracker"
	DemoSchema = "tracker_demo"
)

//go:embed migrations/*.sql
var migrations embed.FS

var schemaName = regexp.MustCompile(`^tracker[a-z0-9_]{0,40}$`)

// ErrNotFound means that there is no such site or page.
var ErrNotFound = errors.New("not found")

// Store is the database. Its methods can be called from several goroutines.
type Store struct {
	pool   *pgxpool.Pool
	schema string
}

// Open connects to the database and brings its tables up to date.
func Open(ctx context.Context, url, schema string) (*Store, error) {
	if !schemaName.MatchString(schema) {
		return nil, fmt.Errorf("schema name %q", schema)
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("read the address of the database: %w", err)
	}
	config.MaxConns = 8
	for name, setting := range map[string]string{"search_path": schema, "timezone": "UTC", "application_name": "seo-revenue-tracker"} {
		config.ConnConfig.RuntimeParams[name] = setting
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	s := &Store{pool: pool, schema: schema}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close returns the connections.
func (s *Store) Close() { s.pool.Close() }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+s.schema); err != nil {
		return fmt.Errorf("prepare the database: %w", err)
	}
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	// Two programs that start together must not create the tables twice.
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	db := stdlib.OpenDBFromPool(s.pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("update the tables: %w", err)
	}
	return nil
}

// Reset empties the schema of the demo. Real data has no such way.
func (s *Store) Reset(ctx context.Context) error {
	if s.schema == MainSchema {
		return errors.New("the real data cannot be reset")
	}
	if _, err := s.pool.Exec(ctx, "DROP SCHEMA "+s.schema+" CASCADE"); err != nil {
		return err
	}
	return s.migrate(ctx)
}

func (s *Store) inTx(ctx context.Context, do func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, do)
}

// Day drops the time. PostgreSQL gives dates as midnight in UTC, too.
func Day(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
