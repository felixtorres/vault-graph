package query

import (
	"fmt"
	"sort"
	"strings"

	"github.com/felixtorres/vault-graph/internal/store"
)

// List returns note nodes matching filter, ordered newest-first by
// modified_at (with path as a stable tiebreaker), capped at opts.Limit.
//
// This is the query that backs "what projects have status=active?" and
// "what daily notes are from this week?" — the two use cases PRD §2
// calls out that aren't served by the other tools.
func List(db *store.DB, filter ListFilter, opts Options) ([]NodeBrief, error) {
	if opts.Limit <= 0 {
		opts.Limit = 100
	}

	where := []string{"type = 'note'", "path NOT LIKE '_stub/%'"}
	args := []any{}

	// Frontmatter: AND across entries. An empty value means "key exists
	// and is non-null"; a set value requires equality.
	if len(filter.Frontmatter) > 0 {
		// Sort keys for deterministic SQL (stable query plans, easier debugging).
		keys := make([]string, 0, len(filter.Frontmatter))
		for k := range filter.Frontmatter {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := filter.Frontmatter[k]
			if v == "" {
				where = append(where, "json_extract(frontmatter, ?) IS NOT NULL")
				args = append(args, "$."+k)
			} else {
				where = append(where, "json_extract(frontmatter, ?) = ?")
				args = append(args, "$."+k, v)
			}
		}
	}

	if filter.PathPrefix != "" {
		where = append(where, "path LIKE ?")
		args = append(args, filter.PathPrefix+"%")
	}
	if filter.After != "" {
		where = append(where, "modified_at >= ?")
		args = append(args, filter.After)
	}
	if filter.Before != "" {
		where = append(where, "modified_at < ?")
		args = append(args, filter.Before)
	}

	q := fmt.Sprintf(`
		SELECT id, type, path, title, summary
		FROM nodes
		WHERE %s
		ORDER BY COALESCE(modified_at, '') DESC, path ASC
		LIMIT ?
	`, strings.Join(where, " AND "))
	args = append(args, opts.Limit)

	rows, err := db.SQL().Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}
	return scanNodes(rows)
}
