// Package config loads vault-graph settings from .vault-graphrc or
// command-line flags.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// RCFileName is the conventional filename for per-vault config.
const RCFileName = ".vault-graphrc"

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

// fileConfig is the on-disk YAML shape for .vault-graphrc.
// Pointers distinguish "field absent" from "field set to zero value" so
// Load can tell whether to override a default.
type fileConfig struct {
	DB             *string  `yaml:"db"`
	Ignore         []string `yaml:"ignore"`
	IgnoreDefaults *bool    `yaml:"ignore_defaults"`
}

// Load reads a YAML config file and merges it on top of Default().
// `ignore` entries append to the built-in defaults; set `ignore_defaults:
// false` to drop the built-ins entirely.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	var fc fileConfig
	if err := yaml.Unmarshal(data, &fc); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if fc.DB != nil {
		cfg.DB = *fc.DB
	}
	keepDefaults := true
	if fc.IgnoreDefaults != nil {
		keepDefaults = *fc.IgnoreDefaults
	}
	if !keepDefaults {
		cfg.IgnoreGlobs = nil
	}
	cfg.IgnoreGlobs = append(cfg.IgnoreGlobs, fc.Ignore...)
	return cfg, nil
}

// LoadFromVault looks for `<vault>/.vault-graphrc` and loads it if present.
// A missing file is not an error — the caller gets Default() back.
func LoadFromVault(vault string) (Config, error) {
	path := filepath.Join(vault, RCFileName)
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), err
	}
	return Load(path)
}
