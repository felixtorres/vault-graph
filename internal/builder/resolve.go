package builder

import (
	"path/filepath"
	"strings"

	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/felixtorres/vault-graph/internal/parser"
)

// stemIndex maps lowercase filename stems to the vault-relative paths that
// share that stem. A stem is the filename without the ".md" extension.
type stemIndex map[string][]string

// buildStemIndex indexes every vault path by its basename stem for O(1)
// wikilink resolution lookups.
func buildStemIndex(paths []string) stemIndex {
	idx := make(stemIndex, len(paths))
	for _, p := range paths {
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(p), ".md"))
		idx[stem] = append(idx[stem], p)
	}
	return idx
}

// resolveWikilink resolves w against the stem index, using sourcePath as
// disambiguation context for basename collisions.
//
// Policy:
//  1. Normalize the raw target — drop backslashes (common mistake: users
//     escape dots like `[[foo\.md]]`) before any matching.
//  2. If the normalized target ends in `.md` and matches a vault path
//     exactly (case-insensitive), return Matched.
//  3. Look up the basename stem. Single candidate → Matched. No candidates
//     → Stub.
//  4. Multiple candidates and RawTarget contains `/`: prefer a candidate
//     whose path starts with the RawTarget prefix.
//  5. Multiple candidates and sourcePath is non-empty: prefer a candidate
//     in the same directory as the source.
//  6. Otherwise → Ambiguous with the full candidate list.
func (idx stemIndex) resolveWikilink(w parser.Wikilink, sourcePath string) graph.ResolveResult {
	result := graph.ResolveResult{
		RawTarget:     w.RawTarget,
		HeadingAnchor: w.HeadingAnchor,
		BlockID:       w.BlockID,
		IsEmbed:       w.IsEmbed,
	}

	// Normalize: drop backslashes ("escaped dot" mistake in Obsidian wikilinks).
	raw := strings.ReplaceAll(w.RawTarget, `\`, "")
	rawLower := strings.ToLower(raw)

	// Exact-path match (raw ends in .md).
	if strings.HasSuffix(rawLower, ".md") {
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(rawLower), ".md"))
		for _, candidate := range idx[stem] {
			if strings.EqualFold(candidate, raw) {
				result.Status = graph.StatusMatched
				result.ResolvedPath = candidate
				return result
			}
		}
	}

	// Stem-based lookup.
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(rawLower), ".md"))
	candidates := idx[stem]

	switch len(candidates) {
	case 0:
		result.Status = graph.StatusStub
	case 1:
		result.Status = graph.StatusMatched
		result.ResolvedPath = candidates[0]
	default:
		// With a slash in raw, prefer candidate whose path starts with it.
		if strings.Contains(raw, "/") {
			prefix := rawLower
			if !strings.HasSuffix(prefix, ".md") {
				prefix = prefix + ".md"
			}
			for _, c := range candidates {
				if strings.EqualFold(c, prefix) {
					result.Status = graph.StatusMatched
					result.ResolvedPath = c
					return result
				}
			}
		}
		// Same-directory preference (dogfood finding: cross-project
		// collisions like README.md / PRD.md / tasks.md are nearly always
		// meant to be the one adjacent to the source note).
		if sourcePath != "" {
			sourceDir := filepath.ToSlash(filepath.Dir(sourcePath))
			for _, c := range candidates {
				if filepath.ToSlash(filepath.Dir(c)) == sourceDir {
					result.Status = graph.StatusMatched
					result.ResolvedPath = c
					return result
				}
			}
		}
		result.Status = graph.StatusAmbiguous
		result.Candidates = append([]string(nil), candidates...)
	}
	return result
}
