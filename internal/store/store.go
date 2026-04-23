// Package store wraps the SQLite database used by vault-graph.
//
// Driver: modernc.org/sqlite (pure Go, no CGo). Decision per DEV_PLAN step 5;
// revisited at step 10 if sqlite-vec extension loading requires mattn.
//
// WAL mode is enabled so the MCP server, CLI, and file watcher can hit the
// DB concurrently. foreign_keys is set per-connection via DSN _pragma so
// the constraint applies on every new connection in the pool.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // register the "sqlite" driver
)

// DB is the vault-graph database handle.
type DB struct {
	sqlDB *sql.DB
	path  string
}

// Open opens or creates the database at path, applies pending migrations,
// and enables WAL + foreign keys on every pooled connection.
//
// Passing ":memory:" creates an in-process DB, useful in tests.
func Open(path string) (*DB, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("store: create db dir: %w", err)
		}
	}

	dsn := buildDSN(path)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}

	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}

	db := &DB{sqlDB: sqlDB, path: path}
	if err := db.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: migrate: %w", err)
	}
	return db, nil
}

// buildDSN produces a modernc.org/sqlite DSN with the pragmas we need on
// every pooled connection.
func buildDSN(path string) string {
	// In-memory DBs don't accept a file: prefix with query params in
	// modernc, so pass them through a shared-cache URI instead.
	if path == ":memory:" {
		return "file::memory:?_pragma=foreign_keys(ON)&cache=shared"
	}
	return "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)"
}

// Close releases the underlying *sql.DB.
func (d *DB) Close() error {
	return d.sqlDB.Close()
}

// Path returns the filesystem path the DB was opened against.
func (d *DB) Path() string { return d.path }

// SQL exposes the underlying *sql.DB for ad-hoc queries. Prefer the helper
// methods on *DB when they exist.
func (d *DB) SQL() *sql.DB { return d.sqlDB }

// WithTx runs fn inside a transaction, committing on success and rolling
// back on any returned error or panic.
func (d *DB) WithTx(fn func(tx *sql.Tx) error) (err error) {
	tx, err := d.sqlDB.Begin()
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
