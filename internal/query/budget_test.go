package query

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTrim_NoopWhenUnderBudget(t *testing.T) {
	res := &ContextResult{
		Center: NodeBrief{Path: "a.md", Title: "A", Summary: "short"},
		Nodes: []NodeBrief{
			{Path: "a.md", Title: "A", Summary: "short"},
			{Path: "b.md", Title: "B", Summary: "also short"},
		},
	}
	trimContextToBudget(res, 10_000) // far above actual size
	assert.Equal(t, "short", res.Nodes[0].Summary)
	assert.Equal(t, "also short", res.Nodes[1].Summary)
}

func TestTrim_ShortensSummariesFirst(t *testing.T) {
	longSummary := strings.Repeat("A very long summary sentence. ", 30) // ~900 bytes
	res := &ContextResult{
		Center: NodeBrief{Path: "center.md", Title: "C", Summary: "keep center summary intact."},
		Nodes: []NodeBrief{
			{Path: "center.md", Title: "C", Summary: "keep center summary intact."},
			{Path: "a.md", Title: "A", Summary: longSummary},
			{Path: "b.md", Title: "B", Summary: longSummary},
		},
	}
	// Budget: tight enough to force summary truncation but not to drop nodes.
	// 3 nodes × (path + title + trimmed summary ~200 chars) ≈ 800 bytes ≈ 200 tokens.
	trimContextToBudget(res, 250)

	assert.Equal(t, "keep center summary intact.", res.Nodes[0].Summary, "center's summary must survive")
	// Non-center summaries should be shorter than the original.
	assert.Less(t, len(res.Nodes[1].Summary), len(longSummary))
	assert.Less(t, len(res.Nodes[2].Summary), len(longSummary))
	assert.Len(t, res.Nodes, 3, "no nodes should be dropped at this budget")
}

func TestTrim_DropsNodesWhenSummaryDropIsntEnough(t *testing.T) {
	longSummary := strings.Repeat("filler ", 50)
	nodes := make([]NodeBrief, 20)
	for i := range nodes {
		nodes[i] = NodeBrief{
			Path:    "n" + string(rune('0'+i%10)) + ".md",
			Title:   "N",
			Summary: longSummary,
		}
	}
	nodes[0] = NodeBrief{Path: "center.md", Title: "C", Summary: "stay"}
	res := &ContextResult{
		Center: NodeBrief{Path: "center.md", Title: "C", Summary: "stay"},
		Nodes:  nodes,
	}

	trimContextToBudget(res, 50) // tiny — forces node drops

	// Center must still be present.
	var centerFound bool
	for _, n := range res.Nodes {
		if n.Path == "center.md" {
			centerFound = true
			break
		}
	}
	assert.True(t, centerFound, "center must survive even at aggressive trim")
	assert.Less(t, len(res.Nodes), 20, "some nodes must be dropped")

	// Budget should be roughly honored.
	b, _ := json.Marshal(res)
	assert.LessOrEqual(t, len(b)/charsPerToken, 60, "within +20% of budget is acceptable overshoot")
}

func TestTrim_DropsEdgesThatReferenceDroppedNodes(t *testing.T) {
	res := &ContextResult{
		Center: NodeBrief{Path: "a.md", Title: "A"},
		Nodes: []NodeBrief{
			{Path: "a.md", Title: "A", Summary: strings.Repeat("x", 500)},
			{Path: "b.md", Title: "B", Summary: strings.Repeat("y", 500)},
			{Path: "c.md", Title: "C", Summary: strings.Repeat("z", 500)},
		},
		Edges: []EdgeBrief{
			{FromPath: "a.md", ToPath: "b.md", Type: "links_to"},
			{FromPath: "a.md", ToPath: "c.md", Type: "links_to"},
			{FromPath: "b.md", ToPath: "c.md", Type: "links_to"},
		},
	}

	trimContextToBudget(res, 20) // will drop b and c

	keep := map[string]bool{}
	for _, n := range res.Nodes {
		keep[n.Path] = true
	}
	for _, e := range res.Edges {
		assert.True(t, keep[e.FromPath], "edge refers to dropped node %s", e.FromPath)
		assert.True(t, keep[e.ToPath], "edge refers to dropped node %s", e.ToPath)
	}
}

func TestTruncateSummary_SentenceBoundary(t *testing.T) {
	got := truncateSummary("First sentence. Second sentence filler.", 20)
	assert.True(t, strings.HasSuffix(got, "."))
	assert.LessOrEqual(t, len(got), 20)
}

func TestTruncateSummary_EllipsisFallback(t *testing.T) {
	// No sentence boundary in the window → hard cut with ellipsis.
	got := truncateSummary(strings.Repeat("no_boundary ", 20), 30)
	assert.True(t, strings.HasSuffix(got, "…"))
	assert.LessOrEqual(t, len(got), 30)
}
