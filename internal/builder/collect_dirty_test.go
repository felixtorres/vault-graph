package builder

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCollectDirty_FastPathSkipsReadOnNoOpSync verifies that a second Build
// against an unchanged vault takes the (mtime, size) fast path: no files get
// re-read, all are skipped.
func TestCollectDirty_FastPathSkipsReadOnNoOpSync(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	first, err := Build(vault, db, cfg)
	require.NoError(t, err)
	require.Greater(t, first.NotesIndexed, 0)

	// Second run with nothing changed should be entirely skipped.
	second, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 0, second.NotesIndexed, "no file should be re-indexed")
	assert.Equal(t, first.NotesIndexed, second.Skipped, "every file should hit the fast path")
}

// TestCollectDirty_SizeChangeDetected covers the main reason size is in the
// fast-path tuple: a file edited within the same clock second as the last
// sync keeps mtime but changes size.
func TestCollectDirty_SizeChangeDetected(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	// Overwrite file content AND rewind mtime to exactly what was stored —
	// this simulates the same-second-edit race.
	target := filepath.Join(vault, "Projects/Alpha.md")
	orig, err := os.ReadFile(target)
	require.NoError(t, err)

	mtime, size, hash, err := db.GetSync("Projects/Alpha.md")
	require.NoError(t, err)
	require.NotZero(t, mtime)
	require.Greater(t, size, int64(0), "v2 schema should record size")
	require.NotEmpty(t, hash)

	// Append text (size grows), then reset mtime to the stored value.
	require.NoError(t, os.WriteFile(target, append(orig, []byte("\n\nextra\n")...), 0o644))
	require.NoError(t, os.Chtimes(target, time.Unix(mtime, 0), time.Unix(mtime, 0)))

	res, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 1, res.NotesIndexed, "size change alone must defeat the mtime fast path")
}

// TestCollectDirty_TouchWithoutContentChangeIsIdempotent covers the inverse:
// mtime bumped (e.g. via `touch`) but bytes unchanged. The hash check should
// catch it and avoid re-indexing.
func TestCollectDirty_TouchWithoutContentChangeIsIdempotent(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	// Bump mtime without touching bytes.
	target := filepath.Join(vault, "Projects/Alpha.md")
	future := time.Now().Add(2 * time.Minute)
	require.NoError(t, os.Chtimes(target, future, future))

	res, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 0, res.NotesIndexed, "touch without content change should not re-index")

	// And the stored mtime should now be patched forward so the next run
	// hits the fast path.
	stored, _, _, err := db.GetSync("Projects/Alpha.md")
	require.NoError(t, err)
	assert.Equal(t, future.Unix(), stored)
}

// TestCollectDirty_LegacyV1RowFallsBackToHash covers existing deployments:
// a sync row written before the size column was added (simulated by zeroing
// size in place) must re-verify via hash rather than trusting the fast path.
func TestCollectDirty_LegacyV1RowFallsBackToHash(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	// Zero out size on one row to look like a v1-migrated sync row.
	_, err = db.SQL().Exec(`UPDATE sync SET size = 0 WHERE path = ?`, "Projects/Alpha.md")
	require.NoError(t, err)

	// A no-op Build should still not re-index — the slow-path hash check
	// confirms content is unchanged and patches size forward.
	res, err := Build(vault, db, cfg)
	require.NoError(t, err)
	assert.Equal(t, 0, res.NotesIndexed)

	// size should now be restored to the real file size.
	_, size, _, err := db.GetSync("Projects/Alpha.md")
	require.NoError(t, err)

	info, err := os.Stat(filepath.Join(vault, "Projects/Alpha.md"))
	require.NoError(t, err)
	assert.Equal(t, info.Size(), size)
}
