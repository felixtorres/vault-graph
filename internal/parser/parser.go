// Package parser extracts structural tokens from Obsidian-flavored markdown.
// See PRD §4.1 for the scope of extracted tokens.
package parser

import (
	"path/filepath"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	meta "github.com/yuin/goldmark-meta"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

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

// Wikilink is a `[[target]]`, `[[target|alias]]`, `![[target]]`,
// `[[target#heading]]`, or `[[target#^block]]` reference.
type Wikilink struct {
	RawTarget     string // target stem, excluding #heading / #^block suffix and any |alias
	Alias         string // text after |; empty if none
	IsEmbed       bool   // true for ![[…]] (transclusion)
	HeadingAnchor string // text after #, excluding #^; empty if none
	BlockID       string // text after #^; empty if none
	InSection     string // heading path of the enclosing section (e.g. "Vision > Goals")
	LineNumber    int
}

// newMarkdown returns a goldmark instance with our Obsidian extensions wired in.
func newMarkdown() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(
			meta.Meta,
			&WikilinkExtension{},
			&TagExtension{},
		),
	)
}

// Parse reads markdown content and returns its extracted tokens.
func Parse(content []byte, path string) (*ParseResult, error) {
	md := newMarkdown()
	reader := text.NewReader(content)
	pc := parser.NewContext()
	root := md.Parser().Parse(reader, parser.WithContext(pc))

	result := &ParseResult{
		Frontmatter: meta.Get(pc),
		Body:        string(content),
		WordCount:   len(strings.Fields(string(content))),
	}
	lineStarts := computeLineStarts(content)

	// Track the current heading breadcrumb while walking. AST order is
	// document order, so whatever heading was last seen is the enclosing
	// section for any subsequent inline node until another heading appears.
	var breadcrumb []string

	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.Heading:
			text := strings.TrimSpace(string(node.Text(content)))
			// Breadcrumb tracks H2+ sections; H1 is treated as the document
			// title (available via ParseResult.Title) and resets the path.
			if node.Level == 1 {
				breadcrumb = breadcrumb[:0]
			} else {
				target := node.Level - 2
				if target < len(breadcrumb) {
					breadcrumb = breadcrumb[:target]
				} else {
					for len(breadcrumb) < target {
						breadcrumb = append(breadcrumb, "")
					}
				}
				breadcrumb = append(breadcrumb, text)
			}
			line := 0
			if lines := node.Lines(); lines != nil && lines.Len() > 0 {
				line = lineOfOffset(lineStarts, lines.At(0).Start)
			}
			result.Headings = append(result.Headings, Heading{
				Level: node.Level,
				Text:  text,
				Line:  line,
			})
		case *wikilinkNode:
			result.Wikilinks = append(result.Wikilinks, Wikilink{
				RawTarget:     node.rawTarget,
				Alias:         node.alias,
				IsEmbed:       node.isEmbed,
				HeadingAnchor: node.headingAnchor,
				BlockID:       node.blockID,
				InSection:     strings.Join(breadcrumb, " > "),
				LineNumber:    lineOfOffset(lineStarts, node.byteOffset),
			})
		case *tagNode:
			result.Tags = appendUnique(result.Tags, node.name)
		}
		return ast.WalkContinue, nil
	})

	result.Tags = mergeFrontmatterTags(result.Tags, result.Frontmatter)
	result.Title = resolveTitle(result.Frontmatter, result.Headings, path)

	return result, nil
}

// resolveTitle applies the title ladder:
// frontmatter.title → first H1 → filename stem.
func resolveTitle(frontmatter map[string]any, headings []Heading, path string) string {
	if v, ok := frontmatter["title"]; ok {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	for _, h := range headings {
		if h.Level == 1 && h.Text != "" {
			return h.Text
		}
	}
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// mergeFrontmatterTags folds frontmatter `tags:` into the inline-tag list.
// Accepts a list (`tags: [a, b]`) or a comma-separated string (`tags: "a, b"`).
// Case is preserved; deduping is case-insensitive by lowercasing.
func mergeFrontmatterTags(inline []string, frontmatter map[string]any) []string {
	raw, ok := frontmatter["tags"]
	if !ok {
		return inline
	}
	var fromFM []string
	switch v := raw.(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				fromFM = append(fromFM, s)
			}
		}
	case []string:
		fromFM = v
	case string:
		for _, part := range strings.Split(v, ",") {
			if s := strings.TrimSpace(part); s != "" {
				fromFM = append(fromFM, s)
			}
		}
	}
	out := inline
	for _, t := range fromFM {
		out = appendUnique(out, t)
	}
	return out
}

// computeLineStarts precomputes the byte offset of each line's first byte.
// lineStarts[0] == 0; lineStarts[n] is the offset after the n-th newline.
// Call once per Parse and pass to lineOfOffset.
func computeLineStarts(content []byte) []int {
	starts := []int{0}
	for i, b := range content {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// lineOfOffset returns a 1-indexed line number for a byte offset, using a
// precomputed line-start slice from computeLineStarts. O(log n) via
// binary search.
func lineOfOffset(lineStarts []int, offset int) int {
	if offset < 0 || len(lineStarts) == 0 {
		return 0
	}
	lo, hi := 0, len(lineStarts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if lineStarts[mid] <= offset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo + 1
}

// appendUnique appends s to list if no existing entry matches s
// case-insensitively. Preserves the first-seen casing.
func appendUnique(list []string, s string) []string {
	ls := strings.ToLower(s)
	for _, existing := range list {
		if strings.ToLower(existing) == ls {
			return list
		}
	}
	return append(list, s)
}
