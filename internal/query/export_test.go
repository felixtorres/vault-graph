package query

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExport_JSON_FullGraph(t *testing.T) {
	db := indexed(t)

	var buf bytes.Buffer
	err := Export(db, ExportJSON, ExportOptions{}, &buf)
	require.NoError(t, err)

	var doc ExportDocument
	require.NoError(t, json.Unmarshal(buf.Bytes(), &doc))

	assert.NotEmpty(t, doc.Nodes, "fixture vault produces some nodes")
	assert.NotEmpty(t, doc.Edges, "fixture vault produces some edges")

	// Every edge references nodes present in the emitted set.
	ids := map[int64]bool{}
	for _, n := range doc.Nodes {
		ids[n.ID] = true
	}
	for _, e := range doc.Edges {
		assert.True(t, ids[e.SourceID], "edge %d source_id %d missing from nodes", e.ID, e.SourceID)
		assert.True(t, ids[e.TargetID], "edge %d target_id %d missing from nodes", e.ID, e.TargetID)
	}
}

func TestExport_JSON_TypeFilterDropsOrphanEdges(t *testing.T) {
	db := indexed(t)

	var buf bytes.Buffer
	err := Export(db, ExportJSON, ExportOptions{Types: []graph.NodeType{graph.NodeNote}}, &buf)
	require.NoError(t, err)

	var doc ExportDocument
	require.NoError(t, json.Unmarshal(buf.Bytes(), &doc))

	for _, n := range doc.Nodes {
		assert.Equal(t, graph.NodeNote, n.Type, "type filter should leave only notes")
	}
	// No edges into filtered-out tag/folder nodes should leak through.
	ids := map[int64]bool{}
	for _, n := range doc.Nodes {
		ids[n.ID] = true
	}
	for _, e := range doc.Edges {
		assert.True(t, ids[e.SourceID] && ids[e.TargetID],
			"edge %d pointed at filtered-out node", e.ID)
		// tagged_with / contained_in / child_of all terminate in non-note nodes
		// and must therefore be absent.
		assert.NotEqual(t, graph.EdgeTaggedWith, e.Type)
		assert.NotEqual(t, graph.EdgeContainedIn, e.Type)
		assert.NotEqual(t, graph.EdgeChildOf, e.Type)
	}
}

func TestExport_DOT_WellFormed(t *testing.T) {
	db := indexed(t)

	var buf bytes.Buffer
	err := Export(db, ExportDOT, ExportOptions{}, &buf)
	require.NoError(t, err)

	out := buf.String()
	assert.True(t, strings.HasPrefix(out, "digraph vault {\n"))
	assert.True(t, strings.HasSuffix(out, "}\n"))
	assert.Contains(t, out, "rankdir=LR")
	// Node and edge declarations use the n<id> naming the emitter promises.
	assert.Regexp(t, `n\d+ \[label=`, out)
	assert.Regexp(t, `n\d+ -> n\d+ \[label=`, out)
}

func TestExport_UnknownFormatErrors(t *testing.T) {
	db := indexed(t)
	err := Export(db, ExportFormat("cypher"), ExportOptions{}, &bytes.Buffer{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown export format")
}

func TestDotQuote(t *testing.T) {
	cases := []struct {
		in, out string
	}{
		{`simple`, `"simple"`},
		{`with "quote"`, `"with \"quote\""`},
		{`back\slash`, `"back\\slash"`},
		{"two\nlines", `"two\nlines"`},
		{`all "three"\together`, `"all \"three\"\\together"`},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, tc.out, dotQuote(tc.in))
		})
	}
}
