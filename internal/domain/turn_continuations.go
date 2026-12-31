package domain

import (
	"cmp"
	"slices"
	"strings"
)

const (
	// TurnParentIDProp links a continuation sub-turn back to its root turn ID.
	TurnParentIDProp = "parentId"
	// TurnPhaseProp records where a turn sits in a continuation chain.
	TurnPhaseProp = "turnPhase"
	// TurnReplyIndexProp orders continuation sub-turns within a chain (root=0, children=1..N).
	TurnReplyIndexProp = "replyIndex"

	TurnPhaseSingle = "single"
	TurnPhaseStart  = "start"
	TurnPhaseUpdate = "update"
	TurnPhaseEnd    = "end"

	// TurnContinuedPrefix is prepended to the duplicated prompt of continuation sub-turns.
	TurnContinuedPrefix = "==CONTINUED=="

	// TurnSplitContinuationsSetting splits multi-reply continuations into linked child turns
	// when true (default), or falls back to legacy JoinAnswers concatenation when false.
	TurnSplitContinuationsSetting = "signals.turn_split_continuations"
	// TurnThreadAccordionSetting collapses intermediate split sub-turns into expandable
	// accordion rows between the original prompt and final response when true.
	TurnThreadAccordionSetting = "turns.thread_accordion_view"
)

// FormatContinuedPrompt prepends ==CONTINUED== cleanly above origPrompt.
// It is idempotent and never double-prepends the marker.
func FormatContinuedPrompt(origPrompt string) string {
	stripped, _ := StripContinuedPrefix(origPrompt)
	stripped = strings.TrimSpace(stripped)
	if stripped == "" {
		return TurnContinuedPrefix
	}
	return TurnContinuedPrefix + "\n" + stripped
}

// StripContinuedPrefix removes a leading ==CONTINUED== marker line or prefix from prompt
// and reports whether one was present.
func StripContinuedPrefix(prompt string) (stripped string, continued bool) {
	trimmed := strings.TrimSpace(prompt)
	rest, ok := strings.CutPrefix(trimmed, TurnContinuedPrefix)
	if !ok {
		return prompt, false
	}
	if rest != "" && rest[0] != '\n' && rest[0] != '\r' && rest[0] != ' ' && rest[0] != '\t' {
		return prompt, false
	}
	return strings.TrimLeft(rest, " \t\r\n"), true
}

// TurnRootID returns the root turn ID of rec: parentId if set, else rec.ID.
func TurnRootID(rec Record) string {
	return cmp.Or(strings.TrimSpace(rec.StringProp(TurnParentIDProp)), rec.ID)
}

// TurnPhase returns the normalized turnPhase property of rec.
func TurnPhase(rec Record) string {
	return strings.TrimSpace(rec.StringProp(TurnPhaseProp))
}

// TurnReplyIndex returns the 1-based replyIndex of a continuation sub-turn (0 for root/single).
func TurnReplyIndex(rec Record) int {
	return rec.IntProp(TurnReplyIndexProp)
}

// TurnChain returns every turn in turns sharing TurnRootID with focus, sorted chronologically
// with the root turn first, then by CreatedAt, replyIndex, and ID.
func TurnChain(turns []Record, focus Record) []Record {
	rootID := TurnRootID(focus)
	if rootID == "" {
		return nil
	}
	var chain []Record
	seen := make(map[string]bool, len(turns)+1)
	for _, tr := range turns {
		if TurnRootID(tr) != rootID || tr.ID == "" || seen[tr.ID] {
			continue
		}
		seen[tr.ID] = true
		chain = append(chain, tr)
	}
	if focus.ID != "" && !seen[focus.ID] {
		chain = append(chain, focus)
	}
	slices.SortStableFunc(chain, func(a, b Record) int {
		aRoot, bRoot := a.ID == rootID, b.ID == rootID
		if aRoot != bRoot {
			if aRoot {
				return -1
			}
			return 1
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		if c := cmp.Compare(TurnReplyIndex(a), TurnReplyIndex(b)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return chain
}
