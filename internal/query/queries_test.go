package query

import (
	"path/filepath"
	"testing"

	"github.com/felixtorres/vault-graph/internal/builder"
	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// indexed opens a temp DB and builds the fixture vault into it.
func indexed(t *testing.T) *store.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "query.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	abs, err := filepath.Abs("../../testdata/fixtures/vault")
	require.NoError(t, err)

	cfg := config.Default()
	cfg.IgnoreGlobs = []string{".obsidian/**", "attachments/**"}
	_, err = builder.Build(abs, db, cfg)
	require.NoError(t, err)
	return db
}

func TestResolveTarget_ExactPath(t *testing.T) {
	db := indexed(t)
	n, err := resolveTarget(db, "Projects/Alpha.md")
	require.NoError(t, err)
	assert.Equal(t, "Alpha", n.Title)
	assert.Equal(t, "note", n.Type)
}

func TestResolveTarget_ExactTitle(t *testing.T) {
	db := indexed(t)
	n, err := resolveTarget(db, "Alpha")
	require.NoError(t, err)
	assert.Equal(t, "Projects/Alpha.md", n.Path)
}

func TestResolveTarget_PartialPath(t *testing.T) {
	db := indexed(t)
	n, err := resolveTarget(db, "Projects/Alpha")
	require.NoError(t, err)
	assert.Equal(t, "Projects/Alpha.md", n.Path)
}

func TestResolveTarget_NotFound(t *testing.T) {
	db := indexed(t)
	_, err := resolveTarget(db, "SurelyNotHere")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestContext_Alpha(t *testing.T) {
	db := indexed(t)
	res, err := Context(db, "Alpha", Options{Depth: 1})
	require.NoError(t, err)

	assert.Equal(t, "Projects/Alpha.md", res.Center.Path)

	// Depth 1: Alpha's direct neighbors (notes only, no tags/folders shown).
	var paths []string
	for _, n := range res.Nodes {
		paths = append(paths, n.Path)
	}
	assert.Contains(t, paths, "Projects/Alpha.md")
	assert.Contains(t, paths, "Projects/Beta.md", "Alpha links to Beta")
	assert.Contains(t, paths, "Concepts/Widget.md", "Alpha links to Widget")
	assert.Contains(t, paths, "no-title.md", "no-title links to Alpha (inbound counts at depth 1)")
	assert.Contains(t, paths, "Daily/2026-04-22.md", "Daily links to Alpha")

	// Edges among the subgraph are present — at minimum Alpha→Beta.
	foundAlphaBeta := false
	for _, e := range res.Edges {
		if e.FromPath == "Projects/Alpha.md" && e.ToPath == "Projects/Beta.md" {
			foundAlphaBeta = true
			break
		}
	}
	assert.True(t, foundAlphaBeta, "Alpha→Beta edge must appear in the subgraph")
}

func TestSearch_FTS(t *testing.T) {
	db := indexed(t)
	out, err := Search(db, "widget", Options{Limit: 10})
	require.NoError(t, err)
	require.NotEmpty(t, out)

	// Widget itself must appear. Title matches are high-rank.
	var paths []string
	for _, r := range out {
		paths = append(paths, r.Node.Path)
	}
	assert.Contains(t, paths, "Concepts/Widget.md")
}

func TestBacklinks_Alpha(t *testing.T) {
	db := indexed(t)
	links, err := Backlinks(db, "Projects/Alpha.md", Options{Limit: 50})
	require.NoError(t, err)

	// Expected inbound edges to Alpha: Beta(embed), Beta(#Vision),
	// Widget(#^intro), Widget(callout), Daily, no-title = 6 edges.
	assert.Len(t, links, 6)

	sources := map[string]int{}
	for _, b := range links {
		sources[b.Source.Path]++
	}
	assert.Equal(t, 2, sources["Projects/Beta.md"], "Beta contributes 2 links to Alpha")
	assert.Equal(t, 2, sources["Concepts/Widget.md"], "Widget contributes 2 links to Alpha")
	assert.Equal(t, 1, sources["Daily/2026-04-22.md"])
	assert.Equal(t, 1, sources["no-title.md"])
}

func TestRelated_Alpha(t *testing.T) {
	db := indexed(t)
	out, err := Related(db, "Alpha", Options{Limit: 10})
	require.NoError(t, err)

	byPath := map[string]RelatedEntry{}
	for _, r := range out {
		byPath[r.Node.Path] = r
	}

	// Beta: shared_tag (both tagged 'project') + same_folder (Projects/).
	beta, ok := byPath["Projects/Beta.md"]
	require.True(t, ok, "Beta must be related")
	assert.Contains(t, beta.Reason, "shared_tag")
	assert.Contains(t, beta.Reason, "same_folder")
	assert.GreaterOrEqual(t, beta.Score, 3.0)

	// Widget: reachable via transitive link (Alpha→Beta→Widget).
	widget, ok := byPath["Concepts/Widget.md"]
	require.True(t, ok, "Widget must be related via transitive link")
	assert.Contains(t, widget.Reason, "transitive_link")
}

func TestTags_Listing(t *testing.T) {
	db := indexed(t)
	out, err := Tags(db, "", Options{Limit: 20})
	require.NoError(t, err)
	require.NotEmpty(t, out)

	byName := map[string]int{}
	for _, t := range out {
		byName[t.Name] = t.Count
	}
	// 'project' appears on Alpha + Beta = 2.
	assert.Equal(t, 2, byName["project"])
	// 'idea' appears on Beta + Daily = 2.
	assert.Equal(t, 2, byName["idea"])
	// 'flagship' only on Alpha = 1.
	assert.Equal(t, 1, byName["flagship"])
}

func TestTags_Filter(t *testing.T) {
	db := indexed(t)
	out, err := Tags(db, "project", Options{Limit: 20})
	require.NoError(t, err)
	require.Len(t, out, 1)

	entry := out[0]
	assert.Equal(t, "project", entry.Name)
	assert.Equal(t, 2, entry.Count)

	var notePaths []string
	for _, n := range entry.Notes {
		notePaths = append(notePaths, n.Path)
	}
	assert.ElementsMatch(t, []string{"Projects/Alpha.md", "Projects/Beta.md"}, notePaths)
}

func TestTags_UnknownTag(t *testing.T) {
	db := indexed(t)
	_, err := Tags(db, "nonexistent", Options{})
	assert.ErrorIs(t, err, ErrNotFound)
}
