// Package config loads vault-graph settings from .vault-graphrc or
// command-line flags. See DEV_PLAN step 7.
package config

// Config holds user-configurable settings.
type Config struct {
	Vault         string   // vault root path
	DB            string   // graph.db path (default: .vault-graph/graph.db)
	IgnoreGlobs   []string // paths to skip during indexing
	Embeddings    bool     // enable sqlite-vec population
	EmbedderModel string   // "all-MiniLM-L6-v2" (384d, obra default) | "nomic-embed-text" (768d, local Ollama)
}

// Default returns sensible defaults for a fresh vault.
func Default() Config {
	return Config{
		Vault: ".",
		DB:    ".vault-graph/graph.db",
		IgnoreGlobs: []string{
			".obsidian/**",
			".git/**",
			"5-Archive/**",
			"attachments/**",
		},
	}
}
