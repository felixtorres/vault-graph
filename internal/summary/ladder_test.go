package summary

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLayer1_Frontmatter(t *testing.T) {
	fm := map[string]any{"description": "The authored description."}
	body := "# Irrelevant\n\nSome body paragraph."
	got := Extract(fm, body, "Irrelevant", DefaultMaxChars)
	assert.Equal(t, "The authored description.", got)
}

func TestLayer1_BlankDescriptionFallsThrough(t *testing.T) {
	fm := map[string]any{"description": "   "}
	body := "# Title\n\nSecond layer: body para."
	got := Extract(fm, body, "Title", DefaultMaxChars)
	assert.Equal(t, "Second layer: body para.", got)
}

func TestLayer2_TLDR(t *testing.T) {
	body := `# Heading

Some intro that should NOT be the summary.

## TL;DR

This is the TL;DR summary.

## Other

Other content.`
	got := Extract(nil, body, "Heading", DefaultMaxChars)
	assert.Equal(t, "This is the TL;DR summary.", got)
}

func TestLayer2_TLDRTrailingColon(t *testing.T) {
	body := "# X\n\n## TL;DR:\n\nWith a trailing colon.\n"
	got := Extract(nil, body, "X", DefaultMaxChars)
	assert.Equal(t, "With a trailing colon.", got)
}

func TestLayer3_FirstParagraphAfterH1(t *testing.T) {
	body := "# Title\n\nThe first paragraph after the H1. Second sentence.\n\nSecond paragraph."
	got := Extract(nil, body, "Title", DefaultMaxChars)
	assert.Equal(t, "The first paragraph after the H1. Second sentence.", got)
}

func TestLayer3_NoH1_FallsBackToBodyStart(t *testing.T) {
	body := "Just a naked paragraph. No H1.\n"
	got := Extract(nil, body, "fallback-title", DefaultMaxChars)
	assert.Equal(t, "Just a naked paragraph. No H1.", got)
}

func TestLayer4_TitleFallback(t *testing.T) {
	body := "---\ntype: stub\n---\n"
	got := Extract(map[string]any{"type": "stub"}, body, "MyTitle", DefaultMaxChars)
	assert.Equal(t, "MyTitle", got)
}

func TestLadder_FallThroughOrder(t *testing.T) {
	body := "# H\n\n## TL;DR\n\nTLDR wins over paragraph.\n\nLater paragraph."
	fm := map[string]any{"description": "FM wins over everything."}
	// All layers populated — layer 1 should win.
	assert.Equal(t, "FM wins over everything.", Extract(fm, body, "H", DefaultMaxChars))
	// Remove frontmatter — layer 2 should win.
	assert.Equal(t, "TLDR wins over paragraph.", Extract(nil, body, "H", DefaultMaxChars))
}

func TestTruncateOnSentence_PrefersBoundary(t *testing.T) {
	body := "# T\n\nShort one. " + strings.Repeat("long filler text ", 50)
	got := Extract(nil, body, "T", 60)
	// Must cut at the first sentence boundary ("Short one.") within the cap.
	assert.True(t, strings.HasSuffix(got, "."))
	assert.LessOrEqual(t, len(got), 60)
}

func TestTruncateOnSentence_HardCutWithEllipsis(t *testing.T) {
	body := "# T\n\n" + strings.Repeat("no-stop ", 40)
	got := Extract(nil, body, "T", 40)
	assert.True(t, strings.HasSuffix(got, "…"), "expected ellipsis when no sentence boundary within back half")
}

func TestFrontmatterStripped(t *testing.T) {
	body := "---\ntype: note\ndescription: Should not become summary via layer 1 here.\n---\n\n# H\n\nFirst para after H1.\n"
	got := Extract(nil, body, "H", DefaultMaxChars)
	// Caller passes nil frontmatter, so the YAML block in body must be
	// stripped before scanning for H1/paragraph.
	assert.Equal(t, "First para after H1.", got)
}
