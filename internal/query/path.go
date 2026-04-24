package query

import (
	"database/sql"
	"fmt"

	"github.com/felixtorres/vault-graph/internal/store"
)

// PathStep is one edge along a path between two nodes.
type PathStep struct {
	FromPath string `json:"from"`
	ToPath   string `json:"to"`
	EdgeType string `json:"edge_type"`
}

// PathResult is the BFS result of Path.
type PathResult struct {
	From   NodeBrief  `json:"from"`
	To     NodeBrief  `json:"to"`
	Found  bool       `json:"found"`
	Length int        `json:"length"`
	Steps  []PathStep `json:"steps,omitempty"`
}

// Path finds the shortest path between two nodes via BFS over edges in both
// directions. Returns Found=false when no path of length ≤ maxDepth exists.
//
// "Shortest" is in number of edges (hops), treating the graph as undirected.
// Edges like `tagged_with` and `contained_in` are excluded from traversal —
// we want semantic wikilink paths, not tag-mediated bridges.
func Path(db *store.DB, from, to string, maxDepth int) (*PathResult, error) {
	if maxDepth <= 0 {
		maxDepth = 6
	}

	src, err := resolveTarget(db, from)
	if err != nil {
		return nil, fmt.Errorf("resolve from: %w", err)
	}
	dst, err := resolveTarget(db, to)
	if err != nil {
		return nil, fmt.Errorf("resolve to: %w", err)
	}

	result := &PathResult{From: *src, To: *dst}
	if src.ID == dst.ID {
		result.Found = true
		return result, nil
	}

	// BFS. Queue entries carry parent info so we can reconstruct the path.
	visited := map[int64]qEntry{src.ID: {id: src.ID}}
	queue := []qEntry{{id: src.ID}}

	sqlDB := db.SQL()

	for len(queue) > 0 {
		head := queue[0]
		queue = queue[1:]
		if head.depth >= maxDepth {
			continue
		}

		// Fetch outbound neighbors (edge source_id = head.id).
		rows, err := sqlDB.Query(`
			SELECT e.target_id, tgt.path, src.path, e.type
			FROM edges e
			JOIN nodes tgt ON tgt.id = e.target_id
			JOIN nodes src ON src.id = e.source_id
			WHERE e.source_id = ?
			  AND e.type IN ('links_to','section_links_to')
		`, head.id)
		if err != nil {
			return nil, err
		}
		if err := enqueueNeighbors(rows, head, &queue, visited); err != nil {
			return nil, err
		}

		// Inbound neighbors (edge target_id = head.id).
		rows, err = sqlDB.Query(`
			SELECT e.source_id, src.path, tgt.path, e.type
			FROM edges e
			JOIN nodes src ON src.id = e.source_id
			JOIN nodes tgt ON tgt.id = e.target_id
			WHERE e.target_id = ?
			  AND e.type IN ('links_to','section_links_to')
		`, head.id)
		if err != nil {
			return nil, err
		}
		if err := enqueueNeighbors(rows, head, &queue, visited); err != nil {
			return nil, err
		}

		if _, ok := visited[dst.ID]; ok {
			break
		}
	}

	if _, ok := visited[dst.ID]; !ok {
		return result, nil
	}

	// Reconstruct the path by walking parents back to the source.
	var rev []PathStep
	cur := dst.ID
	for cur != src.ID {
		entry := visited[cur]
		rev = append(rev, entry.edge)
		cur = entry.parent
	}
	// Reverse.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}

	result.Found = true
	result.Length = len(rev)
	result.Steps = rev
	return result, nil
}

// enqueueNeighbors adds unseen neighbors to the BFS queue.
func enqueueNeighbors(rows *sql.Rows, parent qEntry, queue *[]qEntry, visited map[int64]qEntry) error {
	defer rows.Close()
	for rows.Next() {
		var nextID int64
		var fromPath, toPath, edgeType string
		if err := rows.Scan(&nextID, &toPath, &fromPath, &edgeType); err != nil {
			return err
		}
		if _, seen := visited[nextID]; seen {
			continue
		}
		step := PathStep{FromPath: fromPath, ToPath: toPath, EdgeType: edgeType}
		entry := qEntry{id: nextID, parent: parent.id, edge: step, depth: parent.depth + 1}
		visited[nextID] = entry
		*queue = append(*queue, entry)
	}
	return rows.Err()
}

// qEntry is one BFS frontier entry — the current node id, its predecessor
// (for path reconstruction), the edge into it, and its depth from source.
type qEntry struct {
	id     int64
	parent int64
	edge   PathStep
	depth  int
}
