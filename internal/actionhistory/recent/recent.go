// Package recent is the action history as a window of Mabuchii uses it: the picker of recent
// actions, and doing one of them again in that window.
package recent

import (
	"cmp"
	"context"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/actionhistory/mark"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
)

// Window is what the history needs of the window that it is shown in.
type Window struct {
	Open       func(title, hint string, items []picker.Item, onSelect func(picker.Item))
	Status     func(msg string, isErr bool)
	TitleOf    func(actionID string) string
	Local      func(actionID string, args map[string]any) bool // does what only a window can do
	Run        func(actionID string, args map[string]any, surface string) error
	PaneID     func() string
	ProjectID  func() string
	Focused    func() (domain.Record, bool)
	Page       func() string
	Mode       func() string
	Origin     func() string
	OnRecorded func()
	Context    func() map[string]any
	PromptMark func(title, body, hint string, onSubmit func(string))
}

// Actions is the action history of one window.
type Actions struct {
	store  actionhistory.Store
	window Window
}

func New(st actionhistory.Store, w Window) Actions { return Actions{store: st, window: w} }

// Do is history.pick, history.replay, and history.mark.
func (h Actions) Do(actionID string, args map[string]any) (string, error) {
	switch actionID {
	case "history.replay":
		return h.Replay(args, "tui")
	case "history.mark":
		return h.Mark(args, "tui")
	default:
		h.pick()
		return "Recent actions picker", nil
	}
}

// Mark drops a highlighted marker in action history capturing full live window context.
// When interactive (no note supplied and PromptMark is wired), it opens a textarea dialog
// displaying the captured Page, Section, Record, Major + Minor Modes, and preceding action
// so the user can write what they wanted & expected.
func (h Actions) Mark(args map[string]any, surface string) (string, error) {
	merged := map[string]any{}
	if h.window.Context != nil {
		for k, v := range h.window.Context() {
			merged[k] = v
		}
	}
	for k, v := range args {
		merged[k] = v
	}
	if h.window.Page != nil && merged["page"] == nil {
		if pg := strings.TrimSpace(h.window.Page()); pg != "" {
			merged["page"] = pg
		}
	}
	if h.window.Mode != nil && merged["majorMode"] == nil {
		if m := strings.TrimSpace(h.window.Mode()); m != "" {
			merged["majorMode"] = m
		}
	}
	if h.window.PaneID != nil && merged["paneId"] == nil {
		if pid := strings.TrimSpace(h.window.PaneID()); pid != "" {
			merged["paneId"] = pid
		}
	}
	if h.window.ProjectID != nil && merged["projectId"] == nil {
		if prj := strings.TrimSpace(h.window.ProjectID()); prj != "" {
			merged["projectId"] = prj
		}
	}
	if h.window.Focused != nil && merged["focusedKind"] == nil {
		if rec, ok := h.window.Focused(); ok {
			merged["focusedKind"] = rec.Kind
			merged["focusedId"] = rec.ID
			merged["focusedTitle"] = rec.Title()
			if rec.Kind == "task" {
				merged["taskId"] = rec.ID
			}
		}
	}
	hasNote := strings.TrimSpace(domain.FormatValue(merged["note"])) != "" || strings.TrimSpace(domain.FormatValue(merged["expected"])) != ""
	if !hasNote && h.window.PromptMark != nil {
		body := h.formatMarkContext(merged)
		h.window.PromptMark(
			"⚑ Mark Moment — What did you want / expect?",
			body,
			"Describe what you wanted & expected · Enter saves (blank still saves context) · Esc cancels",
			func(text string) {
				if t := strings.TrimSpace(text); t != "" {
					merged["note"] = t
					merged["expected"] = t
				}
				msg, _, err := mark.Record(context.Background(), h.store, merged, surface)
				if err != nil {
					h.window.Status("Mark action failed: "+err.Error(), true)
					return
				}
				h.window.Status(msg, false)
			},
		)
		return "Opened mark moment dialog", nil
	}
	msg, _, err := mark.Record(context.Background(), h.store, merged, surface)
	if err != nil {
		h.window.Status("Mark action failed: "+err.Error(), true)
		return "", err
	}
	h.window.Status(msg, false)
	return msg, nil
}

func (h Actions) formatMarkContext(m map[string]any) string {
	str := func(k string) string { return strings.TrimSpace(domain.FormatValue(m[k])) }
	pg, sec := cmp.Or(str("page"), "—"), cmp.Or(str("section"), "main")
	recLine := "none"
	if fk := str("focusedKind"); fk != "" {
		recLine = fk
		if fid := str("focusedId"); fid != "" {
			recLine += ":" + fid
		}
		if ft := str("focusedTitle"); ft != "" {
			recLine += " · " + render.Truncate(ft, 48)
		}
	}
	modes := cmp.Or(str("majorMode"), "normal")
	if mm := str("minorModes"); mm != "" {
		modes += " · minors: " + mm
	}
	lines := []string{
		"Page: " + pg + " · Section: " + sec,
		"Record: " + recLine,
		"Modes: " + modes,
	}
	if g := str("guards"); g != "" {
		lines = append(lines, "Guards: "+render.Truncate(g, 72))
	}
	if recent, err := h.store.ListActionHistory(context.Background(), "", 5); err == nil {
		for _, e := range recent {
			if e.ActionID != "history.mark" {
				lines = append(lines, "Last action: "+e.ActionID)
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}

func (h Actions) pick() {
	entries, err := h.store.ListActionHistory(context.Background(), "", 100)
	if err != nil {
		h.window.Status("Load action history failed: "+err.Error(), true)
		return
	}
	if len(entries) == 0 {
		h.window.Status("No recent actions recorded yet", false)
		return
	}
	h.window.Open("Recent Actions", "Enter replays · type 'mark' for ⚑ markers · alt+k marks anywhere", pickerItems(entries, h.window.TitleOf), func(it picker.Item) {
		_, _ = h.Replay(map[string]any{"id": it.ID}, "picker")
	})
}

// Replay does an action of the history again, in the window when only the window can do it.
func (h Actions) Replay(args map[string]any, surface string) (string, error) {
	entry, replayArgs, err := actionhistory.ResolveReplay(context.Background(), h.store, args)
	if err != nil {
		h.window.Status(err.Error(), true)
		return "", err
	}
	if entry.ActionID == "history.mark" {
		msg := cmp.Or(entry.Message, "⚑ Marked moment")
		h.window.Status(msg, false)
		return msg, nil
	}
	if !h.RunLocal(entry.ActionID, replayArgs, surface) {
		err = h.window.Run(entry.ActionID, replayArgs, surface)
	}
	return "Replayed " + entry.ActionID, err
}

// RunLocal does and records what only the window can do: the dispatcher answers it and shows nothing.
func (h Actions) RunLocal(actionID string, args map[string]any, surface string) bool {
	var beforePage, beforeKind, beforeID string
	if h.window.Page != nil {
		beforePage = strings.TrimSpace(h.window.Page())
	}
	if h.window.Focused != nil {
		if rec, ok := h.window.Focused(); ok {
			beforeKind, beforeID = rec.Kind, rec.ID
		}
	}
	if !h.window.Local(actionID, args) {
		return false
	}
	h.recordWithWindow(actionID, args, surface, nil, beforePage, beforeKind, beforeID)
	return true
}

// Record keeps an action that did not go through the dispatcher.
func (h Actions) Record(actionID string, args map[string]any, surface string, err error) {
	h.recordWithWindow(actionID, args, surface, err, "", "", "")
}

func (h Actions) recordWithWindow(actionID string, args map[string]any, surface string, err error, beforePage, beforeKind, beforeID string) {
	var taskID, focusedKind, focusedID, curPage, origin string
	if h.window.Focused != nil {
		if rec, ok := h.window.Focused(); ok {
			focusedKind, focusedID = rec.Kind, rec.ID
			if rec.Kind == "task" {
				taskID = rec.ID
			}
		}
	}
	if focusedKind == "" {
		focusedKind, focusedID = beforeKind, beforeID
	}
	if h.window.Page != nil {
		curPage = strings.TrimSpace(h.window.Page())
	}
	fromPage := ""
	if beforePage != "" && curPage != "" && beforePage != curPage {
		fromPage = beforePage
	}
	if h.window.Origin != nil {
		origin = strings.TrimSpace(h.window.Origin())
	} else {
		origin = domain.MutationOriginUser
	}
	ctx := actionhistory.WithWindowContext(context.Background(), actionhistory.WindowContext{
		Page:        cmp.Or(curPage, beforePage),
		FromPage:    fromPage,
		FocusedKind: focusedKind,
		FocusedID:   focusedID,
		Origin:      origin,
	})
	var paneID, projectID string
	if h.window.PaneID != nil {
		paneID = h.window.PaneID()
	}
	if h.window.ProjectID != nil {
		projectID = h.window.ProjectID()
	}
	actionhistory.RecordCall(ctx, h.store, actionID, args, surface, err, "", time.Time{}, paneID, taskID, projectID)
	if h.window.OnRecorded != nil {
		h.window.OnRecorded()
	}
}

// pickerItems are the rows of Recent Actions.
func pickerItems(entries []domain.ActionHistoryEntry, titleOf func(actionID string) string) []picker.Item {
	now, items := time.Now(), make([]picker.Item, 0, len(entries))
	for _, e := range entries {
		icon, color := "✓", "emerald"
		label := cmp.Or(strings.TrimSpace(titleOf(e.ActionID)), e.ActionID)
		if e.Status == "mark" || e.ActionID == "history.mark" {
			icon, color = "⚑", "amber"
			label = cmp.Or(strings.TrimSpace(e.Message), "MARK")
		} else if e.Status != "ok" {
			icon, color = "✗", "rose"
		}
		detail := e.ActionID
		if summary := actionhistory.FormatArgSummary(e.ArgsJSON); summary != "" {
			detail += " · " + summary
		} else if e.Message != "" {
			detail += " · " + render.Truncate(e.Message, 56)
		}
		items = append(items, picker.Item{ID: e.ID, Label: icon + " " + label, Badge: actionhistory.RelativeTime(e.RanAt, now), Detail: detail, Color: color})
	}
	return items
}
