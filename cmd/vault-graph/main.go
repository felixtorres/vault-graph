// Package main is the vault-graph CLI entrypoint.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/felixtorres/vault-graph/internal/builder"
	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/felixtorres/vault-graph/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "init":
		if err := cmdInit(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	case "stats":
		if err := cmdStats(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Print(`vault-graph — structural knowledge graph for Obsidian vaults

Usage:
  vault-graph <command> [flags]

Commands:
  init    Index a vault and create .vault-graph/graph.db
  stats   Show vault overview (node/edge counts, orphans, most-connected notes)
  help    Show this message

Run 'vault-graph <command> -h' for command-specific flags.
`)
}

// defaultDBPath returns `<vault>/.vault-graph/graph.db`.
func defaultDBPath(vault string) string {
	return filepath.Join(vault, ".vault-graph", "graph.db")
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	vault := fs.String("vault", ".", "path to the vault root")
	dbPath := fs.String("db", "", "path to graph database (default: <vault>/.vault-graph/graph.db)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	absVault, err := filepath.Abs(*vault)
	if err != nil {
		return fmt.Errorf("resolve vault path: %w", err)
	}

	cfg := config.Default()
	cfg.Vault = absVault
	if *dbPath != "" {
		cfg.DB = *dbPath
	} else {
		cfg.DB = defaultDBPath(absVault)
	}

	db, err := store.Open(cfg.DB)
	if err != nil {
		return err
	}
	defer db.Close()

	fmt.Fprintf(os.Stderr, "indexing %s → %s\n", cfg.Vault, cfg.DB)
	res, err := builder.Build(cfg.Vault, db, cfg)
	if err != nil {
		return err
	}

	fmt.Printf("indexed %d notes, %d edges (%d skipped unchanged)\n",
		res.NotesIndexed, res.EdgesInserted, res.Skipped)
	if res.TagsCreated > 0 {
		fmt.Printf("  tags: %d new\n", res.TagsCreated)
	}
	if res.StubsCreated > 0 {
		fmt.Printf("  stubs: %d unresolved wikilinks\n", res.StubsCreated)
	}
	if res.AmbiguousCount > 0 {
		fmt.Printf("  ambiguous: %d (resolved to first candidate)\n", res.AmbiguousCount)
	}
	fmt.Printf("  took %s\n", res.Duration.Round(1_000_000))
	return nil
}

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
