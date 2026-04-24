package query

import (
	"encoding/json"
	"strings"
)

// charsPerToken is the byte-to-token approximation used for Options.MaxTokens.
// 4 matches the GPT-family rule-of-thumb; exact counts differ per tokenizer,
// but this is accurate enough for budget-fitting purposes.
const charsPerToken = 4

// estimateTokens JSON-encodes v and returns bytes/charsPerToken. Errors
// fall back to 0 so a serialization bug never blocks the query.
func estimateTokens(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b) / charsPerToken
}

// trimContextToBudget shortens summaries and, as a last resort, drops
// low-priority nodes from res so its estimated token count fits the
// budget. The center node and its summary are preserved; nodes are
// dropped from the tail (sorted alphabetically by path).
//
// No-op when budget <= 0 or the result already fits.
func trimContextToBudget(res *ContextResult, budget int) {
	if res == nil || budget <= 0 {
		return
	}
	if estimateTokens(res) <= budget {
		return
	}

	// Ladder: progressively shorter summaries on non-center nodes.
	for _, cap := range []int{200, 100, 50} {
		for i := range res.Nodes {
			if res.Nodes[i].Path == res.Center.Path {
				continue
			}
			res.Nodes[i].Summary = truncateSummary(res.Nodes[i].Summary, cap)
		}
		if estimateTokens(res) <= budget {
			return
		}
	}

	// Drop summaries entirely on non-center nodes.
	for i := range res.Nodes {
		if res.Nodes[i].Path == res.Center.Path {
			continue
		}
		res.Nodes[i].Summary = ""
	}
	if estimateTokens(res) <= budget {
		return
	}

	// Last resort: trim the node list from the tail, keeping the center.
	// Rebuild the edge list each iteration so edges never reference dropped nodes.
	keep := make(map[string]bool, len(res.Nodes))
	for _, n := range res.Nodes {
		keep[n.Path] = true
	}
	for len(res.Nodes) > 1 && estimateTokens(res) > budget {
		// Drop the last non-center node.
		for i := len(res.Nodes) - 1; i >= 0; i-- {
			if res.Nodes[i].Path != res.Center.Path {
				delete(keep, res.Nodes[i].Path)
				res.Nodes = append(res.Nodes[:i], res.Nodes[i+1:]...)
				break
			}
		}
		filtered := res.Edges[:0]
		for _, e := range res.Edges {
			if keep[e.FromPath] && keep[e.ToPath] {
				filtered = append(filtered, e)
			}
		}
		res.Edges = filtered
	}
}

// truncateSummary shortens s to at most max bytes, cutting at the latest
// sentence boundary in the window. When no boundary is found, hard-cuts
// and appends an ellipsis, keeping total length <= max.
func truncateSummary(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := s[:max]
	for i := len(cut) - 1; i >= 0; i-- {
		c := cut[i]
		if c == '.' || c == '!' || c == '?' {
			return strings.TrimSpace(cut[:i+1])
		}
	}
	const ellipsis = "…"
	if max > len(ellipsis) {
		return strings.TrimSpace(cut[:max-len(ellipsis)]) + ellipsis
	}
	return strings.TrimSpace(cut)
}
