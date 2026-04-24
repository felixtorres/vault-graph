package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/felixtorres/vault-graph/internal/builder"
	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/store"
)

// indexedVault opens a fresh temp DB, builds the fixture vault into it,
// and returns the handle.
func indexedVault(t *testing.T) *store.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "mcp.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	abs, err := filepath.Abs("../../testdata/fixtures/vault")
	require.NoError(t, err)
	cfg := config.Default()
	cfg.IgnoreGlobs = []string{".obsidian/**", "attachments/**"}
	_, err = builder.Build(abs, db, cfg)
	require.NoError(t, err)
	return db
}

// connected spins up the MCP server + a client over a paired in-memory
// transport and returns a ready client session. Per the SDK: connect the
// server first or the client's initialize will block.
func connected(t *testing.T) *sdk.ClientSession {
	t.Helper()
	db := indexedVault(t)

	serverT, clientT := sdk.NewInMemoryTransports()

	srv := NewServer(db)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	_, err := srv.Connect(ctx, serverT, nil)
	require.NoError(t, err)

	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
	sess, err := client.Connect(ctx, clientT, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// firstText extracts the first TextContent body from a CallToolResult.
func firstText(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	require.NotNil(t, res)
	require.NotEmpty(t, res.Content)
	tc, ok := res.Content[0].(*sdk.TextContent)
	require.True(t, ok, "first content is not TextContent: %T", res.Content[0])
	return tc.Text
}

func TestMCP_ListTools(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := sess.ListTools(ctx, &sdk.ListToolsParams{})
	require.NoError(t, err)

	names := map[string]bool{}
	for _, tl := range resp.Tools {
		names[tl.Name] = true
	}
	for _, expected := range []string{
		"vault_graph_context",
		"vault_graph_search",
		"vault_graph_backlinks",
		"vault_graph_related",
		"vault_graph_tags",
		"vault_graph_stats",
		"vault_graph_path",
	} {
		assert.True(t, names[expected], "missing tool %q", expected)
	}
}

func TestMCP_Context(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "vault_graph_context",
		Arguments: map[string]any{
			"target": "Projects/Alpha.md",
			"depth":  1,
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError, "context call should succeed; got: %s", firstText(t, res))

	var payload struct {
		Center struct {
			Path string `json:"path"`
		} `json:"center"`
		Depth int `json:"depth"`
		Nodes []struct {
			Path string `json:"path"`
		} `json:"nodes"`
		Edges []any `json:"edges"`
	}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, res)), &payload))
	assert.Equal(t, "Projects/Alpha.md", payload.Center.Path)
	assert.Equal(t, 1, payload.Depth)
	assert.NotEmpty(t, payload.Nodes)
}

func TestMCP_Search(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "vault_graph_search",
		Arguments: map[string]any{"query": "widget", "limit": 5},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	text := firstText(t, res)
	assert.Contains(t, text, "Concepts/Widget.md", "FTS should surface the Widget note")
}

func TestMCP_Backlinks(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "vault_graph_backlinks",
		Arguments: map[string]any{"target": "Projects/Alpha.md"},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	var payload struct {
		Backlinks []map[string]any `json:"backlinks"`
	}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, res)), &payload))
	assert.Len(t, payload.Backlinks, 6, "expected 6 inbound edges to Alpha from the fixture")
}

func TestMCP_Related(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "vault_graph_related",
		Arguments: map[string]any{"target": "Alpha"},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	text := firstText(t, res)
	assert.Contains(t, text, "Projects/Beta.md")
}

func TestMCP_Tags_Listing(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "vault_graph_tags",
		Arguments: map[string]any{},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	var payload struct {
		Tags []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"tags"`
	}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, res)), &payload))

	found := map[string]int{}
	for _, e := range payload.Tags {
		found[e.Name] = e.Count
	}
	assert.Equal(t, 2, found["project"], "'project' tag should appear on Alpha + Beta")
}

func TestMCP_Stats(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "vault_graph_stats",
		Arguments: map[string]any{"top": 3},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	text := firstText(t, res)
	assert.Contains(t, text, "NodesByType")
	assert.Contains(t, text, "TopConnected")
}

func TestMCP_Path(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "vault_graph_path",
		Arguments: map[string]any{
			"from": "Daily/2026-04-22.md",
			"to":   "Projects/Beta.md",
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	var payload struct {
		Found  bool `json:"found"`
		Length int  `json:"length"`
	}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, res)), &payload))
	assert.True(t, payload.Found)
	assert.Equal(t, 2, payload.Length, "Daily → Alpha → Beta")
}

func TestMCP_List_FrontmatterFilter(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "vault_graph_list",
		Arguments: map[string]any{
			"frontmatter": map[string]string{"type": "project"},
			"path_prefix": "Projects/",
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	var payload struct {
		Notes []map[string]any `json:"notes"`
	}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, res)), &payload))

	paths := map[string]bool{}
	for _, e := range payload.Notes {
		paths[e["path"].(string)] = true
	}
	assert.True(t, paths["Projects/Alpha.md"])
	assert.True(t, paths["Projects/Beta.md"])
}

// TestMCP_StructuredContentIsObject pins the MCP-spec invariant that tripped
// a live Claude Code client: `structuredContent` MUST be a JSON object, not
// a bare array. Five tools (search, backlinks, related, tags, list) used to
// return slices directly; each now wraps its list in a single-field record.
func TestMCP_StructuredContentIsObject(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cases := []struct {
		tool    string
		args    map[string]any
		listKey string // expected single key whose value is the list
	}{
		{"vault_graph_search", map[string]any{"query": "widget"}, "hits"},
		{"vault_graph_backlinks", map[string]any{"target": "Projects/Alpha.md"}, "backlinks"},
		{"vault_graph_related", map[string]any{"target": "Alpha"}, "related"},
		{"vault_graph_tags", map[string]any{}, "tags"},
		{"vault_graph_list", map[string]any{"path_prefix": "Projects/"}, "notes"},
	}

	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: tc.tool, Arguments: tc.args})
			require.NoError(t, err)
			require.False(t, res.IsError, "tool call reported an error: %s", firstText(t, res))

			// Text body must parse as an object with the expected list key.
			var body map[string]any
			require.NoError(t, json.Unmarshal([]byte(firstText(t, res)), &body),
				"structuredContent JSON must be an object for %s", tc.tool)
			_, ok := body[tc.listKey].([]any)
			assert.True(t, ok, "%s: expected key %q to hold an array, got %T", tc.tool, tc.listKey, body[tc.listKey])
		})
	}
}

func TestMCP_NotFoundSurfacesAsToolError(t *testing.T) {
	sess := connected(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Unknown target should land as an application (tool) error, not a
	// protocol error — the client sees isError=true and can surface the
	// message to the agent for retry/reformulation.
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "vault_graph_context",
		Arguments: map[string]any{"target": "DefinitelyNotARealNote"},
	})
	require.NoError(t, err, "protocol-level call must succeed even for user-visible failures")
	assert.True(t, res.IsError, "should surface as a tool error, not a protocol error")
	assert.Contains(t, firstText(t, res), "not found")
}
