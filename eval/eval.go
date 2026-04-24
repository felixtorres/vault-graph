// Package eval encodes the PRD Appendix B baseline queries as a re-runnable
// Go harness. Each query has two cost measurements:
//
//   - TodayPath: grep + file reads an agent would perform without vault-graph.
//   - VGPath:    SQL queries against the vault-graph DB, serialized to JSON.
//
// The harness reports token counts (bytes / charsPerToken) for both and the
// resulting savings ratio. Run against any indexed vault:
//
//	./bin/vault-graph init --vault <path> --db <db>
//	go test ./eval/... -args -vault <path> -db <db>
//
// A JSON results file is written to eval/results/<date>.json when
// -write-results is set.
package eval

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/felixtorres/vault-graph/internal/store"
)

// charsPerToken is the rough GPT-style ratio used to convert bytes to tokens
// for comparison purposes. Not precise — intentionally — because we compare
// ratios, not absolute numbers.
const charsPerToken = 4

// QueryResult captures one query's cost comparison.
type QueryResult struct {
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	TodayToolCalls   int     `json:"today_tool_calls"`
	TodayBytesRead   int     `json:"today_bytes_read"`
	TodayTokensEst   int     `json:"today_tokens_est"`
	VGToolCalls      int     `json:"vg_tool_calls"`
	VGBytesReturned  int     `json:"vg_bytes_returned"`
	VGTokensEst      int     `json:"vg_tokens_est"`
	TokenReductionX  float64 `json:"token_reduction_x"`
	ToolCallReducedX float64 `json:"tool_call_reduction_x"`
	Notes            string  `json:"notes,omitempty"`
}

// HarnessReport is the aggregated output of one run.
type HarnessReport struct {
	RunAt           time.Time     `json:"run_at"`
	Vault           string        `json:"vault"`
	DB              string        `json:"db"`
	Results         []QueryResult `json:"results"`
	TotalTodayToks  int           `json:"total_today_tokens"`
	TotalVGToks     int           `json:"total_vg_tokens"`
	AggregateReduct float64       `json:"aggregate_reduction_x"`
}

// Query is one named query with both measurement paths.
type Query interface {
	Name() string
	Description() string
	// RunToday simulates an agent answering the query without vault-graph.
	// Returns tool_call_count, total_bytes_read.
	RunToday(vault string) (calls int, bytes int, notes string, err error)
	// RunVaultGraph answers the query via SQL on an indexed vault-graph DB.
	// Returns tool_call_count (typically 1), JSON payload bytes.
	RunVaultGraph(db *store.DB) (calls int, bytes int, notes string, err error)
}

// RunAll executes every query and assembles a HarnessReport.
func RunAll(vault string, db *store.DB, queries []Query) (*HarnessReport, error) {
	report := &HarnessReport{
		RunAt:   time.Now().UTC(),
		Vault:   vault,
		DB:      db.Path(),
		Results: make([]QueryResult, 0, len(queries)),
	}
	for _, q := range queries {
		todayCalls, todayBytes, todayNotes, err := q.RunToday(vault)
		if err != nil {
			return nil, fmt.Errorf("today path for %s: %w", q.Name(), err)
		}
		vgCalls, vgBytes, vgNotes, err := q.RunVaultGraph(db)
		if err != nil {
			return nil, fmt.Errorf("vg path for %s: %w", q.Name(), err)
		}

		todayTokens := todayBytes / charsPerToken
		vgTokens := vgBytes / charsPerToken

		r := QueryResult{
			Name:            q.Name(),
			Description:     q.Description(),
			TodayToolCalls:  todayCalls,
			TodayBytesRead:  todayBytes,
			TodayTokensEst:  todayTokens,
			VGToolCalls:     vgCalls,
			VGBytesReturned: vgBytes,
			VGTokensEst:     vgTokens,
		}
		if vgTokens > 0 {
			r.TokenReductionX = float64(todayTokens) / float64(vgTokens)
		}
		if vgCalls > 0 {
			r.ToolCallReducedX = float64(todayCalls) / float64(vgCalls)
		}

		switch {
		case todayNotes != "" && vgNotes != "":
			r.Notes = todayNotes + " | " + vgNotes
		case todayNotes != "":
			r.Notes = todayNotes
		case vgNotes != "":
			r.Notes = vgNotes
		}

		report.Results = append(report.Results, r)
		report.TotalTodayToks += todayTokens
		report.TotalVGToks += vgTokens
	}
	if report.TotalVGToks > 0 {
		report.AggregateReduct = float64(report.TotalTodayToks) / float64(report.TotalVGToks)
	}
	return report, nil
}

// Marshal pretty-prints the report as JSON.
func (r *HarnessReport) Marshal() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}
