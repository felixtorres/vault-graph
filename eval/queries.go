package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/felixtorres/vault-graph/internal/store"
)

// DefaultQueries returns the five PRD Appendix B baseline queries.
func DefaultQueries() []Query {
	return []Query{
		&Q1ProjectStatus{Project: "prxia"},
		&Q2ThematicResearch{Pattern: "(multi-agent|agent.architecture|orchestrat|agentic)"},
		&Q3Backlinks{Target: "personal-website"},
		&Q4WeeklyDaily{WeekPrefix: "2026-04-"},
		&Q5BlastRadius{Project: "db-insight-graph"},
	}
}

// ============================================================
// Q1 — Project status (README + tasks + recent daily mentions)
// ============================================================

type Q1ProjectStatus struct{ Project string }

func (q *Q1ProjectStatus) Name() string { return fmt.Sprintf("Q1:%s-status", q.Project) }
func (q *Q1ProjectStatus) Description() string {
	return fmt.Sprintf("What's the current status of %s — phase, recent work, next step?", q.Project)
}

func (q *Q1ProjectStatus) RunToday(vault string) (int, int, string, error) {
	// ls + 2 reads + grep + 3 daily-note reads = 5 calls.
	total := 0
	for _, rel := range []string{
		fmt.Sprintf("2-Projects/%s/README.md", q.Project),
		fmt.Sprintf("2-Projects/%s/tasks.md", q.Project),
	} {
		if b, err := os.ReadFile(filepath.Join(vault, rel)); err == nil {
			total += len(b)
		}
	}
	recent, err := mostRecentDailyMentions(vault, q.Project, 3)
	if err != nil {
		return 0, 0, "", err
	}
	for _, f := range recent {
		if b, err := os.ReadFile(f); err == nil {
			total += len(b)
		}
	}
	return 2 + 1 + len(recent) + 1, total, fmt.Sprintf("read %d daily mentions", len(recent)), nil
}

func (q *Q1ProjectStatus) RunVaultGraph(db *store.DB) (int, int, string, error) {
	// One subgraph call: the project README + its direct edge endpoints with summaries.
	readmePath := fmt.Sprintf("2-Projects/%s/README.md", q.Project)
	rows, err := db.SQL().Query(`
		WITH center AS (SELECT id FROM nodes WHERE path = ? LIMIT 1)
		SELECT DISTINCT n.path, n.title, n.summary
		FROM nodes n
		WHERE n.id IN (SELECT id FROM center)
		   OR n.id IN (SELECT target_id FROM edges WHERE source_id = (SELECT id FROM center))
		   OR n.id IN (SELECT source_id FROM edges WHERE target_id = (SELECT id FROM center))
		ORDER BY n.path
	`, readmePath)
	if err != nil {
		return 0, 0, "", err
	}
	defer rows.Close()

	payload := []map[string]string{}
	for rows.Next() {
		var path, title, summary string
		if err := rows.Scan(&path, &title, &summary); err != nil {
			return 0, 0, "", err
		}
		payload = append(payload, map[string]string{"path": path, "title": title, "summary": summary})
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return 0, 0, "", err
	}
	return 1, len(b), fmt.Sprintf("subgraph of %d nodes", len(payload)), nil
}

// ============================================================
// Q2 — Thematic research (cross-project pattern match)
// ============================================================

type Q2ThematicResearch struct{ Pattern string }

func (q *Q2ThematicResearch) Name() string        { return "Q2:thematic-research" }
func (q *Q2ThematicResearch) Description() string { return "What have I saved about agent architectures / multi-agent orchestration?" }

func (q *Q2ThematicResearch) RunToday(vault string) (int, int, string, error) {
	// grep -rli + read the top ~10 matching files (what an agent would realistically triage to).
	out, err := exec.Command("grep", "-rli", "-E", q.Pattern, "--include=*.md", vault).Output()
	if err != nil && !exitCodeIs1(err) {
		return 0, 0, "", err
	}
	lines := splitLines(string(out))
	// Triage: drop archive + this project's own repo
	filtered := lines[:0]
	for _, l := range lines {
		if strings.Contains(l, "/5-Archive/") {
			continue
		}
		filtered = append(filtered, l)
	}
	lines = filtered

	sort.Strings(lines)
	// Agent realistically reads 10 of the most promising paths (first alphabetical
	// is a crude proxy for "most promising"; the PRD baseline used a manual pick).
	if len(lines) > 10 {
		lines = lines[:10]
	}

	total := 0
	for _, f := range lines {
		if b, err := os.ReadFile(f); err == nil {
			total += len(b)
		}
	}
	return 1 + len(lines), total, fmt.Sprintf("read %d of matched files", len(lines)), nil
}

func (q *Q2ThematicResearch) RunVaultGraph(db *store.DB) (int, int, string, error) {
	// FTS5 search: return path + title + summary for every match (no body).
	rows, err := db.SQL().Query(`
		SELECT n.path, n.title, n.summary
		FROM nodes_fts fts
		JOIN nodes n ON n.id = fts.rowid
		WHERE nodes_fts MATCH ?
		LIMIT 40
	`, `agent OR orchestration OR "multi-agent" OR agentic`)
	if err != nil {
		return 0, 0, "", err
	}
	defer rows.Close()

	payload := []map[string]string{}
	for rows.Next() {
		var p, t, s string
		if err := rows.Scan(&p, &t, &s); err != nil {
			return 0, 0, "", err
		}
		payload = append(payload, map[string]string{"path": p, "title": t, "summary": s})
	}
	b, _ := json.Marshal(payload)
	return 1, len(b), fmt.Sprintf("%d FTS hits with summaries", len(payload)), nil
}

// ============================================================
// Q3 — Backlinks to a single target
// ============================================================

type Q3Backlinks struct{ Target string }

func (q *Q3Backlinks) Name() string        { return fmt.Sprintf("Q3:%s-backlinks", q.Target) }
func (q *Q3Backlinks) Description() string { return fmt.Sprintf("Which notes reference %s?", q.Target) }

func (q *Q3Backlinks) RunToday(vault string) (int, int, string, error) {
	// grep -rn with 2 lines of context.
	out, err := exec.Command("grep", "-rn", "-C", "2", "--include=*.md", q.Target, vault).Output()
	if err != nil && !exitCodeIs1(err) {
		return 0, 0, "", err
	}
	return 1, len(out), "grep with context", nil
}

func (q *Q3Backlinks) RunVaultGraph(db *store.DB) (int, int, string, error) {
	rows, err := db.SQL().Query(`
		SELECT src.path, src.title, e.section_path, e.context
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE tgt.path LIKE ?
	`, "%"+q.Target+"%")
	if err != nil {
		return 0, 0, "", err
	}
	defer rows.Close()

	type backlink struct {
		SourcePath  string `json:"source"`
		SourceTitle string `json:"title"`
		Section     string `json:"section,omitempty"`
		Context     string `json:"context,omitempty"`
	}
	var payload []backlink
	for rows.Next() {
		var bl backlink
		if err := rows.Scan(&bl.SourcePath, &bl.SourceTitle, &bl.Section, &bl.Context); err != nil {
			return 0, 0, "", err
		}
		payload = append(payload, bl)
	}
	b, _ := json.Marshal(payload)
	return 1, len(b), fmt.Sprintf("%d backlinks with section path", len(payload)), nil
}

// ============================================================
// Q4 — This-week daily notes
// ============================================================

type Q4WeeklyDaily struct{ WeekPrefix string } // e.g. "2026-04-"

func (q *Q4WeeklyDaily) Name() string        { return "Q4:weekly-daily" }
func (q *Q4WeeklyDaily) Description() string { return "Summarize this week's daily notes (Mon–Sun)." }

func (q *Q4WeeklyDaily) RunToday(vault string) (int, int, string, error) {
	pattern := filepath.Join(vault, "1-Daily", q.WeekPrefix+"??.md")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return 0, 0, "", err
	}
	sort.Strings(matches)
	// Last 7 entries (one week)
	if len(matches) > 7 {
		matches = matches[len(matches)-7:]
	}
	total := 0
	for _, f := range matches {
		if b, err := os.ReadFile(f); err == nil {
			total += len(b)
		}
	}
	return 1 + len(matches), total, fmt.Sprintf("glob + %d reads", len(matches)), nil
}

func (q *Q4WeeklyDaily) RunVaultGraph(db *store.DB) (int, int, string, error) {
	rows, err := db.SQL().Query(`
		SELECT path, title, body
		FROM nodes
		WHERE type = 'note' AND path LIKE ?
		ORDER BY path DESC
		LIMIT 7
	`, "1-Daily/"+q.WeekPrefix+"%.md")
	if err != nil {
		return 0, 0, "", err
	}
	defer rows.Close()

	payload := []map[string]string{}
	for rows.Next() {
		var p, t, body string
		if err := rows.Scan(&p, &t, &body); err != nil {
			return 0, 0, "", err
		}
		payload = append(payload, map[string]string{"path": p, "title": t, "body": body})
	}
	b, _ := json.Marshal(payload)
	return 1, len(b), fmt.Sprintf("%d daily notes returned", len(payload)), nil
}

// ============================================================
// Q5 — Archive blast radius (all references to a project)
// ============================================================

type Q5BlastRadius struct{ Project string }

func (q *Q5BlastRadius) Name() string        { return fmt.Sprintf("Q5:%s-blast-radius", q.Project) }
func (q *Q5BlastRadius) Description() string { return fmt.Sprintf("About to archive %s — what else needs updating?", q.Project) }

func (q *Q5BlastRadius) RunToday(vault string) (int, int, string, error) {
	// Realistic agent: grep, then read the top ~5 likely-to-update files (indices, READMEs).
	out, err := exec.Command("grep", "-rl", "--include=*.md", q.Project, vault).Output()
	if err != nil && !exitCodeIs1(err) {
		return 0, 0, "", err
	}
	files := splitLines(string(out))
	// Exclude own project dir and archive.
	filtered := files[:0]
	ownDir := "/2-Projects/" + q.Project + "/"
	for _, f := range files {
		if strings.Contains(f, ownDir) || strings.Contains(f, "/5-Archive/") {
			continue
		}
		filtered = append(filtered, f)
	}
	files = filtered

	total := 0
	// Agent would grep-context + read ~5 key files for decision
	contextOut, _ := exec.Command("grep", "-rn", "-C", "1", "--include=*.md", q.Project, vault).Output()
	total += len(contextOut)
	sort.Strings(files)
	readSet := files
	if len(readSet) > 5 {
		readSet = readSet[:5]
	}
	for _, f := range readSet {
		if b, err := os.ReadFile(f); err == nil {
			total += len(b)
		}
	}
	return 1 + 1 + len(readSet), total, fmt.Sprintf("grep + context-grep + %d reads", len(readSet)), nil
}

func (q *Q5BlastRadius) RunVaultGraph(db *store.DB) (int, int, string, error) {
	// Backlinks to any node in the project folder, with section path + snippet.
	rows, err := db.SQL().Query(`
		SELECT src.path, src.title, e.section_path, e.context
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE tgt.path LIKE ?
		  AND src.path NOT LIKE ?
		  AND src.path NOT LIKE ?
	`, "2-Projects/"+q.Project+"/%", "2-Projects/"+q.Project+"/%", "5-Archive/%")
	if err != nil {
		return 0, 0, "", err
	}
	defer rows.Close()

	type ref struct {
		Path    string `json:"source"`
		Title   string `json:"title"`
		Section string `json:"section,omitempty"`
		Context string `json:"context,omitempty"`
	}
	var payload []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.Path, &r.Title, &r.Section, &r.Context); err != nil {
			return 0, 0, "", err
		}
		payload = append(payload, r)
	}
	b, _ := json.Marshal(payload)
	return 1, len(b), fmt.Sprintf("%d external references with section granularity", len(payload)), nil
}

// ============================================================
// helpers
// ============================================================

// mostRecentDailyMentions returns absolute paths of the N most-recent
// 1-Daily/YYYY-MM-DD.md files that contain pattern.
func mostRecentDailyMentions(vault, pattern string, n int) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(vault, "1-Daily", "????-??-??.md"))
	if err != nil {
		return nil, err
	}
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	var hits []string
	for _, f := range matches {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if strings.Contains(string(b), pattern) {
			hits = append(hits, f)
			if len(hits) >= n {
				break
			}
		}
	}
	return hits, nil
}

func splitLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// exitCodeIs1 is true when err represents an *exec.ExitError with status 1.
// grep returns 1 when there are no matches; we treat that as empty, not error.
func exitCodeIs1(err error) bool {
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode() == 1
	}
	return false
}
