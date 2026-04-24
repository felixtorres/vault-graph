package builder

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/felixtorres/vault-graph/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mirrorVault copies the fixture vault to a fresh tempdir so tests can
// mutate it (delete, rename) without touching the shared fixtures.
func mirrorVault(t *testing.T) string {
	t.Helper()
	src := fixtureVault(t)
	dst := t.TempDir()
	require.NoError(t, copyTree(src, dst))
	return dst
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		defer out.Close()
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
		return nil
	})
}

func openTempDBLC(t *testing.T) *store.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "graph.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestBuild_DeleteRemovesNodeAndEdges proves the builder cascades on delete:
// after a file vanishes from the vault, its node and every edge touching it
// are gone and the sync row is cleaned.
func TestBuild_DeleteRemovesNodeAndEdges(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)

	cfg := fixtureConfig()

	// Initial build.
	res, err := Build(vault, db, cfg)
	require.NoError(t, err)
	require.Equal(t, 6, res.NotesIndexed)

	// Confirm Beta is indexed and has edges both in and out.
	beta, err := db.GetNodeByPath("Projects/Beta.md")
	require.NoError(t, err)
	require.NotNil(t, beta)

	var edgeCountBefore int
	err = db.SQL().QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_id = ? OR target_id = ?`,
		beta.ID, beta.ID,
	).Scan(&edgeCountBefore)
	require.NoError(t, err)
	require.Greater(t, edgeCountBefore, 0)

	// Delete the file and re-sync.
	require.NoError(t, os.Remove(filepath.Join(vault, "Projects/Beta.md")))

	res2, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 1, res2.NotesRemoved, "Beta should be counted as removed")
	assert.Equal(t, 0, res2.NotesRenamed)

	// Node must be gone.
	gone, err := db.GetNodeByPath("Projects/Beta.md")
	require.NoError(t, err)
	assert.Nil(t, gone)

	// Sync row must be gone.
	mt, size, hash, err := db.GetSync("Projects/Beta.md")
	require.NoError(t, err)
	assert.Zero(t, mt)
	assert.Zero(t, size)
	assert.Empty(t, hash)

	// Edges touching Beta's old id must be gone (cascade did its job).
	var edgeCountAfter int
	err = db.SQL().QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_id = ? OR target_id = ?`,
		beta.ID, beta.ID,
	).Scan(&edgeCountAfter)
	require.NoError(t, err)
	assert.Zero(t, edgeCountAfter)
}

// TestBuild_RenamePreservesNodeID renames a file in the mirrored vault and
// confirms the node's id is reused (so inbound edges survive), the old
// path is gone, and no extra node appears.
func TestBuild_RenamePreservesNodeID(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)

	cfg := fixtureConfig()

	res, err := Build(vault, db, cfg)
	require.NoError(t, err)
	require.Equal(t, 6, res.NotesIndexed)

	// Capture Beta's id before rename.
	beta, err := db.GetNodeByPath("Projects/Beta.md")
	require.NoError(t, err)
	require.NotNil(t, beta)
	origID := beta.ID

	// Count inbound edges before — every edge where Beta is the target.
	var inboundBefore int
	err = db.SQL().QueryRow(
		`SELECT COUNT(*) FROM edges WHERE target_id = ?`, origID,
	).Scan(&inboundBefore)
	require.NoError(t, err)
	require.Greater(t, inboundBefore, 0)

	// Rename Projects/Beta.md → Projects/Gamma.md and re-sync.
	oldPath := filepath.Join(vault, "Projects/Beta.md")
	newPath := filepath.Join(vault, "Projects/Gamma.md")
	require.NoError(t, os.Rename(oldPath, newPath))

	res2, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 1, res2.NotesRenamed, "should detect rename via content-hash match")
	assert.Zero(t, res2.NotesRemoved)

	// Old path must be absent.
	old, err := db.GetNodeByPath("Projects/Beta.md")
	require.NoError(t, err)
	assert.Nil(t, old)

	// New path must exist and carry the ORIGINAL id.
	moved, err := db.GetNodeByPath("Projects/Gamma.md")
	require.NoError(t, err)
	require.NotNil(t, moved)
	assert.Equal(t, origID, moved.ID, "id must be preserved across rename")

	// Inbound edges must still point at origID (which is now Gamma).
	var inboundAfter int
	err = db.SQL().QueryRow(
		`SELECT COUNT(*) FROM edges WHERE target_id = ?`, origID,
	).Scan(&inboundAfter)
	require.NoError(t, err)
	assert.Equal(t, inboundBefore, inboundAfter, "inbound edges must survive the rename")
}

// TestBuild_DeleteAndAddAreNotMistakenForRename covers the negative case:
// when a file is deleted and a *different* file is added (different hash),
// we should see one removal and one fresh index, never a rename.
func TestBuild_DeleteAndAddAreNotMistakenForRename(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	require.NoError(t, os.Remove(filepath.Join(vault, "orphan.md")))
	require.NoError(t, os.WriteFile(
		filepath.Join(vault, "fresh.md"),
		[]byte("# Fresh\n\nBrand new content unrelated to any existing hash.\n"),
		0o644,
	))

	res, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 1, res.NotesRemoved)
	assert.Equal(t, 0, res.NotesRenamed)
	assert.Equal(t, 1, res.NotesIndexed)

	// orphan gone, fresh present.
	gone, err := db.GetNodeByPath("orphan.md")
	require.NoError(t, err)
	assert.Nil(t, gone)

	fresh, err := db.GetNodeByPath("fresh.md")
	require.NoError(t, err)
	require.NotNil(t, fresh)
	assert.Equal(t, "Fresh", fresh.Title)
}

// TestBuild_StubCreatedForDeletedTargetStaysIntact is a regression guard:
// after deleting a note that had inbound wikilinks, those referring notes'
// edges should NOT dangle with invalid target_ids — CASCADE clears them.
func TestBuild_StubCreatedForDeletedTargetStaysIntact(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	// Alpha is a high-degree target. Delete it and confirm no orphan
	// edges point at its id.
	alpha, err := db.GetNodeByPath("Projects/Alpha.md")
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(vault, "Projects/Alpha.md")))

	_, err = Build(vault, db, cfg)
	require.NoError(t, err)

	var hangovers int
	err = db.SQL().QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_id = ? OR target_id = ?`,
		alpha.ID, alpha.ID,
	).Scan(&hangovers)
	require.NoError(t, err)
	assert.Zero(t, hangovers, "no edges may reference a deleted node's id")

	// Types still correct.
	nodes, err := db.CountNodesByType()
	require.NoError(t, err)
	assert.Equal(t, 5, nodes[graph.NodeNote])
}
