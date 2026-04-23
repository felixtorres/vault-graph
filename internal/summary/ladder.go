// Package summary implements the extraction ladder from PRD §4.2.1.
//
// Summary quality is load-bearing for thematic queries (see PRD Appendix B,
// Q2). This ladder tries each layer in order; the first to produce
// non-empty, non-degenerate text wins.
//
//  1. frontmatter.description (if present and non-empty)
//  2. First paragraph of `## TL;DR` section (if present)
//  3. First paragraph after H1, truncated at maxChars on sentence boundary
//  4. Title-only fallback
package summary

import (
	"regexp"
	"strings"
)

// DefaultMaxChars caps layer 2 and 3 summaries at a conservative length.
// 280 keeps a summary fitting comfortably in one tweet-equivalent line of
// context for the agent while leaving room for the first meaningful sentence.
const DefaultMaxChars = 280

var (
	frontmatterRe = regexp.MustCompile(`(?s)\A\s*---\s*\n.*?\n---\s*(?:\r?\n)`)
	tldrHeadingRe = regexp.MustCompile(`(?m)^##\s+TL;DR\s*:?\s*$`)
	h1Re          = regexp.MustCompile(`(?m)^#\s+.+$`)
)

// Extract runs the ladder and returns a summary.
//
// maxChars <= 0 uses DefaultMaxChars. Layer 1 (frontmatter.description) is
// never truncated — the author wrote it as a summary and should control the
// length.
func Extract(frontmatter map[string]any, body, title string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = DefaultMaxChars
	}

	if v, ok := frontmatter["description"]; ok {
		if s, ok := v.(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
	}

	body = stripFrontmatter(body)

	if s := firstParagraphOfSection(body, tldrHeadingRe); s != "" {
		return truncateOnSentence(s, maxChars)
	}

	if s := firstParagraphAfterH1(body); s != "" {
		return truncateOnSentence(s, maxChars)
	}

	return title
}

// stripFrontmatter removes a leading `--- ... ---` YAML block, if present.
func stripFrontmatter(body string) string {
	return frontmatterRe.ReplaceAllString(body, "")
}

// firstParagraphOfSection finds a heading matching headingRe and returns
// the first non-empty paragraph beneath it.
func firstParagraphOfSection(body string, headingRe *regexp.Regexp) string {
	loc := headingRe.FindStringIndex(body)
	if loc == nil {
		return ""
	}
	return firstParagraph(body[loc[1]:])
}

// firstParagraphAfterH1 finds the first H1 and returns the paragraph after
// it. If there's no H1, it returns the first paragraph of the body.
func firstParagraphAfterH1(body string) string {
	loc := h1Re.FindStringIndex(body)
	if loc == nil {
		return firstParagraph(body)
	}
	return firstParagraph(body[loc[1]:])
}

// firstParagraph returns the first non-empty paragraph from text, joined on
// spaces. A paragraph ends at a blank line or at the next heading.
func firstParagraph(text string) string {
	text = strings.TrimLeft(text, "\n")
	var sb strings.Builder
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if line == "" {
			if sb.Len() > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			break
		}
		if sb.Len() > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(strings.TrimSpace(line))
	}
	return sb.String()
}

// truncateOnSentence shortens s to at most maxChars, preferring to cut at
// the latest sentence terminator (., !, ?) within the window. When no
// terminator is found, it hard-cuts and appends an ellipsis, keeping the
// total byte length ≤ maxChars.
func truncateOnSentence(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	cut := s[:maxChars]
	for i := len(cut) - 1; i >= 0; i-- {
		c := cut[i]
		if c == '.' || c == '!' || c == '?' {
			return strings.TrimSpace(cut[:i+1])
		}
	}
	const ellipsis = "…" // 3 bytes in UTF-8
	if maxChars > len(ellipsis) {
		return strings.TrimSpace(cut[:maxChars-len(ellipsis)]) + ellipsis
	}
	return strings.TrimSpace(cut)
}
