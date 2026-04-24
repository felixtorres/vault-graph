// Package main is the vault-graph CLI entrypoint.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/felixtorres/vault-graph/internal/builder"
	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/graph"
	vgmcp "github.com/felixtorres/vault-graph/internal/mcp"
	"github.com/felixtorres/vault-graph/internal/query"
	"github.com/felixtorres/vault-graph/internal/store"
)

type cmd struct {
	fn   func(args []string) error
	help string
}

var commands = map[string]cmd{
	"init":      {cmdInit, "Index a vault and create .vault-graph/graph.db"},
	"sync":      {cmdSync, "Re-index: pick up new/changed/deleted notes since last run"},
	"stats":     {cmdStats, "Show vault overview (counts, orphans, most-connected notes)"},
	"query":     {cmdQuery, "Subgraph around a target note (path or title) at configurable depth"},
	"search":    {cmdSearch, "FTS5 search across titles + summaries + bodies"},
	"backlinks": {cmdBacklinks, "Notes that link to the target"},
	"related":   {cmdRelated, "Notes related by shared tag, same folder, or transitive link"},
	"tags":      {cmdTags, "List tags with counts, or list notes for one tag"},
	"list":      {cmdList, "List notes by frontmatter filter, path prefix, and/or date range"},
	"export":    {cmdExport, "Export the graph as DOT (Graphviz) or JSON"},
	"serve":     {cmdServe, "Start the MCP server over stdio (registers all vault-graph tools)"},
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	name := os.Args[1]
	if name == "-h" || name == "--help" || name == "help" {
		usage()
		return
	}
	c, ok := commands[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", name)
		usage()
		os.Exit(2)
	}
	if err := c.fn(os.Args[2:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`vault-graph — structural knowledge graph for Obsidian vaults

Usage:
  vault-graph <command> [flags]

Commands:
`)
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("  %-10s %s\n", n, commands[n].help)
	}
	fmt.Print(`
Run 'vault-graph <command> -h' for command-specific flags.
`)
}

// defaultDBPath returns `<vault>/.vault-graph/graph.db`.
func defaultDBPath(vault string) string {
	return filepath.Join(vault, ".vault-graph", "graph.db")
}

// loadConfig reads config from an explicit path if given, otherwise searches
// vaultRoot for `.vault-graphrc`. An empty vaultRoot with no explicit path
// returns Default().
func loadConfig(explicitPath, vaultRoot string) (config.Config, error) {
	if explicitPath != "" {
		return config.Load(explicitPath)
	}
	if vaultRoot == "" {
		return config.Default(), nil
	}
	return config.LoadFromVault(vaultRoot)
}

// resolveDB picks the DB path using the precedence:
//
//	flag > config (when set to a non-default value) > <vault>/.vault-graph/graph.db
//
// The Default() DB value is a relative placeholder; we only honor it from
// config when the user overrode it explicitly. vault may be empty.
func resolveDB(flagDB, configDB, vault string) string {
	if flagDB != "" {
		return flagDB
	}
	if configDB != "" && configDB != config.Default().DB {
		if filepath.IsAbs(configDB) || vault == "" {
			return configDB
		}
		return filepath.Join(vault, configDB)
	}
	if vault == "" {
		return config.Default().DB
	}
	return defaultDBPath(vault)
}

// ============================================================
// init / sync
// ============================================================

func cmdInit(args []string) error { return runBuild(args, "init") }
func cmdSync(args []string) error { return runBuild(args, "sync") }

func runBuild(args []string, kind string) error {
	fs := flag.NewFlagSet(kind, flag.ExitOnError)
	vault := fs.String("vault", ".", "path to the vault root")
	dbPath := fs.String("db", "", "path to graph database (default: <vault>/.vault-graph/graph.db)")
	configPath := fs.String("config", "", "path to .vault-graphrc (default: <vault>/.vault-graphrc if present)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	absVault, err := filepath.Abs(*vault)
	if err != nil {
		return fmt.Errorf("resolve vault path: %w", err)
	}

	cfg, err := loadConfig(*configPath, absVault)
	if err != nil {
		return err
	}
	cfg.Vault = absVault
	cfg.DB = resolveDB(*dbPath, cfg.DB, absVault)

	db, err := store.Open(cfg.DB)
	if err != nil {
		return err
	}
	defer db.Close()

	fmt.Fprintf(os.Stderr, "%s %s → %s\n", kind, cfg.Vault, cfg.DB)
	res, err := builder.Build(cfg.Vault, db, cfg)
	if err != nil {
		return err
	}
	fmt.Printf("indexed %d notes, %d edges (%d skipped unchanged)\n",
		res.NotesIndexed, res.EdgesInserted, res.Skipped)
	if res.NotesRenamed > 0 {
		fmt.Printf("  renamed: %d (ids preserved; inbound edges survived)\n", res.NotesRenamed)
	}
	if res.NotesRemoved > 0 {
		fmt.Printf("  removed: %d (node + edges + sync row cleaned)\n", res.NotesRemoved)
	}
	if res.TagsCreated > 0 {
		fmt.Printf("  tags: %d new\n", res.TagsCreated)
	}
	if res.StubsCreated > 0 {
		fmt.Printf("  stubs: %d unresolved wikilinks\n", res.StubsCreated)
	}
	if res.AmbiguousCount > 0 {
		fmt.Printf("  ambiguous: %d (resolved by same-dir heuristic or first candidate)\n", res.AmbiguousCount)
	}
	fmt.Printf("  took %s\n", res.Duration.Round(1_000_000))
	return nil
}

// ============================================================
// stats
// ============================================================

func cmdStats(args []string) error {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	topN := fs.Int("top", 10, "number of most-connected notes to list")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	s, err := db.Stats(*topN)
	if err != nil {
		return err
	}
	fmt.Println("nodes:")
	for _, t := range sortedNodeTypes(s.NodesByType) {
		fmt.Printf("  %-16s %d\n", string(t), s.NodesByType[t])
	}
	fmt.Println("edges:")
	for _, t := range sortedEdgeTypes(s.EdgesByType) {
		fmt.Printf("  %-18s %d\n", string(t), s.EdgesByType[t])
	}
	fmt.Printf("orphans: %d\n", s.OrphanCount)
	fmt.Printf("stubs:   %d\n", s.StubCount)

	if len(s.TopConnected) > 0 {
		fmt.Printf("\nmost-connected notes (top %d):\n", *topN)
		for _, c := range s.TopConnected {
			fmt.Printf("  %3d  %s\n", c.Degree, c.Path)
		}
	}
	return nil
}

// ============================================================
// query / search / backlinks / related / tags
// ============================================================

func cmdQuery(args []string) error {
	fs := flag.NewFlagSet("query", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	depth := fs.Int("depth", 2, "subgraph depth (hops from center)")
	maxTokens := fs.Int("max-tokens", 0, "when > 0, trim summaries / drop low-priority nodes so the JSON fits this estimated token budget")
	human := fs.Bool("human", false, "human-readable output (default: JSON)")
	pos, err := parseAll(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("query requires an argument: vault-graph query [flags] <target>")
	}
	target := pos[0]

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	res, err := query.Context(db, target, query.Options{Depth: *depth, MaxTokens: *maxTokens})
	if err != nil {
		return friendlyTargetErr(err, target)
	}
	if *human {
		printContextHuman(res)
		return nil
	}
	return writeJSON(res)
}

func cmdSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	limit := fs.Int("limit", 20, "max hits to return")
	human := fs.Bool("human", false, "human-readable output (default: JSON)")
	pos, err := parseAll(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("search requires an argument: vault-graph search [flags] <text>")
	}
	text := pos[0]

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	hits, err := query.Search(db, text, query.Options{Limit: *limit})
	if err != nil {
		return err
	}
	if *human {
		if len(hits) == 0 {
			fmt.Println("no matches.")
			return nil
		}
		for _, h := range hits {
			fmt.Printf("%s  %s\n", h.Node.Path, h.Node.Title)
			if h.Snippet != "" {
				fmt.Printf("    %s\n", h.Snippet)
			}
		}
		return nil
	}
	return writeJSON(hits)
}

func cmdBacklinks(args []string) error {
	fs := flag.NewFlagSet("backlinks", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	limit := fs.Int("limit", 100, "max backlinks to return")
	human := fs.Bool("human", false, "human-readable output (default: JSON)")
	pos, err := parseAll(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("backlinks requires an argument: vault-graph backlinks [flags] <target>")
	}
	target := pos[0]

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	links, err := query.Backlinks(db, target, query.Options{Limit: *limit})
	if err != nil {
		return friendlyTargetErr(err, target)
	}
	if *human {
		if len(links) == 0 {
			fmt.Println("no backlinks.")
			return nil
		}
		for _, b := range links {
			section := ""
			if b.SectionPath != "" {
				section = "  [" + b.SectionPath + "]"
			}
			fmt.Printf("%s  (%s)%s\n", b.Source.Path, b.EdgeType, section)
		}
		return nil
	}
	return writeJSON(links)
}

func cmdRelated(args []string) error {
	fs := flag.NewFlagSet("related", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	limit := fs.Int("limit", 20, "max related notes to return")
	human := fs.Bool("human", false, "human-readable output (default: JSON)")
	pos, err := parseAll(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("related requires an argument: vault-graph related [flags] <target>")
	}
	target := pos[0]

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	rel, err := query.Related(db, target, query.Options{Limit: *limit})
	if err != nil {
		return friendlyTargetErr(err, target)
	}
	if *human {
		if len(rel) == 0 {
			fmt.Println("no related notes.")
			return nil
		}
		for _, r := range rel {
			fmt.Printf("%-40s  %.1f  %s\n", r.Node.Path, r.Score, r.Reason)
		}
		return nil
	}
	return writeJSON(rel)
}

func cmdTags(args []string) error {
	fs := flag.NewFlagSet("tags", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	limit := fs.Int("limit", 200, "max tags or notes to return")
	human := fs.Bool("human", false, "human-readable output (default: JSON)")
	pos, err := parseAll(fs, args)
	if err != nil {
		return err
	}
	filter := ""
	if len(pos) > 0 {
		filter = pos[0]
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	out, err := query.Tags(db, filter, query.Options{Limit: *limit})
	if err != nil {
		return err
	}
	if *human {
		if filter == "" {
			for _, t := range out {
				fmt.Printf("  %4d  %s\n", t.Count, t.Name)
			}
			return nil
		}
		if len(out) == 0 {
			fmt.Println("no notes for that tag.")
			return nil
		}
		t := out[0]
		fmt.Printf("#%s (%d notes)\n", t.Name, t.Count)
		for _, n := range t.Notes {
			fmt.Printf("  %s\n", n.Path)
		}
		return nil
	}
	return writeJSON(out)
}

// ============================================================
// list — filtered note listing
// ============================================================

// fmFlag collects multiple --fm key=value pairs into a map.
type fmFlag map[string]string

func (f fmFlag) String() string {
	if len(f) == 0 {
		return ""
	}
	parts := make([]string, 0, len(f))
	for k, v := range f {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func (f fmFlag) Set(s string) error {
	// Accept either "key=value" (one flag per pair) or "k1=v1,k2=v2" (single
	// flag with comma-joined pairs). The latter matches CLI conventions
	// where repeating a flag isn't ergonomic in scripts.
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		eq := strings.IndexByte(part, '=')
		if eq < 0 {
			f[part] = "" // key-exists match
			continue
		}
		f[part[:eq]] = part[eq+1:]
	}
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	pathPrefix := fs.String("path-prefix", "", `only match notes whose path starts with this prefix, e.g. "2-Projects/"`)
	after := fs.String("after", "", "modified_at inclusive lower bound (ISO prefix, e.g. 2026-04-01)")
	before := fs.String("before", "", "modified_at exclusive upper bound (ISO prefix)")
	limit := fs.Int("limit", 100, "max notes to return")
	human := fs.Bool("human", false, "human-readable output (default: JSON)")
	fm := fmFlag{}
	fs.Var(fm, "fm", `frontmatter filter: "key=value" (repeatable) or "k1=v1,k2=v2"; empty value means key-is-set`)

	if _, err := parseAll(fs, args); err != nil {
		return err
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	res, err := query.List(db, query.ListFilter{
		Frontmatter: fm,
		PathPrefix:  *pathPrefix,
		After:       *after,
		Before:      *before,
	}, query.Options{Limit: *limit})
	if err != nil {
		return err
	}

	if *human {
		if len(res) == 0 {
			fmt.Println("no matches.")
			return nil
		}
		for _, n := range res {
			fmt.Printf("%s  %s\n", n.Path, n.Title)
			if n.Summary != "" && len(n.Summary) < 180 {
				fmt.Printf("    %s\n", n.Summary)
			}
		}
		return nil
	}
	return writeJSON(res)
}

// ============================================================
// export — graph serialization
// ============================================================

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	dbPath := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	format := fs.String("format", "dot", "output format: dot | json")
	typesCSV := fs.String("types", "", `comma-separated node types to include (default: all). Values: note,section,tag,folder`)
	if err := fs.Parse(args); err != nil {
		return err
	}

	types, err := parseNodeTypes(*typesCSV)
	if err != nil {
		return err
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	return query.Export(db, query.ExportFormat(*format), query.ExportOptions{Types: types}, os.Stdout)
}

func parseNodeTypes(csv string) ([]graph.NodeType, error) {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil, nil
	}
	valid := map[string]graph.NodeType{
		"note":    graph.NodeNote,
		"section": graph.NodeSection,
		"tag":     graph.NodeTag,
		"folder":  graph.NodeFolder,
	}
	var out []graph.NodeType
	for _, raw := range strings.Split(csv, ",") {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		t, ok := valid[name]
		if !ok {
			return nil, fmt.Errorf("unknown node type %q (valid: note, section, tag, folder)", name)
		}
		out = append(out, t)
	}
	return out, nil
}

// ============================================================
// serve — MCP stdio server
// ============================================================

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dbPath := fs.String("db", "", "path to graph database (default: <vault>/.vault-graph/graph.db, or .vault-graph/graph.db when -vault is unset)")
	vault := fs.String("vault", "", "path to the vault root (enables fsnotify live-sync; omit to serve a static DB)")
	configPath := fs.String("config", "", "path to .vault-graphrc (default: <vault>/.vault-graphrc if present)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// Config discovery: if --vault is set we look there; otherwise only an
	// explicit --config triggers a load. Without --vault there's no natural
	// search root, so defaulting to the vault-less case keeps behavior
	// predictable.
	cfg := config.Default()
	if *configPath != "" || *vault != "" {
		searchRoot := *vault
		c, err := loadConfig(*configPath, searchRoot)
		if err != nil {
			return err
		}
		cfg = c
	}

	resolvedDB := resolveDB(*dbPath, cfg.DB, *vault)
	db, err := store.Open(resolvedDB)
	if err != nil {
		return err
	}
	defer db.Close()

	srv := vgmcp.NewServer(db)

	// Log boot info to stderr so stdout stays clean for MCP JSON-RPC.
	fmt.Fprintf(os.Stderr, "vault-graph MCP server listening on stdio (db=%s)\n", resolvedDB)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Optional live-sync watcher. If --vault was provided, spin up a
	// background fsnotify watcher so the DB tracks edits while the server
	// is serving. Absent --vault, the DB is served as-is.
	if *vault != "" {
		absVault, err := filepath.Abs(*vault)
		if err != nil {
			return fmt.Errorf("resolve vault path: %w", err)
		}
		cfg.Vault = absVault
		cfg.DB = resolvedDB

		watcher, err := builder.NewWatcher(absVault, db, cfg)
		if err != nil {
			return fmt.Errorf("watcher: %w", err)
		}
		watcher.Log = func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, "vault-graph: "+format+"\n", a...)
		}
		go func() {
			if err := watcher.Run(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "vault-graph: watcher exited: %v\n", err)
			}
		}()
		fmt.Fprintf(os.Stderr, "vault-graph: watching %s for changes\n", absVault)
	}

	if err := srv.Run(ctx, &sdk.StdioTransport{}); err != nil {
		// A clean client disconnect closes stdio, which the SDK surfaces as
		// an EOF-flavored error. That's expected shutdown, not a failure.
		if errors.Is(err, io.EOF) || strings.Contains(err.Error(), "EOF") {
			return nil
		}
		return fmt.Errorf("mcp server: %w", err)
	}
	return nil
}

// ============================================================
// helpers
// ============================================================

// parseAll is like fs.Parse but survives positional args between flags.
// Standard flag.Parse stops at the first non-flag; this helper re-parses
// iteratively so `vault-graph query prxia --db foo.db` works as expected.
func parseAll(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func friendlyTargetErr(err error, target string) error {
	if errors.Is(err, query.ErrNotFound) {
		return fmt.Errorf("no note matches %q — pass an exact path like 2-Projects/foo/README.md", target)
	}
	return err
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printContextHuman(res *query.ContextResult) {
	fmt.Printf("center: %s  (%s)\n", res.Center.Path, res.Center.Title)
	if res.Center.Summary != "" {
		fmt.Printf("  %s\n", res.Center.Summary)
	}
	fmt.Printf("\ndepth %d, %d nodes, %d edges\n", res.Depth, len(res.Nodes), len(res.Edges))
	fmt.Println("\nnodes:")
	for _, n := range res.Nodes {
		fmt.Printf("  %-40s  %s\n", n.Path, n.Title)
		if n.Summary != "" && len(n.Summary) < 160 {
			fmt.Printf("    %s\n", n.Summary)
		}
	}
	if len(res.Edges) > 0 {
		fmt.Println("\nedges:")
		for _, e := range res.Edges {
			section := ""
			if e.SectionPath != "" {
				section = "  [" + e.SectionPath + "]"
			}
			fmt.Printf("  %s  --%s-->  %s%s\n", e.FromPath, e.Type, e.ToPath, section)
		}
	}
}

func sortedNodeTypes(m map[graph.NodeType]int) []graph.NodeType {
	out := make([]graph.NodeType, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return string(out[i]) < string(out[j]) })
	return out
}

func sortedEdgeTypes(m map[graph.EdgeType]int) []graph.EdgeType {
	out := make([]graph.EdgeType, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return string(out[i]) < string(out[j]) })
	return out
}
