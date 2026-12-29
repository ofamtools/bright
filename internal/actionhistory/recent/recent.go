// Package recent is the action history as a window of Bright uses it: the picker of recent
// actions, and doing one of them again in that window.
package recent

import (
	"cmp"
	"context"
	"strings"
	"time"

	"bright/internal/actionhistory"
	"bright/internal/actionhistory/mark"
	"bright/internal/domain"
	"bright/internal/page/picker"
	"bright/internal/render"
)

// Window is what the history needs of the window that it is shown in.
type Window struct {
	Open      func(title, hint string, items []picker.Item, onSelect func(picker.Item))
	Status    func(msg string, isErr bool)
	TitleOf   func(actionID string) string
	Local     func(actionID string, args map[string]any) bool // does what only a window can do
	Run       func(actionID string, args map[string]any, surface string) error
	PaneID    func() string
	ProjectID func() string
	Focused   func() (domain.Record, bool)
	Page      func() string
	Mode      func() string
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

// Mark drops a highlighted marker in action history capturing the live window context.
func (h Actions) Mark(args map[string]any, surface string) (string, error) {
	merged := map[string]any{}
	for k, v := range args {
		merged[k] = v
	}
	if h.window.Page != nil {
		if pg := strings.TrimSpace(h.window.Page()); pg != "" {
			merged["page"] = pg
		}
	}
	if h.window.Mode != nil {
		if m := strings.TrimSpace(h.window.Mode()); m != "" {
			merged["majorMode"] = m
		}
	}
	if h.window.PaneID != nil {
		if pid := strings.TrimSpace(h.window.PaneID()); pid != "" {
			merged["paneId"] = pid
		}
	}
	if h.window.ProjectID != nil {
		if prj := strings.TrimSpace(h.window.ProjectID()); prj != "" {
			merged["projectId"] = prj
		}
	}
	if h.window.Focused != nil {
		if rec, ok := h.window.Focused(); ok {
			merged["focusedKind"] = rec.Kind
			merged["focusedId"] = rec.ID
			if rec.Kind == "task" {
				merged["taskId"] = rec.ID
			}
		}
	}
	msg, _, err := mark.Record(context.Background(), h.store, merged, surface)
	if err != nil {
		h.window.Status("Mark action failed: "+err.Error(), true)
		return "", err
	}
	h.window.Status(msg, false)
	return msg, nil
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
	if !h.window.Local(actionID, args) {
		return false
	}
	h.Record(actionID, args, surface, nil)
	return true
}

// Record keeps an action that did not go through the dispatcher.
func (h Actions) Record(actionID string, args map[string]any, surface string, err error) {
	taskID := ""
	if rec, ok := h.window.Focused(); ok && rec.Kind == "task" {
		taskID = rec.ID
	}
	actionhistory.RecordCall(context.Background(), h.store, actionID, args, surface, err, "", time.Time{}, h.window.PaneID(), taskID, h.window.ProjectID())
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
