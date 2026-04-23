// Package parser extracts structural tokens from Obsidian-flavored markdown.
// See PRD §4.1 for the scope of extracted tokens.
package parser

import "fmt"

// ParseResult is what parsing a single file produces.
type ParseResult struct {
	Frontmatter map[string]any
	Title       string
	Headings    []Heading
	Wikilinks   []Wikilink
	Tags        []string
	Body        string
	WordCount   int
}

// Heading is an H1–H6 occurrence.
type Heading struct {
	Level int
	Text  string
	Line  int
}

// Wikilink is a [[target]], [[target|alias]], ![[target]], [[target#heading]],
// or [[target#^block]] reference.
type Wikilink struct {
	RawTarget  string // text between [[ and ]], including any #heading or #^block suffix
	Alias      string // text after | inside the brackets; empty if none
	IsEmbed    bool   // true for ![[…]] (transclusion)
	InSection  string // heading path of the enclosing section (e.g. "Vision > Goals")
	LineNumber int
}

// Parse reads markdown content and returns its extracted tokens.
//
// Implementation checklist (DEV_PLAN step 3):
//   - Frontmatter (YAML between --- at top of file)
//   - Headings H1–H6
//   - Wikilinks incl. embeds, aliases, heading anchors, block refs
//   - Tags (inline #tag + frontmatter tags: list)
//   - Code-block exclusion: wikilinks inside fenced ``` or ~~~ blocks MUST NOT count
//   - Case-insensitive wikilink target resolution (deferred to builder, but parser records raw)
func Parse(content []byte, path string) (*ParseResult, error) {
	return nil, fmt.Errorf("parser.Parse not yet implemented — see DEV_PLAN step 3")
}
