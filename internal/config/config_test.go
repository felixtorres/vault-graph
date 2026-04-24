package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeRC(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, RCFileName)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return path
}

func TestLoad_MergesDBAndAppendsIgnore(t *testing.T) {
	dir := t.TempDir()
	path := writeRC(t, dir, `
db: custom/graph.db
ignore:
  - "drafts/**"
  - "private/**"
`)

	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "custom/graph.db", cfg.DB)
	// defaults come first, custom globs appended at the end
	assert.Contains(t, cfg.IgnoreGlobs, ".obsidian/**")
	assert.Contains(t, cfg.IgnoreGlobs, ".git/**")
	assert.Contains(t, cfg.IgnoreGlobs, "drafts/**")
	assert.Contains(t, cfg.IgnoreGlobs, "private/**")
}

func TestLoad_IgnoreDefaultsFalseWipesBuiltIns(t *testing.T) {
	dir := t.TempDir()
	path := writeRC(t, dir, `
ignore_defaults: false
ignore:
  - "only-this/**"
`)

	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"only-this/**"}, cfg.IgnoreGlobs)
}

func TestLoad_EmptyFileYieldsDefaults(t *testing.T) {
	dir := t.TempDir()
	path := writeRC(t, dir, "")

	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, Default(), cfg)
}

func TestLoad_InvalidYAMLErrors(t *testing.T) {
	dir := t.TempDir()
	path := writeRC(t, dir, "db: [not, a, string")

	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), path)
}

func TestLoadFromVault_MissingFileReturnsDefaults(t *testing.T) {
	dir := t.TempDir() // no .vault-graphrc written

	cfg, err := LoadFromVault(dir)
	require.NoError(t, err)
	assert.Equal(t, Default(), cfg)
}

func TestLoadFromVault_DiscoversRC(t *testing.T) {
	dir := t.TempDir()
	writeRC(t, dir, "db: from/rc.db\n")

	cfg, err := LoadFromVault(dir)
	require.NoError(t, err)
	assert.Equal(t, "from/rc.db", cfg.DB)
}

func TestLoad_DBFieldCanBeEmptyString(t *testing.T) {
	// db: "" is a valid way to signal "use default" — it should override
	// Default().DB with an empty string so the CLI can detect "unset" and
	// compute <vault>/.vault-graph/graph.db itself.
	dir := t.TempDir()
	path := writeRC(t, dir, `db: ""`)

	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "", cfg.DB)
}
