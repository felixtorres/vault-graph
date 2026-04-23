# vault-graph

Structural knowledge graph for Obsidian vaults. Parses markdown (frontmatter, headings, `[[wikilinks]]`, `#tags`, folder hierarchy) into a SQLite+FTS5 graph and exposes it to AI agents via an MCP server.

One `vault_graph_context("my-project")` call returns the connected subgraph — README, tasks, PRDs, decisions, related research — instead of 15+ file reads.

## Status

**Phase 1 in progress.** Scaffold only; see project notes for the Phase 1 DEV_PLAN.

## Quickstart

```sh
make build
./bin/vault-graph init --vault /path/to/vault
./bin/vault-graph stats
```

## Project layout

```
cmd/vault-graph/    CLI entrypoint
internal/parser/    Markdown → structural tokens (goldmark-based)
internal/graph/     Node/edge types + SQLite schema
internal/store/     SQLite open + migrations
internal/summary/   Summary extraction ladder (PRD §4.2.1)
internal/config/    .vault-graphrc loader
testdata/fixtures/  Tiny fixture vault for parser/builder tests
eval/               Baseline query harness (Q1–Q5 from PRD Appendix B)
```

## License

MIT — see [LICENSE](./LICENSE).
