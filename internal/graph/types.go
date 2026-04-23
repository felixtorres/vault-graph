// Package graph defines the node and edge model for vault-graph.
// See PRD §4.2 for rationale.
package graph

import "time"

// NodeType classifies a graph vertex.
type NodeType string

const (
	NodeNote    NodeType = "note"
	NodeSection NodeType = "section"
	NodeTag     NodeType = "tag"
	NodeFolder  NodeType = "folder"
)

// EdgeType classifies a graph edge.
type EdgeType string

const (
	EdgeLinksTo        EdgeType = "links_to"
	EdgeTaggedWith     EdgeType = "tagged_with"
	EdgeChildOf        EdgeType = "child_of"
	EdgeContainedIn    EdgeType = "contained_in"
	EdgeSectionLinksTo EdgeType = "section_links_to"
	EdgeSibling        EdgeType = "sibling"
)

// Node represents a vertex in the graph.
type Node struct {
	ID          int64
	Type        NodeType
	Path        string // vault-relative path, or tag name for tag nodes
	Title       string
	Summary     string // populated by internal/summary (PRD §4.2.1 ladder)
	Body        string // full content; source for FTS5 and optional embeddings
	WordCount   int
	ModifiedAt  time.Time
	ContentHash string
	Frontmatter map[string]any
}

// Edge represents a directed edge between two nodes.
type Edge struct {
	ID          int64
	SourceID    int64
	TargetID    int64
	Type        EdgeType
	Context     string // surrounding text for a link, if applicable
	SectionPath string // heading path of the enclosing section in the source note
}
