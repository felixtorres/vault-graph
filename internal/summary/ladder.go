// Package summary implements the extraction ladder from PRD §4.2.1.
//
// Summary quality is load-bearing for thematic queries (see PRD Appendix B,
// Q2). This ladder tries each layer in order; the first to produce
// non-empty, non-degenerate text wins.
//
//  1. frontmatter.description (if present)
//  2. First paragraph of `## TL;DR` section (if present)
//  3. First paragraph after H1, truncated at maxChars on sentence boundary
//  4. Title-only fallback
package summary

// Extract runs the ladder and returns a summary.
// See DEV_PLAN step 4 for acceptance criteria.
func Extract(frontmatter map[string]any, body string, title string, maxChars int) string {
	// TODO: DEV_PLAN step 4
	return ""
}
