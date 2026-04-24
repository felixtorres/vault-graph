# vault-graph

A structural knowledge graph for Obsidian vaults. Parses markdown (frontmatter, headings, `[[wikilinks]]`, embeds, `#tags`, folder hierarchy) into a SQLite + FTS5 graph and exposes it to AI agents via MCP.

One `vault_graph_context("my-project")` call returns the connected subgraph — README, tasks, PRDs, decisions, related research — **in place of 10–15 file reads**.

## Why

Every AI session that touches a vault pays an "exploration tax": grepping through files, reading one note at a time, piecing together what connects to what. For a 250-note vault that burns a lot of tokens before any real work begins.

On the maintainer's personal vault of 162 notes, encoding the five canonical query patterns as a re-runnable harness shows the cost difference:

| Query | Today (grep + reads) | vault-graph | Reduction |
|---|---:|---:|---:|
| Project status | 3,398 tokens | 680 | **5.0×** |
| Thematic research | 33,890 | 2,899 | **11.7×** |
| Backlinks | 35,142 | 700 | **50.2×** |
| Weekly daily notes | 2,671 | 2,956 | 0.9× (break-even) |
| Archive blast-radius | 56,511 | 1,639 | **34.5×** |
| **Aggregate** | **131,612** | **8,874** | **14.8×** |

FTS5 over summaries (see `§4.2.1 Summary Ladder` in the PRD) is strong enough that embeddings are deferred to a later version; the schema reserves a `vec_nodes` slot but v1 ships structural-only.

## Install

```sh
git clone https://github.com/felixtorres/vault-graph.git
cd vault-graph
make build
# binary lands at ./bin/vault-graph
```

Requires Go 1.22 or newer. Pure Go build — no CGo, no libsqlite3.

## Quickstart

```sh
# 1. Index the vault.
./bin/vault-graph init --vault ~/Documents/MyVault

# 2. See what's in there.
./bin/vault-graph stats

# 3. Query it.
./bin/vault-graph query "my-project" --human
./bin/vault-graph backlinks 2-Projects/foo/README.md --human
./bin/vault-graph search "agent architecture" --limit 5 --human
./bin/vault-graph related 2-Projects/foo/README.md --human
./bin/vault-graph tags --human

# 4. Export the graph (pipe to Graphviz or any JSON tool).
./bin/vault-graph export --format dot --types note | dot -Tsvg -o vault.svg
./bin/vault-graph export --format json --types note,tag > graph.json
```

By default the DB lands at `<vault>/.vault-graph/graph.db`. Override with `--db <path>`.

### Per-vault config (`.vault-graphrc`)

Drop a `.vault-graphrc` YAML file at the vault root to set defaults for `init`, `sync`, and `serve`:

```yaml
# <vault>/.vault-graphrc
db: custom/graph.db   # relative to vault root, or absolute
ignore:               # appended to built-ins (.obsidian/**, .git/**, 5-Archive/**, attachments/**)
  - "drafts/**"
  - "private/**"
# ignore_defaults: false   # uncomment to drop built-ins and use only `ignore`
```

Precedence: `--db` / `--vault` flags override config; config overrides built-in defaults. Pass `--config <path>` to load from a non-default location.

## Use with Claude Code (MCP)

Add an `mcpServers` entry to `~/.claude/settings.json`:

```json
{
  "mcpServers": {
    "vault-graph": {
      "command": "/absolute/path/to/vault-graph/bin/vault-graph",
      "args": [
        "serve",
        "--vault", "/home/you/Documents/MyVault",
        "--db",    "/home/you/.local/share/vault-graph/myvault.db"
      ]
    }
  }
}
```

Restart Claude Code. `/mcp` should list `vault-graph` and its seven tools.

Passing `--vault` enables live sync: an fsnotify watcher rebuilds the graph on any edit while the server runs, so agent queries always reflect the current vault. Omit `--vault` to serve a static DB.

## Tools

| Tool | Purpose |
|---|---|
| `vault_graph_context` | Subgraph around a note at configurable depth — README + tasks + PRDs + related notes in one call |
| `vault_graph_search` | FTS5 match across titles + summaries + bodies, with highlighted snippets |
| `vault_graph_backlinks` | Every note that links to the target, with the exact section path of each link |
| `vault_graph_related` | Notes connected by shared tag, same folder, or 2-hop transitive link; weighted score |
| `vault_graph_tags` | Tag listing with counts, or the notes using a specific tag |
| `vault_graph_stats` | Vault overview — node/edge counts, orphans, stubs, top-N most-connected |
| `vault_graph_path` | Shortest wikilink path between two notes (BFS, undirected) |

All tools return JSON; the CLI equivalents take `--human` to switch to a terminal-friendly format.

## How it works

```
cmd/vault-graph/      CLI entrypoint (init, sync, stats, query, search, backlinks, related, tags, list, export, serve)
internal/parser/      goldmark-based markdown parser; custom InlineParsers for [[wikilinks]] and #tags
internal/summary/     Extraction ladder: frontmatter.description → ## TL;DR → first paragraph → title
internal/graph/       Node + Edge types; SQLite schema with FTS5 triggers; resolve types
internal/store/       SQLite wrapper (modernc.org/sqlite, pure Go), migrations, CRUD primitives
internal/builder/     Walk + parse + two-pass write; stem-index wikilink resolver with same-dir preference;
                      fsnotify watcher for live sync; delete + rename handling via content-hash diff
internal/query/       Read queries: Context / Search / Backlinks / Related / Tags / Path
internal/mcp/         MCP server wrapping query package via modelcontextprotocol/go-sdk v1.5
eval/                 Re-runnable harness for the five baseline queries in PRD Appendix B
testdata/fixtures/    Tiny real fixture vault covering every parser feature + ignore-glob edge cases
```

Schema choices worth calling out:

- **Typed nodes and edges.** `note`, `section`, `tag`, `folder` as a real enum column; edges carry `links_to`, `tagged_with`, `child_of`, `contained_in`, `section_links_to`. Inbound/outbound queries are first-class SQL, not JSON extracts.
- **FTS5 triggers on `nodes`.** INSERT/UPDATE/DELETE on `nodes` keep `nodes_fts` in sync via SQLite's `OLD` snapshot — no "actual old values" gotcha.
- **`sync(path, mtime, content_hash)` table.** Drives incremental builds. A vanished path whose hash matches a newly-added path is a rename; we update the node's path in place and preserve every inbound edge.
- **WAL mode** via `_pragma=journal_mode(WAL)` DSN param so the watcher and MCP server share connections without lock contention.

## Status

**v0.2** — parser, builder, CLI, MCP server, fsnotify watcher, delete/rename handling. 84 tests across 8 packages; no CGo; pure-Go build cross-compiles cleanly.

Deferred for later versions:

- `sqlite-vec` / hybrid semantic retrieval — structural FTS5 already beats the v1 target by 5–7× on the canonical queries, and activating `sqlite-vec` would require swapping the SQLite driver to a CGo one. Revisited when real usage produces a query class that structural alone can't serve.
- Write tools (`create_node`, `annotate_node`, `add_link`) for agent-authored synthesis.
- Git-diff based incremental sync — considered and declined for v1; fsnotify handles live edits, and `vault-graph sync` now skips unchanged files via a `(mtime, size)` fast path (no-op sync is ~3ms for 163 notes). Revisit if a 5000+ note vault reports it's slow.
- Section-level summaries; LLM-generated summaries; graph diff.
- Callouts, Dataview inline fields, markdown-style internal links — currently ignored by the parser.

## License

MIT — see [LICENSE](./LICENSE).
