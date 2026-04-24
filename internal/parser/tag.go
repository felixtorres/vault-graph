package parser

import (
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	gmtext "github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// tagNode is the AST node for a single `#tag` occurrence.
type tagNode struct {
	ast.BaseInline
	name       string
	byteOffset int
}

var kindTag = ast.NewNodeKind("Tag")

func (n *tagNode) Kind() ast.NodeKind { return kindTag }

func (n *tagNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Name": n.name}, nil)
}

// tagParser is the inline parser for `#tag`.
//
// A tag is `#` followed by an alpha character, then alphanumerics, `_`, `-`,
// or `/`. The `#` must not be preceded by a word character, so `foo#bar`
// does not register as a tag.
type tagParser struct{}

func (p *tagParser) Trigger() []byte { return []byte{'#'} }

func (p *tagParser) Parse(_ ast.Node, block gmtext.Reader, _ parser.Context) ast.Node {
	line, segment := block.PeekLine()
	if len(line) < 2 || line[0] != '#' {
		return nil
	}

	source := block.Source()
	if segment.Start > 0 {
		prev := source[segment.Start-1]
		if isWordChar(prev) {
			return nil
		}
	}

	if !isAlpha(line[1]) {
		return nil
	}

	end := 2
	for end < len(line) && isTagChar(line[end]) {
		end++
	}
	name := string(line[1:end])
	absOffset := segment.Start
	block.Advance(end)
	return &tagNode{name: name, byteOffset: absOffset}
}

func isAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isWordChar(b byte) bool { return isAlpha(b) || isDigit(b) || b == '_' }

func isTagChar(b byte) bool { return isWordChar(b) || b == '-' || b == '/' }

// TagExtension registers the inline parser for `#tag`.
type TagExtension struct{}

func (e *TagExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithInlineParsers(util.Prioritized(&tagParser{}, 60)),
	)
}
