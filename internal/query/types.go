// Package query provides read-only graph queries over a vault-graph DB.
// All functions return JSON-marshallable types for easy CLI and MCP reuse.
package query

// NodeBrief is a compact node representation suitable for inclusion in
// query results. `body` is intentionally excluded — callers can fetch
// full content via a follow-up read when needed.
type NodeBrief struct {
	ID      int64  `json:"id,omitempty"`
	Type    string `json:"type"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
}

// EdgeBrief is a compact edge representation.
type EdgeBrief struct {
	FromPath    string `json:"from"`
	ToPath      string `json:"to"`
	Type        string `json:"type"`
	Context     string `json:"context,omitempty"`
	SectionPath string `json:"section_path,omitempty"`
}

// Options controls how query functions behave.
type Options struct {
	Depth int // hops from center for Context
	Limit int // max result rows for Search / Backlinks / Related / Tags
}

// DefaultOptions returns sensible defaults.
func DefaultOptions() Options {
	return Options{Depth: 2, Limit: 50}
}

// BacklinkEntry is one entry in a backlinks listing.
type BacklinkEntry struct {
	Source      NodeBrief `json:"source"`
	EdgeType    string    `json:"edge_type"`
	SectionPath string    `json:"section_path,omitempty"`
	Context     string    `json:"context,omitempty"`
}

// RelatedEntry is one related note with why-it's-related.
type RelatedEntry struct {
	Node   NodeBrief `json:"node"`
	Reason string    `json:"reason"` // shared_tag | same_folder | transitive_link
	Score  float64   `json:"score"`
}

// TagEntry is one tag with its note count and (optionally) the notes using it.
type TagEntry struct {
	Name  string      `json:"name"`
	Count int         `json:"count"`
	Notes []NodeBrief `json:"notes,omitempty"`
}

// ContextResult is the subgraph returned by Context.
type ContextResult struct {
	Center NodeBrief   `json:"center"`
	Depth  int         `json:"depth"`
	Nodes  []NodeBrief `json:"nodes"`
	Edges  []EdgeBrief `json:"edges"`
}

// SearchResult is one FTS5 hit.
type SearchResult struct {
	Node    NodeBrief `json:"node"`
	Snippet string    `json:"snippet,omitempty"`
}
