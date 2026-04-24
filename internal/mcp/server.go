// Package mcp wraps the vault-graph query package as an MCP server.
//
// Seven tools are registered, one per query function (plus stats and path):
//
//	vault_graph_context    — subgraph around a note at configurable depth
//	vault_graph_search     — FTS5 over titles + summaries + bodies
//	vault_graph_backlinks  — notes that link to a target
//	vault_graph_related    — notes connected by tag / folder / transitive link
//	vault_graph_tags       — tag listing or tag → notes
//	vault_graph_stats      — vault overview counts
//	vault_graph_path       — shortest wikilink path between two notes
//
// The server is transport-agnostic; cmd/vault-graph's `serve` subcommand
// runs it over stdio.
package mcp

import (
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/felixtorres/vault-graph/internal/store"
)

const (
	serverName    = "vault-graph"
	serverVersion = "0.2.0"
)

// NewServer returns an MCP server with every vault-graph tool registered.
// Callers drive it via srv.Run(ctx, transport).
func NewServer(db *store.DB) *sdk.Server {
	srv := sdk.NewServer(&sdk.Implementation{
		Name:    serverName,
		Version: serverVersion,
	}, nil)
	registerTools(srv, db)
	return srv
}

// registerTools wires each tool definition to its handler. Kept separate
// from NewServer so tests can register against a custom Server instance
// with different lifecycle options.
func registerTools(srv *sdk.Server, db *store.DB) {
	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_context",
		Description: "Return the connected subgraph centered on a note (path or title) at configurable depth. One call replaces 10–15 file reads when bootstrapping context on a project.",
	}, contextHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_search",
		Description: "Full-text search (FTS5) across note titles, summaries, and bodies. Returns matches with highlighted snippets. Supports AND / OR / NEAR and quoted phrases.",
	}, searchHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_backlinks",
		Description: "List every note that links to the target. Each result includes the section_path — which specific heading inside the source note contains the link. Canonical impact-analysis tool.",
	}, backlinksHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_related",
		Description: "List notes connected to the target by shared tag, same folder, or 2-hop transitive wikilink. Weighted score; notes matching multiple reasons rank higher.",
	}, relatedHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_tags",
		Description: "List all tags with note counts when filter is empty; list the notes using a specific tag when filter is set.",
	}, tagsHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_stats",
		Description: "Vault overview — node/edge counts by type, orphans, stubs, and the top-N most-connected notes by total degree.",
	}, statsHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_path",
		Description: "Shortest wikilink path (in hops) between two notes, treating the graph as undirected. Returns the edge sequence, or found=false when no path exists within max_depth.",
	}, pathHandler(db))

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "vault_graph_list",
		Description: "List notes matching frontmatter filters, path prefix, and/or a modified_at date range. Backs 'what projects have status=active?' and 'what daily notes are from this week?' queries. Returns path + title + summary, newest first.",
	}, listHandler(db))
}
