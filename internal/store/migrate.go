package store

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/felixtorres/vault-graph/internal/graph"
)

// migration represents a single schema change. Migrations run in ascending
// Version order, exactly once per DB.
type migration struct {
	Version int
	Name    string
	SQL     string
}

// migrations is the ordered list of known migrations. Append to extend the
// schema; never reorder, rename, or rewrite a landed migration.
var migrations = []migration{
	{Version: 1, Name: "initial schema", SQL: graph.Schema},
}

// migrate applies any pending migrations and records each applied version
// in schema_version.
func (d *DB) migrate() error {
	// Ensure the schema_version table exists before reading from it.
	if _, err := d.sqlDB.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}

	current, err := d.currentVersion()
	if err != nil {
		return err
	}

	for _, m := range migrations {
		if m.Version <= current {
			continue
		}
		if err := d.applyMigration(m); err != nil {
			return fmt.Errorf("apply migration %d (%s): %w", m.Version, m.Name, err)
		}
	}

	// Sanity check: stored version must match the code's expected version.
	final, err := d.currentVersion()
	if err != nil {
		return err
	}
	if final != graph.SchemaVersion {
		return fmt.Errorf("post-migrate version mismatch: db=%d, code=%d", final, graph.SchemaVersion)
	}
	return nil
}

// currentVersion returns the highest applied version, or 0 if none.
func (d *DB) currentVersion() (int, error) {
	var v sql.NullInt64
	err := d.sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("query schema_version: %w", err)
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

// applyMigration runs a single migration's SQL and records its version,
// all inside one transaction.
func (d *DB) applyMigration(m migration) error {
	return d.WithTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(m.SQL); err != nil {
			return fmt.Errorf("exec sql: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(version) VALUES (?)`, m.Version); err != nil {
			return fmt.Errorf("record version: %w", err)
		}
		return nil
	})
}
