package query

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/felixtorres/vault-graph/internal/store"
)

// ExportFormat selects the serialization used by Export.
type ExportFormat string

const (
	ExportDOT  ExportFormat = "dot"
	ExportJSON ExportFormat = "json"
)

// ExportOptions filters what gets written.
type ExportOptions struct {
	// Types restricts nodes to the given types. Empty means "all".
	// Edges are always filtered to those whose endpoints are both present
	// in the emitted node set.
	Types []graph.NodeType
}

// Export serializes the whole graph to w in the given format.
// JSON output is a {"nodes":[...],"edges":[...]} document; DOT output is a
// directed graph suitable for `dot -Tsvg`.
func Export(db *store.DB, format ExportFormat, opts ExportOptions, w io.Writer) error {
	nodes, err := db.AllNodes()
	if err != nil {
		return err
	}
	edges, err := db.AllEdges()
	if err != nil {
		return err
	}

	filteredNodes, keepID := filterNodes(nodes, opts.Types)
	filteredEdges := filterEdges(edges, keepID)

	switch format {
	case ExportJSON:
		return writeJSON(w, filteredNodes, filteredEdges)
	case ExportDOT:
		return writeDOT(w, filteredNodes, filteredEdges)
	default:
		return fmt.Errorf("unknown export format %q (want dot or json)", format)
	}
}

// filterNodes applies the type filter and returns the id-membership set so
// edge filtering can drop edges pointing at omitted nodes.
func filterNodes(nodes []graph.Node, types []graph.NodeType) ([]graph.Node, map[int64]bool) {
	keep := map[int64]bool{}
	if len(types) == 0 {
		for _, n := range nodes {
			keep[n.ID] = true
		}
		return nodes, keep
	}

	typeSet := map[graph.NodeType]bool{}
	for _, t := range types {
		typeSet[t] = true
	}

	out := make([]graph.Node, 0, len(nodes))
	for _, n := range nodes {
		if typeSet[n.Type] {
			out = append(out, n)
			keep[n.ID] = true
		}
	}
	return out, keep
}

func filterEdges(edges []graph.Edge, keepID map[int64]bool) []graph.Edge {
	out := make([]graph.Edge, 0, len(edges))
	for _, e := range edges {
		if keepID[e.SourceID] && keepID[e.TargetID] {
			out = append(out, e)
		}
	}
	return out
}

// ============================================================
// JSON
// ============================================================

// ExportNode is the JSON wire shape. Body is omitted (see store.AllNodes);
// frontmatter is included when present.
type ExportNode struct {
	ID          int64          `json:"id"`
	Type        graph.NodeType `json:"type"`
	Path        string         `json:"path"`
	Title       string         `json:"title,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	WordCount   int            `json:"word_count,omitempty"`
	Frontmatter map[string]any `json:"frontmatter,omitempty"`
}

// ExportEdge is the JSON wire shape.
type ExportEdge struct {
	ID          int64          `json:"id"`
	SourceID    int64          `json:"source_id"`
	TargetID    int64          `json:"target_id"`
	Type        graph.EdgeType `json:"type"`
	SectionPath string         `json:"section_path,omitempty"`
}

// ExportDocument is the top-level JSON shape.
type ExportDocument struct {
	Nodes []ExportNode `json:"nodes"`
	Edges []ExportEdge `json:"edges"`
}

func writeJSON(w io.Writer, nodes []graph.Node, edges []graph.Edge) error {
	doc := ExportDocument{
		Nodes: make([]ExportNode, 0, len(nodes)),
		Edges: make([]ExportEdge, 0, len(edges)),
	}
	for _, n := range nodes {
		doc.Nodes = append(doc.Nodes, ExportNode{
			ID:          n.ID,
			Type:        n.Type,
			Path:        n.Path,
			Title:       n.Title,
			Summary:     n.Summary,
			WordCount:   n.WordCount,
			Frontmatter: n.Frontmatter,
		})
	}
	for _, e := range edges {
		doc.Edges = append(doc.Edges, ExportEdge{
			ID:          e.ID,
			SourceID:    e.SourceID,
			TargetID:    e.TargetID,
			Type:        e.Type,
			SectionPath: e.SectionPath,
		})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// ============================================================
// DOT (Graphviz)
// ============================================================

// nodeColor picks a fill color per node type for visual separation.
var nodeColor = map[graph.NodeType]string{
	graph.NodeNote:    "#e3f2fd",
	graph.NodeSection: "#f3e5f5",
	graph.NodeTag:     "#fff9c4",
	graph.NodeFolder:  "#e8f5e9",
}

func writeDOT(w io.Writer, nodes []graph.Node, edges []graph.Edge) error {
	bw := &writeErr{w: w}
	bw.WriteString("digraph vault {\n")
	bw.WriteString("  rankdir=LR;\n")
	bw.WriteString("  node [shape=box, style=\"rounded,filled\", fontname=\"Helvetica\"];\n")
	bw.WriteString("  edge [fontname=\"Helvetica\", fontsize=10];\n\n")

	for _, n := range nodes {
		label := n.Title
		if label == "" {
			label = n.Path
		}
		color := nodeColor[n.Type]
		if color == "" {
			color = "#ffffff"
		}
		fmt.Fprintf(bw, "  n%d [label=%s, fillcolor=%q, tooltip=%s];\n",
			n.ID, dotQuote(label), color, dotQuote(n.Path))
	}

	if len(edges) > 0 {
		bw.WriteString("\n")
	}
	for _, e := range edges {
		fmt.Fprintf(bw, "  n%d -> n%d [label=%s];\n",
			e.SourceID, e.TargetID, dotQuote(string(e.Type)))
	}

	bw.WriteString("}\n")
	return bw.err
}

// dotQuote wraps s in double quotes with backslash-escaping for the two
// characters DOT treats as special inside a quoted string: backslash and
// double quote. Newlines become `\n` so single-line labels stay single-line.
func dotQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// writeErr adapts an io.Writer to sticky-error semantics so the DOT builder
// can stream without error-checking every Fprintf.
type writeErr struct {
	w   io.Writer
	err error
}

func (w *writeErr) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.w.Write(p)
	if err != nil {
		w.err = err
	}
	return n, err
}

func (w *writeErr) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}
