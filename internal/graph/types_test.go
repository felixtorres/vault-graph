package graph

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNodeTypeValues(t *testing.T) {
	assert.Equal(t, "note", string(NodeNote))
	assert.Equal(t, "section", string(NodeSection))
	assert.Equal(t, "tag", string(NodeTag))
	assert.Equal(t, "folder", string(NodeFolder))
}

func TestEdgeTypeValues(t *testing.T) {
	assert.Equal(t, "links_to", string(EdgeLinksTo))
	assert.Equal(t, "tagged_with", string(EdgeTaggedWith))
	assert.Equal(t, "child_of", string(EdgeChildOf))
	assert.Equal(t, "contained_in", string(EdgeContainedIn))
	assert.Equal(t, "section_links_to", string(EdgeSectionLinksTo))
	assert.Equal(t, "sibling", string(EdgeSibling))
}

func TestResolveStatusValues(t *testing.T) {
	assert.Equal(t, "matched", string(StatusMatched))
	assert.Equal(t, "stub", string(StatusStub))
	assert.Equal(t, "ambiguous", string(StatusAmbiguous))
}

func TestResolveResultEdgeType(t *testing.T) {
	tests := []struct {
		name string
		in   ResolveResult
		want EdgeType
	}{
		{
			name: "plain link is links_to",
			in:   ResolveResult{Status: StatusMatched, RawTarget: "Alpha"},
			want: EdgeLinksTo,
		},
		{
			name: "heading anchor upgrades to section_links_to",
			in:   ResolveResult{Status: StatusMatched, RawTarget: "Alpha", HeadingAnchor: "Vision"},
			want: EdgeSectionLinksTo,
		},
		{
			name: "block ref upgrades to section_links_to",
			in:   ResolveResult{Status: StatusMatched, RawTarget: "Alpha", BlockID: "intro"},
			want: EdgeSectionLinksTo,
		},
		{
			name: "embed without anchor stays links_to",
			in:   ResolveResult{Status: StatusMatched, RawTarget: "Alpha", IsEmbed: true},
			want: EdgeLinksTo,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.in.EdgeType())
		})
	}
}
