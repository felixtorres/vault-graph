package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "graph.db")
	db, err := Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestOpenAppliesSchema(t *testing.T) {
	db := openTestDB(t)

	// schema_version must have one row per applied migration, and its max
	// must equal the code's SchemaVersion.
	var count, maxVer int
	err := db.SQL().QueryRow(`SELECT COUNT(*), COALESCE(MAX(version), 0) FROM schema_version`).Scan(&count, &maxVer)
	require.NoError(t, err)
	assert.Equal(t, graph.SchemaVersion, count)
	assert.Equal(t, graph.SchemaVersion, maxVer)

	// Core tables exist.
	for _, table := range []string{"nodes", "edges", "sync", "nodes_fts"} {
		var name string
		err := db.SQL().QueryRow(
			`SELECT name FROM sqlite_master WHERE name = ?`, table,
		).Scan(&name)
		require.NoError(t, err, "table %q should exist", table)
		assert.Equal(t, table, name)
	}
}

func TestOpenWALModeEnabled(t *testing.T) {
	db := openTestDB(t)
	var mode string
	err := db.SQL().QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	require.NoError(t, err)
	assert.Equal(t, "wal", mode)
}

func TestReopenDoesNotReapplyMigrations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "graph.db")

	db1, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, db1.Close())

	// Second open against the same file must not error (would otherwise try
	// to re-run CREATE TABLE on existing tables — they use IF NOT EXISTS,
	// but the schema_version row would be duplicated without guard).
	db2, err := Open(path)
	require.NoError(t, err)
	defer db2.Close()

	var count int
	err = db2.SQL().QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, graph.SchemaVersion, count, "schema_version rows must not duplicate on reopen")
}

func TestUpsertNodeRoundtrip(t *testing.T) {
	db := openTestDB(t)

	n := graph.Node{
		Type:        graph.NodeNote,
		Path:        "Projects/Alpha.md",
		Title:       "Alpha",
		Summary:     "Flagship project.",
		Body:        "# Alpha\n\nContent.",
		WordCount:   3,
		ModifiedAt:  time.Date(2026, 4, 22, 12, 0, 0, 0, time.UTC),
		ContentHash: "deadbeef",
		Frontmatter: map[string]any{"type": "project", "status": "active"},
	}

	var id int64
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		var err error
		id, err = db.UpsertNode(tx, n)
		return err
	}))
	assert.Greater(t, id, int64(0))

	got, err := db.GetNodeByPath(n.Path)
	require.NoError(t, err)
	require.NotNil(t, got)

	assert.Equal(t, n.Path, got.Path)
	assert.Equal(t, n.Title, got.Title)
	assert.Equal(t, n.Summary, got.Summary)
	assert.Equal(t, n.Body, got.Body)
	assert.Equal(t, n.WordCount, got.WordCount)
	assert.Equal(t, n.ContentHash, got.ContentHash)
	assert.Equal(t, n.ModifiedAt.Unix(), got.ModifiedAt.Unix())
	assert.Equal(t, "project", got.Frontmatter["type"])
	assert.Equal(t, "active", got.Frontmatter["status"])
}

func TestUpsertNodeIdempotent(t *testing.T) {
	db := openTestDB(t)
	n := graph.Node{Type: graph.NodeNote, Path: "p.md", Title: "T1", Body: "b1"}

	var id1, id2 int64
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		var err error
		id1, err = db.UpsertNode(tx, n)
		return err
	}))

	n.Title = "T2"
	n.Body = "b2"
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		var err error
		id2, err = db.UpsertNode(tx, n)
		return err
	}))

	assert.Equal(t, id1, id2, "same path must map to the same id on upsert")

	got, err := db.GetNodeByPath("p.md")
	require.NoError(t, err)
	assert.Equal(t, "T2", got.Title)
	assert.Equal(t, "b2", got.Body)
}

func TestGetNodeByPathUnknown(t *testing.T) {
	db := openTestDB(t)
	got, err := db.GetNodeByPath("does/not/exist.md")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestInsertEdgeAndDeleteFromSource(t *testing.T) {
	db := openTestDB(t)

	var srcID, dstID int64
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		var err error
		srcID, err = db.UpsertNode(tx, graph.Node{Type: graph.NodeNote, Path: "a.md", Title: "A"})
		if err != nil {
			return err
		}
		dstID, err = db.UpsertNode(tx, graph.Node{Type: graph.NodeNote, Path: "b.md", Title: "B"})
		if err != nil {
			return err
		}
		_, err = db.InsertEdge(tx, graph.Edge{
			SourceID: srcID, TargetID: dstID,
			Type: graph.EdgeLinksTo, SectionPath: "Vision",
		})
		return err
	}))

	counts, err := db.CountEdgesByType()
	require.NoError(t, err)
	assert.Equal(t, 1, counts[graph.EdgeLinksTo])

	// Remove outgoing edges from src; counts should drop back to zero.
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		_, err := db.DeleteEdgesFromSource(tx, srcID)
		return err
	}))

	counts, err = db.CountEdgesByType()
	require.NoError(t, err)
	assert.Zero(t, counts[graph.EdgeLinksTo])
}

func TestSyncUpsertAndGet(t *testing.T) {
	db := openTestDB(t)

	mtime, size, hash, err := db.GetSync("some/path.md")
	require.NoError(t, err)
	assert.Zero(t, mtime)
	assert.Zero(t, size)
	assert.Empty(t, hash)

	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		return db.UpsertSync(tx, "some/path.md", 1700000000, 512, "abc123")
	}))

	mtime, size, hash, err = db.GetSync("some/path.md")
	require.NoError(t, err)
	assert.EqualValues(t, 1700000000, mtime)
	assert.EqualValues(t, 512, size)
	assert.Equal(t, "abc123", hash)

	// Update with newer values.
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		return db.UpsertSync(tx, "some/path.md", 1800000000, 1024, "def456")
	}))
	mtime, size, hash, err = db.GetSync("some/path.md")
	require.NoError(t, err)
	assert.EqualValues(t, 1800000000, mtime)
	assert.EqualValues(t, 1024, size)
	assert.Equal(t, "def456", hash)
}

func TestFTSTriggersSyncOnInsertUpdateDelete(t *testing.T) {
	db := openTestDB(t)

	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		_, err := db.UpsertNode(tx, graph.Node{
			Type: graph.NodeNote, Path: "x.md",
			Title: "Unique Alpha", Summary: "Widget one", Body: "The body has tokens.",
		})
		return err
	}))

	// FTS5 should now match "Alpha" and return exactly one row.
	var hits int
	err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM nodes_fts WHERE nodes_fts MATCH ?`, "Alpha",
	).Scan(&hits)
	require.NoError(t, err)
	assert.Equal(t, 1, hits)

	// Update the title to a word that didn't appear before.
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		_, err := db.UpsertNode(tx, graph.Node{
			Type: graph.NodeNote, Path: "x.md",
			Title: "Renamed Omega", Summary: "Widget two", Body: "Different tokens now.",
		})
		return err
	}))

	err = db.SQL().QueryRow(`SELECT COUNT(*) FROM nodes_fts WHERE nodes_fts MATCH ?`, "Alpha").Scan(&hits)
	require.NoError(t, err)
	assert.Equal(t, 0, hits, "old token must be removed by UPDATE trigger")

	err = db.SQL().QueryRow(`SELECT COUNT(*) FROM nodes_fts WHERE nodes_fts MATCH ?`, "Omega").Scan(&hits)
	require.NoError(t, err)
	assert.Equal(t, 1, hits, "new token must be indexed by UPDATE trigger")

	// Delete the node; FTS index must drop the row.
	_, err = db.SQL().Exec(`DELETE FROM nodes WHERE path = ?`, "x.md")
	require.NoError(t, err)

	err = db.SQL().QueryRow(`SELECT COUNT(*) FROM nodes_fts`).Scan(&hits)
	require.NoError(t, err)
	assert.Equal(t, 0, hits)
}

func TestCountsByType(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, db.WithTx(func(tx *sql.Tx) error {
		for _, p := range []string{"a.md", "b.md", "c.md"} {
			if _, err := db.UpsertNode(tx, graph.Node{Type: graph.NodeNote, Path: p, Title: p}); err != nil {
				return err
			}
		}
		if _, err := db.UpsertNode(tx, graph.Node{Type: graph.NodeTag, Path: "#ai", Title: "#ai"}); err != nil {
			return err
		}
		return nil
	}))

	counts, err := db.CountNodesByType()
	require.NoError(t, err)
	assert.Equal(t, 3, counts[graph.NodeNote])
	assert.Equal(t, 1, counts[graph.NodeTag])
}

func TestWithTxRollsBackOnError(t *testing.T) {
	db := openTestDB(t)

	boom := assert.AnError
	err := db.WithTx(func(tx *sql.Tx) error {
		if _, err := db.UpsertNode(tx, graph.Node{Type: graph.NodeNote, Path: "doomed.md", Title: "D"}); err != nil {
			return err
		}
		return boom
	})
	assert.ErrorIs(t, err, boom)

	// The inserted row must not have survived.
	got, err := db.GetNodeByPath("doomed.md")
	require.NoError(t, err)
	assert.Nil(t, got)
}
