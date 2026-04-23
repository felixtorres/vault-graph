// Package main is the vault-graph CLI entrypoint.
package main

import (
	"flag"
	"fmt"
	"os"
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

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	vault := fs.String("vault", ".", "path to the vault root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return fmt.Errorf("not yet implemented: vault=%s (see DEV_PLAN step 7)", *vault)
}

func cmdStats(args []string) error {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	db := fs.String("db", ".vault-graph/graph.db", "path to graph database")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return fmt.Errorf("not yet implemented: db=%s (see DEV_PLAN step 8)", *db)
}
