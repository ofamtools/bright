package domain

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// PromptStripPhrasesSetting is the newline-separated list of noise phrases stripped from
// prompts sent to agents or pasted into panes and composers. Empty disables stripping.
const PromptStripPhrasesSetting = "prompt.strip_phrases"

// ParsePromptStripPhrases parses a newline-separated setting value into unique, non-empty
// phrases ordered longest-first so overlapping phrases strip cleanly.
func ParsePromptStripPhrases(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	norm := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(raw)
	seen := map[string]bool{}
	var out []string
	for line := range strings.SplitSeq(norm, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b string) int {
		return cmp.Compare(len(b), len(a))
	})
	return out
}

// StripPromptPhrases removes every occurrence of any configured non-empty phrase from text,
// drops any line left empty/whitespace-only by the removal, and trims all leading whitespace
// left at the front of the prompt. If no non-empty phrase matches, text is returned unchanged.
func StripPromptPhrases(text string, phrases []string) string {
	if text == "" || len(phrases) == 0 {
		return text
	}
	var multi, single []string
	matched := false
	for _, p := range phrases {
		if p == "" {
			continue
		}
		if strings.Contains(text, p) {
			matched = true
		}
		if strings.ContainsAny(p, "\r\n") {
			multi = append(multi, p)
		} else {
			single = append(single, p)
		}
	}
	if !matched {
		return text
	}
	sortLongestFirst := func(items []string) {
		if len(items) > 1 {
			slices.SortStableFunc(items, func(a, b string) int {
				return cmp.Compare(len(b), len(a))
			})
		}
	}
	sortLongestFirst(multi)
	sortLongestFirst(single)

	work := text
	for _, p := range multi {
		work = strings.ReplaceAll(work, p, "")
	}

	type rawLine struct {
		content string
		sep     string
	}
	var kept []rawLine
	for i := 0; i < len(work); {
		start := i
		for i < len(work) && work[i] != '\n' && work[i] != '\r' {
			i++
		}
		content := work[start:i]
		sepStart := i
		if i < len(work) {
			if work[i] == '\r' && i+1 < len(work) && work[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		}
		sep := work[sepStart:i]

		lineMatched := false
		cleaned := content
		for _, p := range single {
			if strings.Contains(cleaned, p) {
				lineMatched = true
				cleaned = strings.ReplaceAll(cleaned, p, "")
			}
		}
		if lineMatched && strings.TrimSpace(cleaned) == "" {
			// Drop the entire noise line; if it was the final line with no trailing separator,
			// also drop the preceding line's separator that only separated this noise line.
			if sep == "" && len(kept) > 0 {
				kept[len(kept)-1].sep = ""
			}
			continue
		}
		kept = append(kept, rawLine{content: cleaned, sep: sep})
	}

	var b strings.Builder
	b.Grow(len(work))
	for _, ln := range kept {
		b.WriteString(ln.content)
		b.WriteString(ln.sep)
	}
	return strings.TrimLeftFunc(b.String(), unicode.IsSpace)
}
