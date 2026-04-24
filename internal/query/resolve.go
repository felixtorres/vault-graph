package query

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/felixtorres/vault-graph/internal/store"
)

// ErrAmbiguous is returned when a target resolves to multiple candidate
// nodes and the caller hasn't provided enough to disambiguate.
var ErrAmbiguous = errors.New("target is ambiguous")

// ErrNotFound is returned when no node matches the target.
var ErrNotFound = errors.New("target not found")

// resolveTarget turns a human-provided target into a single node.
//
// Lookup ladder:
//  1. Exact path match.
//  2. Exact title match. Single result → matched. Multiple → ambiguous.
//  3. Path suffix match (path LIKE '%target%'). Single result → matched.
//  4. Title LIKE '%target%'. Single → matched.
//
// The ladder is intentionally strict-then-loose so an exact path always
// wins; only fall back to fuzzy when exact lookups fail.
func resolveTarget(db *store.DB, target string) (*NodeBrief, error) {
	sqlDB := db.SQL()

	// 1. Exact path.
	if n, err := queryOneNode(sqlDB, `SELECT id, type, path, title, summary FROM nodes WHERE path = ?`, target); err == nil {
		return n, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	// 2. Exact title (case-insensitive).
	rows, err := sqlDB.Query(
		`SELECT id, type, path, title, summary FROM nodes WHERE LOWER(title) = LOWER(?) LIMIT 2`,
		target,
	)
	if err != nil {
		return nil, err
	}
	titleMatches, err := scanNodes(rows)
	if err != nil {
		return nil, err
	}
	if len(titleMatches) == 1 {
		return &titleMatches[0], nil
	}
	if len(titleMatches) > 1 {
		return nil, fmt.Errorf("%w: %d notes titled %q — pass a path instead", ErrAmbiguous, len(titleMatches), target)
	}

	// 3. Path LIKE (single match only).
	rows, err = sqlDB.Query(
		`SELECT id, type, path, title, summary FROM nodes WHERE path LIKE ? LIMIT 2`,
		"%"+target+"%",
	)
	if err != nil {
		return nil, err
	}
	pathMatches, err := scanNodes(rows)
	if err != nil {
		return nil, err
	}
	if len(pathMatches) == 1 {
		return &pathMatches[0], nil
	}
	if len(pathMatches) > 1 {
		return nil, fmt.Errorf("%w: %d paths contain %q", ErrAmbiguous, len(pathMatches), target)
	}

	// 4. Fuzzy title.
	rows, err = sqlDB.Query(
		`SELECT id, type, path, title, summary FROM nodes WHERE title LIKE ? LIMIT 2`,
		"%"+target+"%",
	)
	if err != nil {
		return nil, err
	}
	fuzzyMatches, err := scanNodes(rows)
	if err != nil {
		return nil, err
	}
	if len(fuzzyMatches) == 1 {
		return &fuzzyMatches[0], nil
	}
	if len(fuzzyMatches) > 1 {
		return nil, fmt.Errorf("%w: %d titles contain %q", ErrAmbiguous, len(fuzzyMatches), target)
	}

	return nil, fmt.Errorf("%w: %q", ErrNotFound, target)
}

// queryOneNode runs a query returning one node. Returns ErrNotFound if empty.
func queryOneNode(db *sql.DB, q string, args ...any) (*NodeBrief, error) {
	var n NodeBrief
	err := db.QueryRow(q, args...).Scan(&n.ID, &n.Type, &n.Path, &n.Title, &n.Summary)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &n, nil
}

// scanNodes drains rows into a []NodeBrief.
func scanNodes(rows *sql.Rows) ([]NodeBrief, error) {
	defer rows.Close()
	var out []NodeBrief
	for rows.Next() {
		var n NodeBrief
		if err := rows.Scan(&n.ID, &n.Type, &n.Path, &n.Title, &n.Summary); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// dirOf returns the vault-relative directory of a path.
func dirOf(p string) string {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}
