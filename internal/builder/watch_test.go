package builder

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Watch tests are timing-sensitive; we shorten the debounce and use a
// channel to synchronize instead of sleeping.
const testDebounce = 50 * time.Millisecond

func TestWatcher_RebuildOnFileChange(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	// Initial build.
	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	built := make(chan *BuildResult, 4)
	w, err := NewWatcher(vault, db, cfg)
	require.NoError(t, err)
	w.Debounce = testDebounce
	w.Built = built

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Run(ctx) }()

	// Wait a beat so the watcher is ready to receive events.
	time.Sleep(20 * time.Millisecond)

	// Touch an existing file with new content.
	target := filepath.Join(vault, "Projects/Alpha.md")
	body, err := os.ReadFile(target)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(target, append(body, []byte("\n\nextra line to bump mtime + hash\n")...), 0o644))

	select {
	case res := <-built:
		assert.Equal(t, 1, res.NotesIndexed, "exactly one dirty file should be re-indexed")
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not fire within 2s of file change")
	}
}

func TestWatcher_RebuildOnNewFile(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	built := make(chan *BuildResult, 4)
	w, err := NewWatcher(vault, db, cfg)
	require.NoError(t, err)
	w.Debounce = testDebounce
	w.Built = built

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)

	// Create a brand-new note.
	fresh := filepath.Join(vault, "Projects/Brand-New.md")
	require.NoError(t, os.WriteFile(fresh, []byte("# Brand-New\n\nFresh note.\n"), 0o644))

	select {
	case res := <-built:
		assert.GreaterOrEqual(t, res.NotesIndexed, 1)
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not fire on new file")
	}

	n, err := db.GetNodeByPath("Projects/Brand-New.md")
	require.NoError(t, err)
	require.NotNil(t, n)
	assert.Equal(t, "Brand-New", n.Title)
}

func TestWatcher_RebuildOnDelete(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	built := make(chan *BuildResult, 4)
	w, err := NewWatcher(vault, db, cfg)
	require.NoError(t, err)
	w.Debounce = testDebounce
	w.Built = built

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)

	require.NoError(t, os.Remove(filepath.Join(vault, "orphan.md")))

	select {
	case res := <-built:
		assert.Equal(t, 1, res.NotesRemoved)
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not fire on delete")
	}

	gone, err := db.GetNodeByPath("orphan.md")
	require.NoError(t, err)
	assert.Nil(t, gone)
}

func TestWatcher_IgnoresObsidianWriteStorms(t *testing.T) {
	vault := mirrorVault(t)
	db := openTempDBLC(t)
	cfg := fixtureConfig()

	_, err := Build(vault, db, cfg)
	require.NoError(t, err)

	built := make(chan *BuildResult, 4)
	w, err := NewWatcher(vault, db, cfg)
	require.NoError(t, err)
	w.Debounce = testDebounce
	w.Built = built

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)

	// Obsidian writes to its own config all the time; ensure we don't rebuild.
	obsidianCfg := filepath.Join(vault, ".obsidian", "app.json")
	require.NoError(t, os.WriteFile(obsidianCfg, []byte(`{"changed":true}`), 0o644))

	select {
	case r := <-built:
		t.Fatalf("unexpected rebuild triggered by .obsidian write: %+v", r)
	case <-time.After(200 * time.Millisecond):
		// No rebuild — correct.
	}
}
