// Package promptbank unifies saved prompts and voice dictations into a single
// reusable bank and builds picker items for sending prompts/dictations anywhere
// and choosing re-dispatch modes for already-dispatched tasks.
package promptbank

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

// RecordActionID is the synthetic picker item ID that launches a new dictation recording.
const RecordActionID = "__record_dictation__"

// PaneOption describes one live target pane in a destination picker.
type PaneOption struct {
	ID      string
	Title   string
	Harness string
	Status  string
}

// MergeRecords returns all non-archived prompt records followed by any non-archived
// dictation records not already mirrored by a prompt.
func MergeRecords(prompts, dictations []domain.Record) []domain.Record {
	seenDict, seenPrompt := map[string]bool{}, map[string]bool{}
	out := make([]domain.Record, 0, len(prompts)+len(dictations))
	for _, r := range prompts {
		if r.BoolProp("archived") {
			continue
		}
		seenPrompt[r.ID] = true
		if did := strings.TrimSpace(r.StringProp("dictationId")); did != "" {
			seenDict[did] = true
		}
		out = append(out, r)
	}
	for _, d := range dictations {
		if d.BoolProp("archived") || seenDict[d.ID] {
			continue
		}
		if pid := strings.TrimSpace(d.StringProp("promptId")); pid != "" && seenPrompt[pid] {
			continue
		}
		out = append(out, d)
	}
	return out
}

// DictationPromptProps returns the record properties used to mirror a saved
// dictation into the Saved Prompts bank.
func DictationPromptProps(rec domain.Record, transcript, projectID string) map[string]any {
	props := map[string]any{
		"title": rec.Title(), "body": transcript, "category": "general", "scopeKind": "general",
		"source": "dictation", "dictationId": rec.ID, "tags": []string{"dictation"},
	}
	if projectID != "" {
		props["projectId"] = projectID
	}
	return props
}

// PickerItems constructs unified picker items for saved prompts and voice dictations.
func PickerItems(prompts, dictations []domain.Record, starred func(domain.Record) bool, includeRecord bool) ([]picker.Item, map[string]domain.Record) {
	merged := MergeRecords(prompts, dictations)
	byID := make(map[string]domain.Record, len(merged))
	items := make([]picker.Item, 0, len(merged)+1)
	if includeRecord {
		items = append(items, picker.Item{
			ID: RecordActionID, Label: "🎙 Record new dictation…", Badge: "🎙 new",
			Detail: "Record voice, save automatically to the bank, and send to the current target", Color: "emerald",
		})
	}
	for _, rec := range merged {
		id := rec.Ref().String()
		byID[id] = rec
		body := strings.Join(strings.Fields(domain.PromptText(rec)), " ")
		badge, col, icon := cmp.Or(rec.StringProp("category"), "prompt"), "violet", "✦"
		if domain.IsDictationPrompt(rec) {
			badge, col, icon = "🎙 dictation", "emerald", "🎙"
		} else if badge == "summarize" {
			col, icon = "cyan", "◈"
		} else if badge == "review" {
			col = "amber"
		}
		if starred != nil && starred(rec) {
			badge = "★ " + badge
		}
		items = append(items, picker.Item{ID: id, Label: icon + " " + rec.Title(), Badge: badge, Detail: trimRunes(body, 58), Color: col})
	}
	return items, byID
}

// PaneItems builds picker items for selecting a target live pane.
func PaneItems(panes []PaneOption, detail string) []picker.Item {
	items := make([]picker.Item, 0, len(panes))
	for _, p := range panes {
		d := cmp.Or(detail, p.Status, "running")
		items = append(items, picker.Item{
			ID: p.ID, Label: cmp.Or(p.Title, p.ID),
			Badge: cmp.Or(p.Harness, "pane"), Detail: d, Color: "violet",
		})
	}
	return items
}

// DestinationItems builds delivery targets (live panes + clipboard/register) when
// neither a textbox nor a pane is currently focused.
func DestinationItems(panes []PaneOption) []picker.Item {
	items := make([]picker.Item, 0, len(panes)+1)
	for _, p := range panes {
		items = append(items, picker.Item{
			ID: "pane:" + p.ID, Label: cmp.Or(p.Title, p.ID),
			Badge: cmp.Or(p.Harness, "pane"), Detail: "Send directly to live pane", Color: "violet",
		})
	}
	return append(items, picker.Item{
		ID: "clipboard", Label: "Copy to clipboard & register",
		Badge: "copy", Detail: "Paste anywhere", Color: "emerald",
	})
}

// SendHint describes where a picked prompt or dictation will be delivered.
func SendHint(textLabel, paneLabel string) string {
	if textLabel != "" {
		return "Insert into " + textLabel + " (or record a new dictation)"
	}
	if paneLabel != "" {
		return "Send directly to focused pane " + paneLabel
	}
	return "Send to clipboard/pane or record a new dictation"
}

// RedispatchItems returns the two explicit choices when re-dispatching a task
// that already has an active agent pane.
func RedispatchItems(peerLabel string) []picker.Item {
	peer := cmp.Or(strings.TrimSpace(peerLabel), "active agent")
	return []picker.Item{
		{ID: "notify", Label: "✉ Notify active agent · " + peer, Badge: "notify", Detail: "Tell the active agent there are new/updated tasks to review", Color: "cyan"},
		{ID: "spawn", Label: "✦ Spawn new agent & coordinate", Badge: "spawn", Detail: "Start a new pane for the new tasks and inform " + peer, Color: "violet"},
	}
}

func trimRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:max(1, maxLen-1)]) + "…"
}
