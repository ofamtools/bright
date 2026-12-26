package domain

import "strings"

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

// SaidText is a turn's text without the note of who sent it.
func SaidText(turn Record) string {
	text := strings.TrimSpace(TurnText(turn, "prompt"))
	if strings.HasPrefix(text, "[From ") {
		if _, rest, ok := strings.Cut(text, "]"); ok {
			text = strings.TrimSpace(rest)
		}
	}
	return WithoutOffLimitsNote(text)
}
