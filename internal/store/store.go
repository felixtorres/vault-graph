// Package store wraps the SQLite database used by vault-graph.
//
// Driver choice is finalized in DEV_PLAN step 5:
//   - modernc.org/sqlite   — pure Go, cross-compiles cleanly, but sqlite-vec
//                            extension loading is trickier.
//   - github.com/mattn/go-sqlite3 — CGo, first-class extension loading via
//                            DSN `?_load_extension=1`. obra/knowledge-graph
//                            uses better-sqlite3 (Node equivalent).
//
// Phase 1 spike in DEV_PLAN step 10 benchmarks both.
package store

import "fmt"

// DB is an opaque handle to the vault-graph database.
type DB struct {
	// driver-specific handle — filled in by DEV_PLAN step 5
}

// Open opens or creates the database at path, enabling WAL mode and applying
// any pending schema migrations. It does NOT populate vec_nodes; that runs
// only when embeddings are enabled in config.
func Open(path string) (*DB, error) {
	return nil, fmt.Errorf("store.Open not yet implemented — see DEV_PLAN step 5")
}

// Close releases resources.
func (d *DB) Close() error {
	return nil
}
