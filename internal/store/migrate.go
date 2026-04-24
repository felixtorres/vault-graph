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
	{
		Version: 2,
		Name:    "sync.size for (mtime,size) fast path",
		// ALTER TABLE runs in alterAddSyncSize so the migration stays
		// idempotent for fresh v2 DBs (which already have the column from
		// graph.Schema) and existing v1 DBs (which need the ALTER).
	},
}

// alterAddSyncSize applies v2's ALTER outside inline SQL so we can skip it
// when the column already exists without parsing SQLite error strings.
func alterAddSyncSize(tx *sql.Tx) error {
	// Inspect pragma_table_info so we don't fail on an already-added column
	// (e.g. a v2 DB created from the fresh graph.Schema).
	rows, err := tx.Query(`PRAGMA table_info(sync)`)
	if err != nil {
		return fmt.Errorf("pragma sync: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name, typ  string
			notnull    int
			dflt       sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &primaryKey); err != nil {
			return err
		}
		if name == "size" {
			return nil
		}
	}
	if _, err := tx.Exec(`ALTER TABLE sync ADD COLUMN size INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("alter sync add size: %w", err)
	}
	return nil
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

// applyMigration runs a single migration's SQL plus any Go hook and records
// its version, all inside one transaction.
func (d *DB) applyMigration(m migration) error {
	return d.WithTx(func(tx *sql.Tx) error {
		// Go hook runs first so migrations that prepare schema for
		// subsequent SQL (e.g. ADD COLUMN before INSERT) work correctly.
		switch m.Version {
		case 2:
			if err := alterAddSyncSize(tx); err != nil {
				return err
			}
		}
		if m.SQL != "" {
			if _, err := tx.Exec(m.SQL); err != nil {
				return fmt.Errorf("exec sql: %w", err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(version) VALUES (?)`, m.Version); err != nil {
			return fmt.Errorf("record version: %w", err)
		}
		return nil
	})
}
