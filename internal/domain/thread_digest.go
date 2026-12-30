package domain

import (
	"cmp"
	"strings"
)

// ThreadCardSummarySetting puts what happened in the whole thread first on its card.
const ThreadCardSummarySetting = "ui.thread_card_summary"

// CleanPaneTailSetting leaves the agent tool's own lines out of the last lines of a pane.
const CleanPaneTailSetting = "ui.pane_tail_clean"

// CardPaneSnapshotSetting falls back to a small live terminal snapshot (@tail) on turn cards
// and expanded cards when no agent response is available yet (default false).
const CardPaneSnapshotSetting = "ui.card_pane_snapshot"

// LiveRefreshSecondsSetting controls how often unfinished turns re-read their agent
// transcript for intermediate (non-final) replies (fallback default: 2s).
const LiveRefreshSecondsSetting = "turns.live_refresh_seconds"

// LastAgentResponse returns the most recent non-empty agent response across newest-first
// turns (preferring agent-authored text over screen captures).
func LastAgentResponse(turns []Record) string {
	fallback := ""
	for _, tr := range turns {
		ans := strings.TrimSpace(AnswerOf(tr))
		if ans == "" {
			continue
		}
		if AnswerFromAgent(tr) {
			return ans
		}
		if fallback == "" {
			fallback = ans
		}
	}
	return fallback
}

const (
	digestAsk    = 60
	digestAnswer = 110
)

// ThreadDigest says what happened in a thread, one Markdown item per turn: what was asked, and
// how the agent's answer begins. It takes the turns newest first, and tells the last n of them
// from the oldest down. It is "" for a thread of one turn, whose own text says it all. It needs
// no model: the answers are those that the agent gave. One that was only read from the screen
// is left out, for nobody knows whether it is an answer.
func ThreadDigest(turns []Record, n int) string {
	if len(turns) < 2 {
		return ""
	}
	var items []string
	for i := min(n, len(turns)) - 1; i >= 0; i-- {
		turn := turns[i]
		ask := firstSentence(cmp.Or(turn.StringProp("prompt"), turn.Title()), digestAsk)
		if ask == "" {
			continue
		}
		item := "- **" + ask + "**"
		if turn.StringProp("captureSource") != FromScreen {
			if answer := firstSentence(AnswerOf(turn), digestAnswer); answer != "" {
				item += " — " + answer
			}
		}
		items = append(items, item)
	}
	return strings.Join(items, "\n")
}

// firstSentence is the first sentence of a Markdown text that is prose, at most limit characters:
// no heading, table, rule or code, and no box of a screen.
func firstSentence(text string, limit int) string {
	fenced, heading := false, ""
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if fenced || line == "" || line[0] == '|' || strings.ContainsAny(line, "─│┃╭╰┌└") || strings.Trim(line, "-=*_ ") == "" {
			continue
		}
		isHeading := line[0] == '#'
		line = strings.TrimSpace(strings.TrimLeft(line, "#>-*•⏺ "))
		line = strings.NewReplacer("**", "", "`", "", "__", "").Replace(line)
		if line == "" {
			continue
		}
		if isHeading {
			heading = cmp.Or(heading, line)
			continue
		}
		return sentenceStart(line, limit)
	}
	return sentenceStart(heading, limit)
}

func sentenceStart(line string, limit int) string {
	for _, end := range []string{". ", "? ", "! "} {
		if at := strings.Index(line, end); at > 0 {
			line = line[:at+1]
		}
	}
	if runes := []rune(line); len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit-1])) + "…"
	}
	return line
}
