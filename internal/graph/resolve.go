package graph

// ResolveStatus enumerates the outcomes of resolving a wikilink against the
// vault's stem index.
type ResolveStatus string

const (
	// StatusMatched means the wikilink resolved to exactly one existing note.
	StatusMatched ResolveStatus = "matched"
	// StatusStub means no existing note matched; the builder should insert a
	// stub node and still record the edge so dangling links are discoverable.
	StatusStub ResolveStatus = "stub"
	// StatusAmbiguous means multiple notes matched the wikilink stem. The
	// builder's policy decides whether to pick the first candidate, reject,
	// or mark the edge as ambiguous.
	StatusAmbiguous ResolveStatus = "ambiguous"
)

// ResolveResult is the outcome of resolving a single wikilink. The builder
// uses it to decide whether to insert a direct edge, a stub-target edge, or
// flag an ambiguous case.
//
// HeadingAnchor and BlockID are passed through from the source parser.Wikilink
// so the builder can upgrade a plain links_to edge to section_links_to when
// either is populated.
type ResolveResult struct {
	Status        ResolveStatus
	RawTarget     string   // the original [[text]] target stem (no # suffixes)
	ResolvedPath  string   // vault-relative path when Status == StatusMatched
	Candidates    []string // populated when Status == StatusAmbiguous
	HeadingAnchor string
	BlockID       string
	IsEmbed       bool
}

// EdgeType returns the EdgeType appropriate for this resolved link. Links
// with a heading anchor or block ID upgrade to EdgeSectionLinksTo; everything
// else is EdgeLinksTo.
func (r ResolveResult) EdgeType() EdgeType {
	if r.HeadingAnchor != "" || r.BlockID != "" {
		return EdgeSectionLinksTo
	}
	return EdgeLinksTo
}
