package domain

import "strings"

// BuildTurnSummary produces a concise, deterministic multi-line summary (up to 3 lines)
// from a turn's prompt and response/tail output. Used by both debounced auto-summarization
// (write-once on turn completion) and explicit user-triggered `turn.summarize` refreshes.
func BuildTurnSummary(tr Record, fallbackTail []string) string {
	prompt := firstMeaningfulLine(tr.StringProp("prompt"))
	respLines := meaningfulLines(tr.StringProp("response"))
	if len(respLines) == 0 {
		for _, l := range fallbackTail {
			if t := strings.TrimSpace(l); t != "" {
				respLines = append(respLines, t)
			}
		}
	}

	var out []string
	if prompt != "" {
		out = append(out, trimLine(prompt, 120))
	}
	if len(respLines) > 0 {
		// Keep up to 2 concise outcome lines from the end of the response.
		start := max(0, len(respLines)-2)
		for _, rl := range respLines[start:] {
			trimmed := trimLine(rl, 120)
			if trimmed != "" && (len(out) == 0 || trimmed != out[0]) {
				out = append(out, trimmed)
			}
		}
	}
	if len(out) == 0 {
		return trimLine(tr.Title(), 120)
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return strings.Join(out, "\n")
}

func firstMeaningfulLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func meaningfulLines(s string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func trimLine(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}
