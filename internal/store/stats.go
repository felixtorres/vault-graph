package store

import (
	"fmt"

	"github.com/felixtorres/vault-graph/internal/graph"
)

// StatsResult is the vault-wide summary rendered by `vault-graph stats`.
type StatsResult struct {
	NodesByType  map[graph.NodeType]int
	EdgesByType  map[graph.EdgeType]int
	OrphanCount  int
	StubCount    int
	TopConnected []ConnectedNode
}

// ConnectedNode is a single row in the "most-connected notes" table.
type ConnectedNode struct {
	Path   string
	Title  string
	Degree int
}

// Stats aggregates counts and the top-N most-connected notes.
func (d *DB) Stats(topN int) (*StatsResult, error) {
	nodes, err := d.CountNodesByType()
	if err != nil {
		return nil, err
	}
	edges, err := d.CountEdgesByType()
	if err != nil {
		return nil, err
	}

	s := &StatsResult{NodesByType: nodes, EdgesByType: edges}

	// Orphan: a note with no edges pointing in or out.
	err = d.sqlDB.QueryRow(`
		SELECT COUNT(*) FROM nodes n
		WHERE n.type = 'note'
		  AND NOT EXISTS (SELECT 1 FROM edges WHERE source_id = n.id OR target_id = n.id)
	`).Scan(&s.OrphanCount)
	if err != nil {
		return nil, fmt.Errorf("count orphans: %w", err)
	}

	// Stub: builder writes stubs at paths like `_stub/<raw>.md`.
	err = d.sqlDB.QueryRow(
		`SELECT COUNT(*) FROM nodes WHERE type = 'note' AND path LIKE '_stub/%'`,
	).Scan(&s.StubCount)
	if err != nil {
		return nil, fmt.Errorf("count stubs: %w", err)
	}

	// Top-N most-connected notes (by in+out degree).
	rows, err := d.sqlDB.Query(`
		SELECT n.path, n.title,
		       (SELECT COUNT(*) FROM edges WHERE source_id = n.id) +
		       (SELECT COUNT(*) FROM edges WHERE target_id = n.id) AS degree
		FROM nodes n
		WHERE n.type = 'note'
		ORDER BY degree DESC, n.path ASC
		LIMIT ?
	`, topN)
	if err != nil {
		return nil, fmt.Errorf("top connected: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var c ConnectedNode
		if err := rows.Scan(&c.Path, &c.Title, &c.Degree); err != nil {
			return nil, err
		}
		s.TopConnected = append(s.TopConnected, c)
	}
	return s, rows.Err()
}
