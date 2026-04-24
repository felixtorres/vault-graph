package parser

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	gmtext "github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// wikilinkNode is the AST node for `[[target]]` and `![[target]]` references.
//
// It is unexported because it is only used during parsing; the exported
// Wikilink DTO is produced when the AST is walked to assemble ParseResult.
type wikilinkNode struct {
	ast.BaseInline
	rawTarget     string
	alias         string
	isEmbed       bool
	headingAnchor string
	blockID       string
	byteOffset    int // absolute byte offset in source, for line-number lookup
}

var kindWikilink = ast.NewNodeKind("Wikilink")

func (n *wikilinkNode) Kind() ast.NodeKind { return kindWikilink }

func (n *wikilinkNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{
		"RawTarget":     n.rawTarget,
		"Alias":         n.alias,
		"IsEmbed":       fmt.Sprintf("%v", n.isEmbed),
		"HeadingAnchor": n.headingAnchor,
		"BlockID":       n.blockID,
	}, nil)
}

// wikilinkParser is the inline parser that recognizes `[[…]]` and `![[…]]`.
type wikilinkParser struct{}

func (p *wikilinkParser) Trigger() []byte { return []byte{'[', '!'} }

func (p *wikilinkParser) Parse(_ ast.Node, block gmtext.Reader, _ parser.Context) ast.Node {
	line, segment := block.PeekLine()

	isEmbed := false
	var offset int
	switch line[0] {
	case '!':
		if len(line) < 3 || line[1] != '[' || line[2] != '[' {
			return nil
		}
		isEmbed = true
		offset = 3
	case '[':
		if len(line) < 2 || line[1] != '[' {
			return nil
		}
		offset = 2
	default:
		return nil
	}

	// Find closing ]] on the same line.
	end := bytes.Index(line[offset:], []byte("]]"))
	if end == -1 {
		return nil
	}
	inner := string(line[offset : offset+end])

	// Split off alias on the first unescaped '|'.
	var target, alias string
	if i := strings.Index(inner, "|"); i >= 0 {
		target = inner[:i]
		alias = inner[i+1:]
	} else {
		target = inner
	}

	// Split off heading (#…) or block ref (#^…).
	var rawTarget, heading, blockID string
	if i := strings.Index(target, "#"); i >= 0 {
		rawTarget = target[:i]
		suffix := target[i+1:]
		if strings.HasPrefix(suffix, "^") {
			blockID = suffix[1:]
		} else {
			heading = suffix
		}
	} else {
		rawTarget = target
	}

	// An empty target (e.g. `[[]]` or `[[#heading]]`) is meaningless — skip.
	if rawTarget == "" {
		return nil
	}

	absOffset := segment.Start
	block.Advance(offset + end + 2)

	return &wikilinkNode{
		rawTarget:     rawTarget,
		alias:         alias,
		isEmbed:       isEmbed,
		headingAnchor: heading,
		blockID:       blockID,
		byteOffset:    absOffset,
	}
}

// WikilinkExtension registers the inline parser for [[…]] and ![[…]].
// Priority 50 ensures it runs before goldmark's link (100) and image (200)
// parsers, so `![[…]]` is not misread as a markdown image.
type WikilinkExtension struct{}

func (e *WikilinkExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithInlineParsers(util.Prioritized(&wikilinkParser{}, 50)),
	)
}
