package parser

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixtureRoot resolves the path to the shared fixture vault from the
// test's working directory (which is the package dir during go test).
func fixtureRoot(t *testing.T) string {
	t.Helper()
	// internal/parser → ../../testdata/fixtures/vault
	abs, err := filepath.Abs("../../testdata/fixtures/vault")
	require.NoError(t, err)
	return abs
}

func parseFixture(t *testing.T, rel string) *ParseResult {
	t.Helper()
	path := filepath.Join(fixtureRoot(t), rel)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	res, err := Parse(content, path)
	require.NoError(t, err)
	return res
}

func TestFrontmatterExtraction(t *testing.T) {
	res := parseFixture(t, "Projects/Alpha.md")
	assert.Equal(t, "project", res.Frontmatter["type"])
	assert.Equal(t, "active", res.Frontmatter["status"])
	assert.Equal(t, "Alpha is the flagship project, built on Widget theory.", res.Frontmatter["description"])
}

func TestTitleLadder(t *testing.T) {
	t.Run("frontmatter description does not become title", func(t *testing.T) {
		// Alpha has no frontmatter.title — should fall to first H1 "Alpha".
		res := parseFixture(t, "Projects/Alpha.md")
		assert.Equal(t, "Alpha", res.Title)
	})
	t.Run("falls back to filename when no H1 and no title frontmatter", func(t *testing.T) {
		res := parseFixture(t, "no-title.md")
		assert.Equal(t, "no-title", res.Title)
	})
}

func TestHeadingExtraction(t *testing.T) {
	res := parseFixture(t, "Projects/Alpha.md")
	require.Len(t, res.Headings, 3)
	assert.Equal(t, 1, res.Headings[0].Level)
	assert.Equal(t, "Alpha", res.Headings[0].Text)
	assert.Equal(t, 2, res.Headings[1].Level)
	assert.Equal(t, "Vision", res.Headings[1].Text)
	assert.Equal(t, "Implementation", res.Headings[2].Text)
}

func TestWikilinkExtraction(t *testing.T) {
	res := parseFixture(t, "Projects/Alpha.md")

	// Expected wikilinks (in order):
	//   [[Beta]]             in "Vision"
	//   [[Widget]]           in "Vision"
	//   [[Beta#Protocol]]    in "Implementation"
	//   [[Widget#^intro]]    in "Implementation"
	//
	// The fenced code block's [[should-not-be-extracted]] must NOT appear.
	require.Len(t, res.Wikilinks, 4, "expected 4 wikilinks; any extras mean code-block exclusion is broken")

	assert.Equal(t, "Beta", res.Wikilinks[0].RawTarget)
	assert.False(t, res.Wikilinks[0].IsEmbed)
	assert.Equal(t, "Vision", res.Wikilinks[0].InSection)

	assert.Equal(t, "Widget", res.Wikilinks[1].RawTarget)

	assert.Equal(t, "Beta", res.Wikilinks[2].RawTarget)
	assert.Equal(t, "Protocol", res.Wikilinks[2].HeadingAnchor)
	assert.Equal(t, "Implementation", res.Wikilinks[2].InSection)

	assert.Equal(t, "Widget", res.Wikilinks[3].RawTarget)
	assert.Equal(t, "intro", res.Wikilinks[3].BlockID)
	assert.Empty(t, res.Wikilinks[3].HeadingAnchor)
}

func TestEmbedWikilink(t *testing.T) {
	res := parseFixture(t, "Projects/Beta.md")

	// Beta contains:
	//   ![[Alpha]]            — embed, no section yet (still in H1 Beta)
	//   [[Alpha#Vision]]      — in "Protocol" section
	//   [[Widget]]            — in "Protocol" section
	require.Len(t, res.Wikilinks, 3)

	assert.Equal(t, "Alpha", res.Wikilinks[0].RawTarget)
	assert.True(t, res.Wikilinks[0].IsEmbed)

	assert.Equal(t, "Alpha", res.Wikilinks[1].RawTarget)
	assert.Equal(t, "Vision", res.Wikilinks[1].HeadingAnchor)
	assert.False(t, res.Wikilinks[1].IsEmbed)
}

func TestWikilinkWithAlias(t *testing.T) {
	// Craft a synthetic markdown blob inline — keeps fixture vault small.
	src := []byte(`# Test

See [[Alpha|the flagship]].
`)
	res, err := Parse(src, "test.md")
	require.NoError(t, err)
	require.Len(t, res.Wikilinks, 1)
	assert.Equal(t, "Alpha", res.Wikilinks[0].RawTarget)
	assert.Equal(t, "the flagship", res.Wikilinks[0].Alias)
}

func TestTagExtraction_Inline(t *testing.T) {
	res := parseFixture(t, "Projects/Alpha.md")

	// Frontmatter: [project, flagship]
	// Inline:      #flagship  (duplicate — must dedupe)
	// Expect: project, flagship — two entries, case preserved, no duplicates.
	assert.ElementsMatch(t, []string{"project", "flagship"}, res.Tags)
}

func TestTagExtraction_DailyNoteMixed(t *testing.T) {
	res := parseFixture(t, "Daily/2026-04-22.md")

	// Frontmatter has no tags; inline has #idea.
	// Also "\[\[not-a-link\]\]" and "<!-- [[also-not-a-link]] -->"
	// must NOT produce wikilinks.
	assert.Contains(t, res.Tags, "idea")
	assert.Len(t, res.Wikilinks, 1, "only [[Alpha]] should count; escaped brackets and HTML comments are excluded")
	assert.Equal(t, "Alpha", res.Wikilinks[0].RawTarget)
}

func TestTagRejectsInWordHash(t *testing.T) {
	src := []byte(`A url like http://foo.com#anchor must not produce a tag.
But #realtag is valid.
`)
	res, err := Parse(src, "test.md")
	require.NoError(t, err)
	assert.Equal(t, []string{"realtag"}, res.Tags)
}

func TestCodeBlockExclusion(t *testing.T) {
	src := []byte("# T\n\nInline ``code with [[link]] inside`` must be ignored.\n\n" +
		"```\n[[fenced-link]]\n#fenced-tag\n```\n\nReal [[link]] and #realtag outside.\n")
	res, err := Parse(src, "test.md")
	require.NoError(t, err)

	var targets []string
	for _, w := range res.Wikilinks {
		targets = append(targets, w.RawTarget)
	}
	assert.Equal(t, []string{"link"}, targets, "only the outside [[link]] should be extracted")
	assert.Equal(t, []string{"realtag"}, res.Tags)
}

func TestOrphanHasNoLinks(t *testing.T) {
	res := parseFixture(t, "orphan.md")
	assert.Empty(t, res.Wikilinks)
}

func TestSectionBreadcrumb(t *testing.T) {
	src := []byte(`# Top

## Level 2

### Level 3

[[Target]] lives under Top > Level 2 > Level 3.
`)
	res, err := Parse(src, "test.md")
	require.NoError(t, err)
	require.Len(t, res.Wikilinks, 1)
	// H1 ("Top") is the doc title and is excluded from the breadcrumb.
	assert.Equal(t, "Level 2 > Level 3", res.Wikilinks[0].InSection)
}

func TestWordCount(t *testing.T) {
	res := parseFixture(t, "orphan.md")
	assert.Greater(t, res.WordCount, 10)
	assert.Less(t, res.WordCount, 100)
}

func TestLineNumbers(t *testing.T) {
	// 1: # T
	// 2: (blank)
	// 3: Intro paragraph.
	// 4: (blank)
	// 5: ## Section
	// 6: (blank)
	// 7: See [[Alpha]] and tag #foo.
	src := []byte("# T\n\nIntro paragraph.\n\n## Section\n\nSee [[Alpha]] and tag #foo.\n")
	res, err := Parse(src, "test.md")
	require.NoError(t, err)

	require.Len(t, res.Headings, 2)
	assert.Equal(t, 1, res.Headings[0].Line, "H1 is on line 1")
	assert.Equal(t, 5, res.Headings[1].Line, "H2 is on line 5")

	require.Len(t, res.Wikilinks, 1)
	assert.Equal(t, 7, res.Wikilinks[0].LineNumber, "wikilink lives on line 7")
}
