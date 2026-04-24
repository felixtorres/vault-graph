package query

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/felixtorres/vault-graph/internal/store"
)

// Context returns the connected subgraph centered on target, with configurable
// depth. Results exclude tag, folder, and stub nodes from the visible node
// list — they remain reachable via edges but are excluded from the primary
// list (caller inspecting edges sees them in the "to"/"from" paths).
//
// This is the main "bootstrap me" call for an agent: one tool use → the
// whole relevant subgraph with summaries.
func Context(db *store.DB, target string, opts Options) (*ContextResult, error) {
	if opts.Depth <= 0 {
		opts.Depth = 2
	}

	center, err := resolveTarget(db, target)
	if err != nil {
		return nil, err
	}

	sqlDB := db.SQL()

	// Collect reachable node ids within depth via a recursive CTE that walks
	// edges in both directions.
	rows, err := sqlDB.Query(`
		WITH RECURSIVE reachable(id, depth) AS (
			SELECT ?, 0
			UNION
			SELECT e.target_id, r.depth + 1
			FROM edges e JOIN reachable r ON e.source_id = r.id
			WHERE r.depth < ?
			UNION
			SELECT e.source_id, r.depth + 1
			FROM edges e JOIN reachable r ON e.target_id = r.id
			WHERE r.depth < ?
		)
		SELECT DISTINCT id FROM reachable
	`, center.ID, opts.Depth, opts.Depth)
	if err != nil {
		return nil, fmt.Errorf("context walk: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()

	if len(ids) == 0 {
		return &ContextResult{Center: *center, Depth: opts.Depth}, nil
	}

	// Fetch node details. Exclude stubs (path prefix `_stub/`) from the
	// primary node list but retain them on edge endpoints.
	nodes, err := fetchNodesByIDs(sqlDB, ids)
	if err != nil {
		return nil, err
	}

	// Fetch edges among these nodes.
	edges, err := fetchEdgesAmongIDs(sqlDB, ids)
	if err != nil {
		return nil, err
	}

	// Filter the presented node list — notes + sections only.
	var filtered []NodeBrief
	for _, n := range nodes {
		if n.Type == "note" {
			filtered = append(filtered, n)
		}
	}

	// Sort for stable output.
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].Path < filtered[j].Path })
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].FromPath != edges[j].FromPath {
			return edges[i].FromPath < edges[j].FromPath
		}
		return edges[i].ToPath < edges[j].ToPath
	})

	result := &ContextResult{
		Center: *center,
		Depth:  opts.Depth,
		Nodes:  filtered,
		Edges:  edges,
	}
	trimContextToBudget(result, opts.MaxTokens)
	return result, nil
}

// Search runs a full-text match over nodes_fts and returns NodeBrief hits.
// The text is passed as an FTS5 MATCH pattern; callers are responsible for
// escaping if they want phrase semantics.
func Search(db *store.DB, text string, opts Options) ([]SearchResult, error) {
	if opts.Limit <= 0 {
		opts.Limit = 20
	}

	rows, err := db.SQL().Query(`
		SELECT n.id, n.type, n.path, n.title, n.summary,
		       snippet(nodes_fts, 2, '[', ']', '…', 16) AS snip
		FROM nodes_fts
		JOIN nodes n ON n.id = nodes_fts.rowid
		WHERE nodes_fts MATCH ?
		ORDER BY rank
		LIMIT ?
	`, text, opts.Limit)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	defer rows.Close()

	var out []SearchResult
	for rows.Next() {
		var r SearchResult
		var snip sql.NullString
		if err := rows.Scan(&r.Node.ID, &r.Node.Type, &r.Node.Path, &r.Node.Title, &r.Node.Summary, &snip); err != nil {
			return nil, err
		}
		if snip.Valid {
			r.Snippet = snip.String
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Backlinks returns every note that has an edge pointing at target.
func Backlinks(db *store.DB, target string, opts Options) ([]BacklinkEntry, error) {
	if opts.Limit <= 0 {
		opts.Limit = 100
	}

	center, err := resolveTarget(db, target)
	if err != nil {
		return nil, err
	}

	rows, err := db.SQL().Query(`
		SELECT src.id, src.type, src.path, src.title, src.summary,
		       e.type, e.section_path, e.context
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		WHERE e.target_id = ?
		ORDER BY src.path
		LIMIT ?
	`, center.ID, opts.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BacklinkEntry
	for rows.Next() {
		var b BacklinkEntry
		var section, context sql.NullString
		if err := rows.Scan(
			&b.Source.ID, &b.Source.Type, &b.Source.Path, &b.Source.Title, &b.Source.Summary,
			&b.EdgeType, &section, &context,
		); err != nil {
			return nil, err
		}
		if section.Valid {
			b.SectionPath = section.String
		}
		if context.Valid {
			b.Context = context.String
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Related returns notes connected to target by shared tag, same folder, or
// transitive (2-hop) wikilink. Each entry carries a Reason and a Score.
func Related(db *store.DB, target string, opts Options) ([]RelatedEntry, error) {
	if opts.Limit <= 0 {
		opts.Limit = 20
	}

	center, err := resolveTarget(db, target)
	if err != nil {
		return nil, err
	}
	centerDir := dirOf(center.Path)

	sqlDB := db.SQL()

	// Collect candidates in a map[path] → entry. Scores accumulate across
	// reasons so a note sharing multiple signals rises.
	entries := map[string]*RelatedEntry{}

	// 1. Shared tag: notes that share at least one tag with the center.
	rows, err := sqlDB.Query(`
		SELECT DISTINCT n.id, n.type, n.path, n.title, n.summary
		FROM edges e1
		JOIN edges e2 ON e1.target_id = e2.target_id AND e2.type = 'tagged_with'
		JOIN nodes n ON n.id = e2.source_id
		WHERE e1.source_id = ? AND e1.type = 'tagged_with'
		  AND e2.source_id <> ?
		  AND n.type = 'note'
	`, center.ID, center.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n NodeBrief
		if err := rows.Scan(&n.ID, &n.Type, &n.Path, &n.Title, &n.Summary); err != nil {
			rows.Close()
			return nil, err
		}
		add(entries, n, "shared_tag", 2.0)
	}
	rows.Close()

	// 2. Same folder.
	if centerDir != "" {
		rows, err = sqlDB.Query(`
			SELECT id, type, path, title, summary FROM nodes
			WHERE type = 'note' AND id <> ?
			  AND path LIKE ? AND path NOT LIKE ?
		`, center.ID, centerDir+"/%", centerDir+"/%/%")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var n NodeBrief
			if err := rows.Scan(&n.ID, &n.Type, &n.Path, &n.Title, &n.Summary); err != nil {
				rows.Close()
				return nil, err
			}
			add(entries, n, "same_folder", 1.0)
		}
		rows.Close()
	}

	// 3. Transitive (2-hop) wikilink: A→X→B or B→X→A within links_to /
	// section_links_to.
	rows, err = sqlDB.Query(`
		SELECT DISTINCT n.id, n.type, n.path, n.title, n.summary
		FROM edges e1
		JOIN edges e2 ON e1.target_id = e2.source_id
		JOIN nodes n ON n.id = e2.target_id
		WHERE e1.source_id = ?
		  AND e1.type IN ('links_to','section_links_to')
		  AND e2.type IN ('links_to','section_links_to')
		  AND n.id <> ?
		  AND n.type = 'note'
		  AND n.path NOT LIKE '_stub/%'
	`, center.ID, center.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n NodeBrief
		if err := rows.Scan(&n.ID, &n.Type, &n.Path, &n.Title, &n.Summary); err != nil {
			rows.Close()
			return nil, err
		}
		add(entries, n, "transitive_link", 1.5)
	}
	rows.Close()

	// Flatten and sort by score desc, then path.
	out := make([]RelatedEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Node.Path < out[j].Node.Path
	})
	if len(out) > opts.Limit {
		out = out[:opts.Limit]
	}
	return out, nil
}

// add merges a node into entries with the given reason and score addition.
// If the node already exists, its score is incremented and the reasons are
// concatenated so callers see everything that contributed.
func add(entries map[string]*RelatedEntry, n NodeBrief, reason string, score float64) {
	if e, ok := entries[n.Path]; ok {
		e.Score += score
		if e.Reason != reason {
			e.Reason = e.Reason + "+" + reason
		}
		return
	}
	entries[n.Path] = &RelatedEntry{
		Node:   n,
		Reason: reason,
		Score:  score,
	}
}

// Tags returns either a full tag listing (filter == "") or the notes that
// use a specific tag.
func Tags(db *store.DB, filter string, opts Options) ([]TagEntry, error) {
	if opts.Limit <= 0 {
		opts.Limit = 200
	}

	sqlDB := db.SQL()

	// Listing mode.
	if filter == "" {
		rows, err := sqlDB.Query(`
			SELECT t.title, COUNT(e.id) AS cnt
			FROM nodes t
			LEFT JOIN edges e ON e.target_id = t.id AND e.type = 'tagged_with'
			WHERE t.type = 'tag'
			GROUP BY t.id
			ORDER BY cnt DESC, t.title ASC
			LIMIT ?
		`, opts.Limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []TagEntry
		for rows.Next() {
			var name string
			var cnt int
			if err := rows.Scan(&name, &cnt); err != nil {
				return nil, err
			}
			out = append(out, TagEntry{Name: name, Count: cnt})
		}
		return out, rows.Err()
	}

	// Notes-for-tag mode.
	var tagID int64
	var tagTitle string
	err := sqlDB.QueryRow(
		`SELECT id, title FROM nodes WHERE type='tag' AND LOWER(title) = LOWER(?) LIMIT 1`,
		filter,
	).Scan(&tagID, &tagTitle)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: tag %q", ErrNotFound, filter)
		}
		return nil, err
	}

	rows, err := sqlDB.Query(`
		SELECT n.id, n.type, n.path, n.title, n.summary
		FROM edges e
		JOIN nodes n ON n.id = e.source_id
		WHERE e.target_id = ? AND e.type = 'tagged_with'
		ORDER BY n.path
		LIMIT ?
	`, tagID, opts.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []NodeBrief
	for rows.Next() {
		var n NodeBrief
		if err := rows.Scan(&n.ID, &n.Type, &n.Path, &n.Title, &n.Summary); err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
	return []TagEntry{{Name: tagTitle, Count: len(notes), Notes: notes}}, rows.Err()
}

// fetchNodesByIDs returns node details for a set of ids, in arbitrary order.
func fetchNodesByIDs(db *sql.DB, ids []int64) ([]NodeBrief, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := make([]byte, 0, 2*len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args[i] = id
	}
	q := fmt.Sprintf(
		`SELECT id, type, path, title, summary FROM nodes WHERE id IN (%s)`,
		string(placeholders),
	)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	return scanNodes(rows)
}

// fetchEdgesAmongIDs returns all edges whose source AND target are in ids.
func fetchEdgesAmongIDs(db *sql.DB, ids []int64) ([]EdgeBrief, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := make([]byte, 0, 2*len(ids))
	for i := range ids {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
	}
	ph := string(placeholders)
	q := fmt.Sprintf(`
		SELECT src.path, tgt.path, e.type, e.context, e.section_path
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE e.source_id IN (%s) AND e.target_id IN (%s)
	`, ph, ph)
	args := make([]any, 0, 2*len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EdgeBrief
	for rows.Next() {
		var e EdgeBrief
		var ctx, section sql.NullString
		if err := rows.Scan(&e.FromPath, &e.ToPath, &e.Type, &ctx, &section); err != nil {
			return nil, err
		}
		if ctx.Valid {
			e.Context = ctx.String
		}
		if section.Valid {
			e.SectionPath = section.String
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
