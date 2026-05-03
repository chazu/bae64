// Package store wraps modernc.org/sqlite for bae64d's per-app data
// directories. Each app gets one database; bae64d is the only writer.
// The outbox table is the durable queue of events shipped to bae64-server.
package store

import (
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Store wraps a single per-app SQLite database.
type Store struct {
	db    *sql.DB
	appID string
	path  string
}

// Open returns a Store for the given app. The database is created and
// migrated on first call. Safe to call concurrently per app id.
func Open(dataDir, appID string) (*Store, error) {
	dir := filepath.Join(dataDir, "apps")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", dir, err)
	}
	path := filepath.Join(dir, appID+".db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	// Single-writer; multiple-reader is the model. No connection pool tuning
	// needed beyond enabling WAL.
	if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable wal: %w", err)
	}
	if _, err := db.Exec("PRAGMA foreign_keys=ON;"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable fk: %w", err)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Store{db: db, appID: appID, path: path}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) AppID() string { return s.appID }

func (s *Store) Path() string { return s.path }

// DB returns the underlying *sql.DB for app-driven queries (M3).
func (s *Store) DB() *sql.DB { return s.db }
