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

// resolveWikilink resolves w against the stem index.
//
// Policy:
//  1. If RawTarget ends in `.md` and matches a vault path exactly (case-
//     insensitive), return Matched against that path.
//  2. Look up the basename stem. Single candidate → Matched. No candidates
//     → Stub.
//  3. Multiple candidates and RawTarget contains `/`: prefer a candidate
//     whose path starts with the RawTarget prefix. If none, return
//     Ambiguous with the full candidate list.
//  4. Multiple candidates and no `/`: return Ambiguous.
func (idx stemIndex) resolveWikilink(w parser.Wikilink) graph.ResolveResult {
	result := graph.ResolveResult{
		RawTarget:     w.RawTarget,
		HeadingAnchor: w.HeadingAnchor,
		BlockID:       w.BlockID,
		IsEmbed:       w.IsEmbed,
	}

	raw := w.RawTarget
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
		result.Status = graph.StatusAmbiguous
		result.Candidates = append([]string(nil), candidates...)
	}
	return result
}
