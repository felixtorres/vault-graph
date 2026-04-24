package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/felixtorres/vault-graph/internal/builder"
	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resolveVault returns the vault under test. Precedence:
//  1. $VAULT_GRAPH_EVAL_VAULT
//  2. /home/felix/Documents/ClawdNotes (developer machine default)
//
// If neither exists, the test is skipped.
func resolveVault(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("VAULT_GRAPH_EVAL_VAULT"); v != "" {
		return v
	}
	return "/home/felix/Documents/ClawdNotes"
}

// TestEvalHarness runs the full 5-query baseline against the resolved vault
// and prints the report. With VAULT_GRAPH_EVAL_WRITE=1, it also writes a
// JSON results file under eval/results/YYYY-MM-DD.json.
func TestEvalHarness(t *testing.T) {
	vault := resolveVault(t)
	if _, err := os.Stat(vault); err != nil {
		t.Skipf("vault %s not accessible: %v", vault, err)
	}

	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "eval.db"))
	require.NoError(t, err)
	defer db.Close()

	cfg := config.Default()
	cfg.Vault = vault
	// Don't index archive or .obsidian for eval — matches default ignore.

	t.Logf("indexing %s ...", vault)
	startBuild := time.Now()
	res, err := builder.Build(vault, db, cfg)
	require.NoError(t, err)
	t.Logf("built in %s: %d notes, %d edges, %d stubs, %d ambiguous",
		time.Since(startBuild).Round(time.Millisecond),
		res.NotesIndexed, res.EdgesInserted, res.StubsCreated, res.AmbiguousCount)

	report, err := RunAll(vault, db, DefaultQueries())
	require.NoError(t, err)

	// Print report inline for the test log.
	t.Log("eval results")
	t.Logf("  %-26s  %8s  %8s  %8s  %8s",
		"query", "today_tok", "vg_tok", "tok_x", "call_x")
	for _, r := range report.Results {
		t.Logf("  %-26s  %8d  %8d  %8.2f  %8.2f",
			r.Name, r.TodayTokensEst, r.VGTokensEst, r.TokenReductionX, r.ToolCallReducedX)
	}
	t.Logf("  %-26s  %8d  %8d  %8.2f",
		"TOTAL", report.TotalTodayToks, report.TotalVGToks, report.AggregateReduct)

	// Invariants:
	assert.Len(t, report.Results, 5)
	for _, r := range report.Results {
		assert.Greater(t, r.VGTokensEst, 0, "%s: vault-graph path returned zero bytes", r.Name)
	}
	// Aggregate must at least break even — if this ever drops below 1,
	// something is badly wrong in the query paths.
	assert.GreaterOrEqual(t, report.AggregateReduct, 1.0,
		"aggregate token reduction dropped below 1.0× — check query paths")

	if os.Getenv("VAULT_GRAPH_EVAL_WRITE") == "1" {
		writeReport(t, report)
	}
}

// writeReport persists the report to eval/results/YYYY-MM-DD.json.
func writeReport(t *testing.T, report *HarnessReport) {
	t.Helper()
	abs, err := filepath.Abs("results")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(abs, 0o755))
	name := fmt.Sprintf("%s.json", report.RunAt.Format("2006-01-02"))
	path := filepath.Join(abs, name)
	data, err := report.Marshal()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o644))
	t.Logf("wrote %s", path)
}

// TestRegressionThresholds encodes the PRD's per-query regression floors.
// Fails if any query's token-reduction ratio falls below what we expect —
// surfaces a parser, resolver, or query-shape regression early.
func TestRegressionThresholds(t *testing.T) {
	vault := resolveVault(t)
	if _, err := os.Stat(vault); err != nil {
		t.Skipf("vault %s not accessible: %v", vault, err)
	}

	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "reg.db"))
	require.NoError(t, err)
	defer db.Close()

	cfg := config.Default()
	cfg.Vault = vault
	_, err = builder.Build(vault, db, cfg)
	require.NoError(t, err)

	report, err := RunAll(vault, db, DefaultQueries())
	require.NoError(t, err)

	// Thresholds from PRD Appendix B "Regressions to watch for". Conservative
	// floors — well below the estimated ratios to avoid flakiness.
	type threshold struct {
		name   string
		minTok float64
	}
	thresholds := []threshold{
		{name: "Q1:prxia-status", minTok: 1.5},
		{name: "Q3:personal-website-backlinks", minTok: 0.5}, // near break-even by design
		{name: "Q5:db-insight-graph-blast-radius", minTok: 1.5},
	}

	byName := map[string]QueryResult{}
	for _, r := range report.Results {
		byName[r.Name] = r
	}
	for _, th := range thresholds {
		r, ok := byName[th.name]
		if !ok {
			t.Errorf("missing expected query result: %s", th.name)
			continue
		}
		assert.GreaterOrEqual(t, r.TokenReductionX, th.minTok,
			"%s token reduction %.2f× below threshold %.2f×", th.name, r.TokenReductionX, th.minTok)
	}
}
