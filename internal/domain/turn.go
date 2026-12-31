package domain

import (
	"slices"
	"strings"
)

const (
	TurnInitiatedByOwner    = "owner"
	TurnInitiatedByAgent    = "agent"
	TurnInitiatedByPipeline = "pipeline"
	TurnInitiatedBySystem   = "system"
)

// TurnInitiatedByFromOrigin maps a context origin or message sender label to a canonical turn.initiatedBy value.
func TurnInitiatedByFromOrigin(origin string) string {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return ""
	}
	if trimmed == OriginWebPage || strings.EqualFold(trimmed, "You") || strings.EqualFold(trimmed, TurnInitiatedByOwner) || strings.EqualFold(trimmed, "app.send") {
		return TurnInitiatedByOwner
	}
	lower := strings.ToLower(trimmed)
	if lower == "pipeline" || lower == "queue" || strings.HasPrefix(lower, "pipeline") || strings.HasPrefix(lower, "release") {
		return TurnInitiatedByPipeline
	}
	if lower == "mabuchii" || lower == "daemon" || lower == "system" || strings.HasPrefix(lower, "schedule") || strings.HasPrefix(lower, "rule") {
		return TurnInitiatedBySystem
	}
	return ""
}

// TurnInitiatedByForPane infers who initiates turns on pane when no explicit caller context is available.
func TurnInitiatedByForPane(pane Record) string {
	if strings.TrimSpace(pane.StringProp("runId")) != "" ||
		strings.TrimSpace(pane.StringProp("pipelineId")) != "" ||
		strings.TrimSpace(pane.StringProp("stepId")) != "" {
		return TurnInitiatedByPipeline
	}
	for _, tag := range RecordStringSlice(pane.Props["tags"]) {
		switch strings.ToLower(strings.TrimSpace(tag)) {
		case "pipeline", "release", "repair", "automated":
			return TurnInitiatedByPipeline
		}
	}
	lowerTitle := strings.ToLower(strings.TrimSpace(pane.Title()))
	hasAutoTitle := slices.ContainsFunc([]string{"repair ", "repair/", "release ", "pipeline ", "drain ", "check-in"}, func(tok string) bool {
		return strings.Contains(lowerTitle, tok)
	})
	if hasAutoTitle {
		return TurnInitiatedByPipeline
	}
	if strings.TrimSpace(pane.StringProp("parentId")) != "" {
		return TurnInitiatedByAgent
	}
	return TurnInitiatedByOwner
}

// IsLegacyAutomatedTurn reports whether a pre-migration turn (missing initiatedBy) came from an automated source or pane.
func IsLegacyAutomatedTurn(turn, pane Record) bool {
	if strings.EqualFold(strings.TrimSpace(turn.StringProp("role")), "system") {
		return true
	}
	if by := TurnInitiatedByFromOrigin(turn.StringProp("source")); by != "" && by != TurnInitiatedByOwner {
		return true
	}
	if pane.ID != "" && TurnInitiatedByForPane(pane) != TurnInitiatedByOwner {
		return true
	}
	return false
}

// UnfinishedStatus reports whether a turn or pane status means work is still open.
func UnfinishedStatus(status string) bool {
	switch status {
	case "working", "running", "queued", "needs_input":
		return true
	}
	return false
}

// TurnStatus is the status a pane's newest turn takes when its pane reports paneStatus.
func TurnStatus(current, paneStatus string, exitCode int) string {
	switch paneStatus {
	case "running":
		return "working"
	case "needs_input", "done", "failed":
		return paneStatus
	case "idle":
		// A question stays open while the pane sits still.
		if UnfinishedStatus(current) && current != "needs_input" {
			return "answered"
		}
	case "exited":
		if current == "answered" || current == "done" {
			return current
		}
		switch exitCode {
		case 0, -1, 129, 130, 143: // clean, unknown, or closed by a signal
			return "done"
		}
		return "failed"
	}
	return current
}

// NewestTurns returns the latest created turn of each pane, by pane ID.
func NewestTurns(turns []Record) map[string]Record {
	newest := map[string]Record{}
	for _, tr := range turns {
		pane := tr.StringProp("paneId")
		if pane == "" {
			continue
		}
		best, seen := newest[pane]
		if !seen || tr.CreatedAt.After(best.CreatedAt) || (tr.CreatedAt.Equal(best.CreatedAt) && tr.ID > best.ID) {
			newest[pane] = tr
		}
	}
	return newest
}

// TurnTexts is a turn's prompt and answer. All that sorts or shows turns by topic reads them
// here. The copies of a turn that pages get, and those of turntext.Whole, have the text of the
// agent's file; the stored record may have less.
func TurnTexts(turn Record) (prompt, response string) {
	return turn.StringProp("prompt"), turn.StringProp("response")
}

// TurnText is one of the two texts: "prompt" or "response".
func TurnText(turn Record, which string) string {
	prompt, response := TurnTexts(turn)
	if which == "response" {
		return response
	}
	return prompt
}

// SaidText is a turn's text without any continuation marker or note of who sent it.
func SaidText(turn Record) string {
	text := strings.TrimSpace(TurnText(turn, "prompt"))
	if stripped, ok := StripContinuedPrefix(text); ok {
		text = stripped
	}
	if strings.HasPrefix(text, "[From ") {
		if _, rest, ok := strings.Cut(text, "]"); ok {
			text = strings.TrimSpace(rest)
		}
	}
	return WithoutOffLimitsNote(text)
}
