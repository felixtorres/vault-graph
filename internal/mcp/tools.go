package mcp

import (
	"context"
	"encoding/json"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/felixtorres/vault-graph/internal/query"
	"github.com/felixtorres/vault-graph/internal/store"
)

// ============================================================
// Output wrappers — the MCP spec requires structuredContent to be a JSON
// object, so tools that naturally return a list wrap it in a single-field
// record. The field name doubles as the semantic label for the list.
// ============================================================

type searchOut struct {
	Hits []query.SearchResult `json:"hits"`
}

type backlinksOut struct {
	Backlinks []query.BacklinkEntry `json:"backlinks"`
}

type relatedOut struct {
	Related []query.RelatedEntry `json:"related"`
}

type tagsOut struct {
	Tags []query.TagEntry `json:"tags"`
}

type listOut struct {
	Notes []query.NodeBrief `json:"notes"`
}

// ============================================================
// Input types — one per tool. `jsonschema` tag value IS the description.
// ============================================================

type contextIn struct {
	Target    string `json:"target" jsonschema:"vault-relative path or title of the note to center on"`
	Depth     int    `json:"depth,omitempty" jsonschema:"how many hops to include (default 2)"`
	MaxTokens int    `json:"max_tokens,omitempty" jsonschema:"when > 0, trim summaries (and if needed, drop low-priority nodes) so the JSON payload fits this estimated token budget"`
}

type searchIn struct {
	Query string `json:"query" jsonschema:"FTS5 query — supports AND / OR / NEAR and quoted phrases"`
	Limit int    `json:"limit,omitempty" jsonschema:"max hits to return (default 20)"`
}

type backlinksIn struct {
	Target string `json:"target" jsonschema:"vault-relative path or title of the note to find backlinks for"`
	Limit  int    `json:"limit,omitempty" jsonschema:"max backlinks (default 100)"`
}

type relatedIn struct {
	Target string `json:"target" jsonschema:"vault-relative path or title of the note to find related notes for"`
	Limit  int    `json:"limit,omitempty" jsonschema:"max related notes (default 20)"`
}

type tagsIn struct {
	Filter string `json:"filter,omitempty" jsonschema:"a specific tag name (without '#'); empty means list all tags with counts"`
	Limit  int    `json:"limit,omitempty" jsonschema:"max entries (default 200)"`
}

type statsIn struct {
	Top int `json:"top,omitempty" jsonschema:"number of most-connected notes to include (default 10)"`
}

type pathIn struct {
	From     string `json:"from" jsonschema:"starting note — path or title"`
	To       string `json:"to" jsonschema:"destination note — path or title"`
	MaxDepth int    `json:"max_depth,omitempty" jsonschema:"max hops to search (default 6)"`
}

type listIn struct {
	Frontmatter map[string]string `json:"frontmatter,omitempty" jsonschema:"frontmatter key→value filters; all pairs must match (AND); empty value means 'key is set'"`
	PathPrefix  string            `json:"path_prefix,omitempty" jsonschema:"only return notes whose path starts with this prefix, e.g. '2-Projects/'"`
	After       string            `json:"after,omitempty" jsonschema:"ISO8601 prefix; modified_at inclusive lower bound, e.g. '2026-04-01'"`
	Before      string            `json:"before,omitempty" jsonschema:"ISO8601 prefix; modified_at exclusive upper bound"`
	Limit       int               `json:"limit,omitempty" jsonschema:"max notes to return (default 100)"`
}

// ============================================================
// Handlers — each captures the *store.DB via closure.
// Out is `any` so the SDK doesn't try to publish an output schema for each
// of the query package's ad-hoc result types; the JSON payload lives in
// CallToolResult.Content as a TextContent blob for universal consumption.
// ============================================================

func contextHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, contextIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in contextIn) (*sdk.CallToolResult, any, error) {
		res, err := query.Context(db, in.Target, query.Options{Depth: in.Depth, MaxTokens: in.MaxTokens})
		if err != nil {
			return toolError(err), nil, nil
		}
		return jsonResult(res), res, nil
	}
}

func searchHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, searchIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in searchIn) (*sdk.CallToolResult, any, error) {
		res, err := query.Search(db, in.Query, query.Options{Limit: in.Limit})
		if err != nil {
			return toolError(err), nil, nil
		}
		out := searchOut{Hits: res}
		return jsonResult(out), out, nil
	}
}

func backlinksHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, backlinksIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in backlinksIn) (*sdk.CallToolResult, any, error) {
		res, err := query.Backlinks(db, in.Target, query.Options{Limit: in.Limit})
		if err != nil {
			return toolError(err), nil, nil
		}
		out := backlinksOut{Backlinks: res}
		return jsonResult(out), out, nil
	}
}

func relatedHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, relatedIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in relatedIn) (*sdk.CallToolResult, any, error) {
		res, err := query.Related(db, in.Target, query.Options{Limit: in.Limit})
		if err != nil {
			return toolError(err), nil, nil
		}
		out := relatedOut{Related: res}
		return jsonResult(out), out, nil
	}
}

func tagsHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, tagsIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in tagsIn) (*sdk.CallToolResult, any, error) {
		res, err := query.Tags(db, in.Filter, query.Options{Limit: in.Limit})
		if err != nil {
			return toolError(err), nil, nil
		}
		out := tagsOut{Tags: res}
		return jsonResult(out), out, nil
	}
}

func statsHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, statsIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in statsIn) (*sdk.CallToolResult, any, error) {
		top := in.Top
		if top <= 0 {
			top = 10
		}
		res, err := db.Stats(top)
		if err != nil {
			return toolError(err), nil, nil
		}
		return jsonResult(res), res, nil
	}
}

func pathHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, pathIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in pathIn) (*sdk.CallToolResult, any, error) {
		res, err := query.Path(db, in.From, in.To, in.MaxDepth)
		if err != nil {
			return toolError(err), nil, nil
		}
		return jsonResult(res), res, nil
	}
}

func listHandler(db *store.DB) func(context.Context, *sdk.CallToolRequest, listIn) (*sdk.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in listIn) (*sdk.CallToolResult, any, error) {
		filter := query.ListFilter{
			Frontmatter: in.Frontmatter,
			PathPrefix:  in.PathPrefix,
			After:       in.After,
			Before:      in.Before,
		}
		res, err := query.List(db, filter, query.Options{Limit: in.Limit})
		if err != nil {
			return toolError(err), nil, nil
		}
		out := listOut{Notes: res}
		return jsonResult(out), out, nil
	}
}

// ============================================================
// helpers
// ============================================================

// toolError produces a CallToolResult marked as an application error
// (isError=true on the wire). Reserved for user-visible failures like
// "target not found"; infrastructure errors (DB unreachable) should be
// returned as Go errors so the client sees a protocol-level failure.
func toolError(err error) *sdk.CallToolResult {
	res := &sdk.CallToolResult{
		Content: []sdk.Content{&sdk.TextContent{Text: err.Error()}},
	}
	res.SetError(err)
	return res
}

// jsonResult serializes v as pretty JSON and returns it as a single
// TextContent payload. Every query result is JSON-tagged so this works
// uniformly across all tools.
func jsonResult(v any) *sdk.CallToolResult {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolError(err)
	}
	return &sdk.CallToolResult{
		Content: []sdk.Content{&sdk.TextContent{Text: string(body)}},
	}
}
