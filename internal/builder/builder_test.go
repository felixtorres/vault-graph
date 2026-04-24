package builder

import (
	"path/filepath"
	"testing"

	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/felixtorres/vault-graph/internal/parser"
	"github.com/felixtorres/vault-graph/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parserWL constructs a minimal parser.Wikilink for resolver tests.
func parserWL(rawTarget string, isEmbed bool) parser.Wikilink {
	return parser.Wikilink{RawTarget: rawTarget, IsEmbed: isEmbed}
}

// fixtureVault resolves the shared fixture vault path.
func fixtureVault(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../../testdata/fixtures/vault")
	require.NoError(t, err)
	return abs
}

func openTempDB(t *testing.T) *store.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "graph.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func fixtureConfig() config.Config {
	c := config.Default()
	// The fixture vault is the thing we point at; ignore globs that would
	// strip .obsidian/ and attachments/ when they live under it.
	c.IgnoreGlobs = []string{".obsidian/**", "attachments/**"}
	return c
}

func TestBuild_FixtureVault_NodeCounts(t *testing.T) {
	db := openTempDB(t)

	res, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)

	// 6 markdown files outside .obsidian/ and attachments/.
	assert.Equal(t, 6, res.NotesIndexed)
	assert.Equal(t, 0, res.StubsCreated, "every wikilink target exists in the fixture vault")
	assert.Equal(t, 0, res.AmbiguousCount, "fixture filenames are unique")

	nodes, err := db.CountNodesByType()
	require.NoError(t, err)
	assert.Equal(t, 6, nodes[graph.NodeNote])
	// Tags across fixture: project, flagship, idea, concept, research.
	assert.Equal(t, 5, nodes[graph.NodeTag])
	// Folders: Projects, Concepts, Daily. Root-level files don't get folders.
	assert.Equal(t, 3, nodes[graph.NodeFolder])
}

func TestBuild_FixtureVault_EdgeCounts(t *testing.T) {
	db := openTempDB(t)
	_, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)

	edges, err := db.CountEdgesByType()
	require.NoError(t, err)

	// Wikilinks (plain): Alpha→Beta, Alpha→Widget, Beta→Alpha(embed),
	// Beta→Widget, Widget→Alpha(callout), Daily→Alpha, no-title→Alpha = 7
	assert.Equal(t, 7, edges[graph.EdgeLinksTo])

	// Section-linked wikilinks: Alpha→Beta#Protocol, Alpha→Widget#^intro,
	// Beta→Alpha#Vision, Widget→Alpha#^intro = 4
	assert.Equal(t, 4, edges[graph.EdgeSectionLinksTo])

	// Tags: Alpha(2) + Beta(2) + Widget(2) + Daily(1) + no-title(0) + orphan(0) = 7
	assert.Equal(t, 7, edges[graph.EdgeTaggedWith])

	// Folders: 4 notes under subfolders × 1 contained_in each
	assert.Equal(t, 4, edges[graph.EdgeContainedIn])
}

func TestBuild_EmbedEdgeCarriesContext(t *testing.T) {
	db := openTempDB(t)
	_, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)

	var count int
	err = db.SQL().QueryRow(`
		SELECT COUNT(*) FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE src.path = ? AND tgt.path = ? AND e.context LIKE '%embed%'`,
		"Projects/Beta.md", "Projects/Alpha.md",
	).Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "the ![[Alpha]] embed edge must tag context with 'embed'")
}

func TestBuild_SectionAnchorIsSectionLinksTo(t *testing.T) {
	db := openTempDB(t)
	_, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)

	var edgeType, sectionPath string
	err = db.SQL().QueryRow(`
		SELECT e.type, e.section_path FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE src.path = ? AND tgt.path = ? AND e.type = ?
		LIMIT 1`,
		"Projects/Alpha.md", "Projects/Beta.md", string(graph.EdgeSectionLinksTo),
	).Scan(&edgeType, &sectionPath)
	require.NoError(t, err)
	assert.Equal(t, string(graph.EdgeSectionLinksTo), edgeType)
	assert.Equal(t, "Implementation", sectionPath, "InSection should be 'Implementation'")
}

func TestBuild_Idempotent(t *testing.T) {
	db := openTempDB(t)

	first, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)
	require.Equal(t, 6, first.NotesIndexed)

	// Second run: no file mtime has changed, all must be skipped.
	second, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)
	assert.Equal(t, 0, second.NotesIndexed, "unchanged files must not be reindexed")
	assert.Equal(t, 6, second.Skipped)
	assert.Equal(t, 0, second.EdgesInserted)

	// Edge counts must still be correct — second run didn't delete-and-reinsert.
	edges, err := db.CountEdgesByType()
	require.NoError(t, err)
	total := edges[graph.EdgeLinksTo] + edges[graph.EdgeSectionLinksTo] + edges[graph.EdgeTaggedWith] + edges[graph.EdgeContainedIn]
	assert.Equal(t, 7+4+7+4, total)
}

func TestBuild_OrphanHasNoOutgoingEdges(t *testing.T) {
	db := openTempDB(t)
	_, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)

	var count int
	err = db.SQL().QueryRow(`
		SELECT COUNT(*) FROM edges e
		JOIN nodes src ON src.id = e.source_id
		WHERE src.path = ?`,
		"orphan.md",
	).Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, 0, count)
}

func TestBuild_IgnoreGlobsSkipObsidianAndAttachments(t *testing.T) {
	db := openTempDB(t)
	_, err := Build(fixtureVault(t), db, fixtureConfig())
	require.NoError(t, err)

	// .obsidian/app.json and attachments/diagram.png exist in the fixture —
	// neither should produce a node.
	var hits int
	err = db.SQL().QueryRow(
		`SELECT COUNT(*) FROM nodes WHERE path LIKE '%.obsidian%' OR path LIKE 'attachments/%'`,
	).Scan(&hits)
	require.NoError(t, err)
	assert.Equal(t, 0, hits)
}

func TestShouldIgnore(t *testing.T) {
	globs := []string{".obsidian/**", "attachments/**", "5-Archive/**"}
	cases := []struct {
		path string
		want bool
	}{
		{".obsidian/app.json", true},
		{".obsidian/plugins/foo/main.js", true},
		{"attachments/diagram.png", true},
		{"5-Archive/2-Projects/old/README.md", true},
		{"Projects/Alpha.md", false},
		{".obsidian", true}, // bare dir must match so filepath.WalkDir can SkipDir
		{"attachments-sibling/file.md", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			assert.Equal(t, tc.want, shouldIgnore(tc.path, globs))
		})
	}
}

func TestResolveWikilink_Disambiguation(t *testing.T) {
	idx := buildStemIndex([]string{
		"Projects/Alpha.md",
		"Concepts/Alpha.md",
		"Projects/Beta.md",
	})

	// Unique stem → matched regardless of source.
	got := idx.resolveWikilink(parserWL("Beta", false), "")
	assert.Equal(t, graph.StatusMatched, got.Status)
	assert.Equal(t, "Projects/Beta.md", got.ResolvedPath)

	// Ambiguous stem without slash and without source context → ambiguous.
	got = idx.resolveWikilink(parserWL("Alpha", false), "")
	assert.Equal(t, graph.StatusAmbiguous, got.Status)
	assert.Len(t, got.Candidates, 2)

	// Ambiguous stem with disambiguating prefix → matched.
	got = idx.resolveWikilink(parserWL("Projects/Alpha", false), "")
	assert.Equal(t, graph.StatusMatched, got.Status)
	assert.Equal(t, "Projects/Alpha.md", got.ResolvedPath)

	// Ambiguous stem + source in one of the candidate directories → prefer
	// the same-directory candidate.
	got = idx.resolveWikilink(parserWL("Alpha", false), "Concepts/otherfile.md")
	assert.Equal(t, graph.StatusMatched, got.Status)
	assert.Equal(t, "Concepts/Alpha.md", got.ResolvedPath)

	// Same setup but source in an unrelated directory → still ambiguous.
	got = idx.resolveWikilink(parserWL("Alpha", false), "4-Resources/unrelated.md")
	assert.Equal(t, graph.StatusAmbiguous, got.Status)

	// Unknown → stub.
	got = idx.resolveWikilink(parserWL("DoesNotExist", false), "")
	assert.Equal(t, graph.StatusStub, got.Status)

	// Escaped-dot wikilink (user wrote `[[foo\.md]]`) → normalized and matched.
	gotEscaped := idx.resolveWikilink(parserWL(`Projects/Beta\.md`, false), "")
	assert.Equal(t, graph.StatusMatched, gotEscaped.Status)
	assert.Equal(t, "Projects/Beta.md", gotEscaped.ResolvedPath)
}
