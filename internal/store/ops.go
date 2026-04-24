package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/felixtorres/vault-graph/internal/graph"
)

// UpsertNode inserts n inside tx, or updates the existing row with the same
// path. Returns the row id (new or existing).
//
// modified_at on the returned row is whatever the caller passed; call sites
// that don't track an mtime (e.g. tags, folders) may pass time.Time{}.
func (d *DB) UpsertNode(tx *sql.Tx, n graph.Node) (int64, error) {
	fmJSON, err := marshalFrontmatter(n.Frontmatter)
	if err != nil {
		return 0, fmt.Errorf("marshal frontmatter for %q: %w", n.Path, err)
	}

	modified := ""
	if !n.ModifiedAt.IsZero() {
		modified = n.ModifiedAt.UTC().Format(time.RFC3339)
	}

	const q = `
INSERT INTO nodes (type, path, title, summary, body, word_count, modified_at, content_hash, frontmatter)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(path) DO UPDATE SET
    type         = excluded.type,
    title        = excluded.title,
    summary      = excluded.summary,
    body         = excluded.body,
    word_count   = excluded.word_count,
    modified_at  = excluded.modified_at,
    content_hash = excluded.content_hash,
    frontmatter  = excluded.frontmatter
RETURNING id`

	var id int64
	err = tx.QueryRow(q,
		string(n.Type), n.Path, n.Title, n.Summary, n.Body,
		n.WordCount, modified, n.ContentHash, fmJSON,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upsert node %q: %w", n.Path, err)
	}
	return id, nil
}

// InsertEdge creates a new edge row inside tx and returns its id.
//
// Edges have no unique key other than the composite (source_id, target_id,
// type, section_path). The builder removes outgoing edges for a source
// before re-inserting them; callers typically call DeleteEdgesFromSource
// first during re-index.
func (d *DB) InsertEdge(tx *sql.Tx, e graph.Edge) (int64, error) {
	const q = `
INSERT INTO edges (source_id, target_id, type, context, section_path)
VALUES (?, ?, ?, ?, ?)
RETURNING id`

	var id int64
	err := tx.QueryRow(q,
		e.SourceID, e.TargetID, string(e.Type), e.Context, e.SectionPath,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert edge %d→%d: %w", e.SourceID, e.TargetID, err)
	}
	return id, nil
}

// DeleteEdgesFromSource removes every edge whose source_id equals id.
// Returns the number of rows deleted.
func (d *DB) DeleteEdgesFromSource(tx *sql.Tx, id int64) (int64, error) {
	res, err := tx.Exec(`DELETE FROM edges WHERE source_id = ?`, id)
	if err != nil {
		return 0, fmt.Errorf("delete edges from source %d: %w", id, err)
	}
	return res.RowsAffected()
}

// SyncRow is one entry in the `sync` table.
type SyncRow struct {
	Path        string
	Mtime       int64
	ContentHash string
}

// AllSyncRows returns every row of the sync table. Used by the builder to
// diff against the current vault walk and discover deletions + renames.
func (d *DB) AllSyncRows() ([]SyncRow, error) {
	rows, err := d.sqlDB.Query(`SELECT path, mtime, content_hash FROM sync`)
	if err != nil {
		return nil, fmt.Errorf("scan sync: %w", err)
	}
	defer rows.Close()
	var out []SyncRow
	for rows.Next() {
		var r SyncRow
		if err := rows.Scan(&r.Path, &r.Mtime, &r.ContentHash); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteNodeByPath removes the node at path (and, via FK cascade, every
// edge referencing it). Safe no-op if no row matches.
func (d *DB) DeleteNodeByPath(tx *sql.Tx, path string) error {
	if _, err := tx.Exec(`DELETE FROM nodes WHERE path = ?`, path); err != nil {
		return fmt.Errorf("delete node %q: %w", path, err)
	}
	return nil
}

// DeleteSync removes a single sync row.
func (d *DB) DeleteSync(tx *sql.Tx, path string) error {
	if _, err := tx.Exec(`DELETE FROM sync WHERE path = ?`, path); err != nil {
		return fmt.Errorf("delete sync %q: %w", path, err)
	}
	return nil
}

// RenameNode updates a note node's path in place, preserving its id (and
// therefore every inbound edge). If oldPath doesn't exist, returns nil —
// the subsequent upsert path will create it fresh.
func (d *DB) RenameNode(tx *sql.Tx, oldPath, newPath string) error {
	if _, err := tx.Exec(`UPDATE nodes SET path = ? WHERE path = ?`, newPath, oldPath); err != nil {
		return fmt.Errorf("rename node %q → %q: %w", oldPath, newPath, err)
	}
	return nil
}

// UpsertSync records that path was indexed with the given mtime, size, and
// content hash. The (mtime, size) pair is the fast path in collectDirty:
// when both match on a subsequent sync, we skip the file read entirely.
func (d *DB) UpsertSync(tx *sql.Tx, path string, mtime, size int64, hash string) error {
	const q = `
INSERT INTO sync (path, mtime, size, content_hash)
VALUES (?, ?, ?, ?)
ON CONFLICT(path) DO UPDATE SET
    mtime        = excluded.mtime,
    size         = excluded.size,
    content_hash = excluded.content_hash,
    indexed_at   = CURRENT_TIMESTAMP`

	if _, err := tx.Exec(q, path, mtime, size, hash); err != nil {
		return fmt.Errorf("upsert sync %q: %w", path, err)
	}
	return nil
}

// GetNodeByPath returns the node with the given vault-relative path, or
// nil if absent. Frontmatter is decoded back into a map.
func (d *DB) GetNodeByPath(path string) (*graph.Node, error) {
	const q = `
SELECT id, type, path, title, summary, body, word_count, modified_at, content_hash, frontmatter
FROM nodes WHERE path = ?`

	var (
		n          graph.Node
		fmJSON     string
		modifiedAt sql.NullString
		nodeType   string
	)
	err := d.sqlDB.QueryRow(q, path).Scan(
		&n.ID, &nodeType, &n.Path, &n.Title, &n.Summary, &n.Body,
		&n.WordCount, &modifiedAt, &n.ContentHash, &fmJSON,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get node %q: %w", path, err)
	}

	n.Type = graph.NodeType(nodeType)
	if modifiedAt.Valid && modifiedAt.String != "" {
		if t, err := time.Parse(time.RFC3339, modifiedAt.String); err == nil {
			n.ModifiedAt = t
		}
	}
	if fmJSON != "" {
		if err := json.Unmarshal([]byte(fmJSON), &n.Frontmatter); err != nil {
			return nil, fmt.Errorf("unmarshal frontmatter for %q: %w", path, err)
		}
	}
	return &n, nil
}

// GetSync returns the last-indexed (mtime, size, hash) for path. All zero
// values are returned when path is unknown. Rows migrated up from schema v1
// carry size=0 until their next re-index.
func (d *DB) GetSync(path string) (mtime, size int64, hash string, err error) {
	err = d.sqlDB.QueryRow(
		`SELECT mtime, size, content_hash FROM sync WHERE path = ?`, path,
	).Scan(&mtime, &size, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, "", nil
	}
	if err != nil {
		return 0, 0, "", fmt.Errorf("get sync %q: %w", path, err)
	}
	return mtime, size, hash, nil
}

// CountNodesByType returns a map of NodeType → count across the whole DB.
func (d *DB) CountNodesByType() (map[graph.NodeType]int, error) {
	rows, err := d.sqlDB.Query(`SELECT type, COUNT(*) FROM nodes GROUP BY type`)
	if err != nil {
		return nil, fmt.Errorf("count nodes: %w", err)
	}
	defer rows.Close()

	out := make(map[graph.NodeType]int)
	for rows.Next() {
		var t string
		var c int
		if err := rows.Scan(&t, &c); err != nil {
			return nil, err
		}
		out[graph.NodeType(t)] = c
	}
	return out, rows.Err()
}

// CountEdgesByType returns a map of EdgeType → count across the whole DB.
func (d *DB) CountEdgesByType() (map[graph.EdgeType]int, error) {
	rows, err := d.sqlDB.Query(`SELECT type, COUNT(*) FROM edges GROUP BY type`)
	if err != nil {
		return nil, fmt.Errorf("count edges: %w", err)
	}
	defer rows.Close()

	out := make(map[graph.EdgeType]int)
	for rows.Next() {
		var t string
		var c int
		if err := rows.Scan(&t, &c); err != nil {
			return nil, err
		}
		out[graph.EdgeType(t)] = c
	}
	return out, rows.Err()
}

// AllNodes returns every node row in id order. Body is omitted to keep the
// payload small — export and visualization callers don't need it, and full
// bodies would balloon the result for large vaults.
func (d *DB) AllNodes() ([]graph.Node, error) {
	const q = `
SELECT id, type, path, title, summary, word_count, modified_at, content_hash, frontmatter
FROM nodes
ORDER BY id`

	rows, err := d.sqlDB.Query(q)
	if err != nil {
		return nil, fmt.Errorf("all nodes: %w", err)
	}
	defer rows.Close()

	var out []graph.Node
	for rows.Next() {
		var (
			n          graph.Node
			nodeType   string
			modifiedAt sql.NullString
			fmJSON     string
		)
		if err := rows.Scan(
			&n.ID, &nodeType, &n.Path, &n.Title, &n.Summary,
			&n.WordCount, &modifiedAt, &n.ContentHash, &fmJSON,
		); err != nil {
			return nil, err
		}
		n.Type = graph.NodeType(nodeType)
		if modifiedAt.Valid && modifiedAt.String != "" {
			if t, err := time.Parse(time.RFC3339, modifiedAt.String); err == nil {
				n.ModifiedAt = t
			}
		}
		if fmJSON != "" {
			if err := json.Unmarshal([]byte(fmJSON), &n.Frontmatter); err != nil {
				return nil, fmt.Errorf("unmarshal frontmatter for %q: %w", n.Path, err)
			}
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// AllEdges returns every edge row in id order.
func (d *DB) AllEdges() ([]graph.Edge, error) {
	const q = `
SELECT id, source_id, target_id, type, context, section_path
FROM edges
ORDER BY id`

	rows, err := d.sqlDB.Query(q)
	if err != nil {
		return nil, fmt.Errorf("all edges: %w", err)
	}
	defer rows.Close()

	var out []graph.Edge
	for rows.Next() {
		var (
			e        graph.Edge
			edgeType string
		)
		if err := rows.Scan(&e.ID, &e.SourceID, &e.TargetID, &edgeType, &e.Context, &e.SectionPath); err != nil {
			return nil, err
		}
		e.Type = graph.EdgeType(edgeType)
		out = append(out, e)
	}
	return out, rows.Err()
}

// marshalFrontmatter produces a JSON string for storage in nodes.frontmatter.
// nil or empty maps produce `{}` for consistency.
func marshalFrontmatter(fm map[string]any) (string, error) {
	if fm == nil {
		return "{}", nil
	}
	b, err := json.Marshal(fm)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
