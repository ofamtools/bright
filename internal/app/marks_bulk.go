package app

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func (u *uiState) bulkMarksEnabled() bool {
	return u.settingBool("ui.bulk_marks_enabled", true)
}

// markedSet loads all currently marked non-archived records across every noun kind.
func (l *library) markedSet() *domain.MarkSet {
	if l.store == nil {
		return domain.NewMarkSet()
	}
	recs, err := l.store.List(context.Background(), domain.Query{
		Filters: map[string]string{"marked": "true"},
	})
	if err != nil {
		return domain.NewMarkSet()
	}
	return domain.MarkSetFromRecords(recs)
}

// markedCount returns the number of currently marked records across all nouns.
func (l *library) markedCount() int {
	return l.markedSet().Count()
}

// markedBadge returns a compact status badge when records are marked, or "" when none.
func (l *library) markedBadge() string {
	n := l.markedCount()
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("✓ %d marked", n)
}

// cachedMarkedBadge returns the bottom-bar badge using epoch-cached store reads so 60fps
// frames never hit SQLite repeatedly.
func (l *library) cachedMarkedBadge() string {
	n := 0
	if l.reads != nil {
		n = l.reads.markedCount()
	} else {
		n = l.markedCount()
	}
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("✓ %d marked · g B bulk · g X clear", n)
}

// drawMarkedOverlay paints a universal mark indicator (`✓`) on every rendered record row
// whose record currently has marked=true, preserving the row's background and star gutter.
func (c *chrome) drawMarkedOverlay(pal render.Palette) {
	if !c.ui.bulkMarksEnabled() {
		return
	}
	slots := c.screen.RecordSlots()
	if len(slots) == 0 {
		return
	}
	sw, sh := c.screen.Size()
	seen := make(map[domain.Ref]bool, len(slots))
	for _, sl := range slots {
		if !sl.Record.BoolProp("marked") {
			continue
		}
		ref := sl.Record.Ref()
		if seen[ref] {
			continue
		}
		y := sl.Rect.Y
		if y < 0 || y >= sh {
			continue
		}
		x0 := max(0, sl.Rect.X)
		x1 := min(sw, sl.Rect.X+sl.Rect.W)
		if x1 <= x0 {
			continue
		}
		seen[ref] = true
		px := -1
		if cell := c.screen.CellAt(x0, y); cell.Rune == 0 || cell.Rune == ' ' {
			px = x0
		} else if x0+1 < x1 {
			if next := c.screen.CellAt(x0+1, y); next.Rune == 0 || next.Rune == ' ' {
				px = x0 + 1
			}
		}
		if px < 0 {
			if last := c.screen.CellAt(x1-1, y); last.Rune == 0 || last.Rune == ' ' {
				px = x1 - 1
			}
		}
		if px < 0 {
			continue
		}
		bg := c.screen.CellAt(px, y).BG
		c.screen.DrawTruncated(px, y, 1, "✓", pal.Emerald, bg, vt.AttrBold)
	}
}

// toggleFocusedMark toggles `marked` on the currently focused record across any noun.
func (a *App) toggleFocusedMark() {
	if !a.ui.bulkMarksEnabled() {
		a.ui.setStatus("Bulk marks disabled (enable ui.bulk_marks_enabled)", true)
		return
	}
	rec, ok := a.focusedRecord()
	if !ok || rec.Ref().IsZero() {
		a.ui.setStatus("No focused record to mark", true)
		return
	}
	wasMarked := rec.BoolProp("marked")
	if err := a.runAction("record.toggle_mark", map[string]any{
		"kind": rec.Kind,
		"id":   rec.ID,
	}); err != nil {
		return
	}
	a.refreshCacheIfNeeded()
	verb := "Marked"
	if wasMarked {
		verb = "Unmarked"
	}
	a.ui.setStatus(fmt.Sprintf("%s %s · %s", verb, truncateTitle(rec.Title(), 32), a.lib.markedSet().Summary()), false)
}

// openBulkActionsPicker opens a fuzzy picker of bulk actions over all currently marked records.
func (a *App) openBulkActionsPicker() {
	if !a.ui.bulkMarksEnabled() {
		a.ui.setStatus("Bulk marks disabled (enable ui.bulk_marks_enabled)", true)
		return
	}
	ms := a.lib.markedSet()
	if ms.Count() == 0 {
		a.ui.setStatus("No marked records — press g M to mark records first", true)
		return
	}
	summary := ms.Summary()
	items := []picker.Item{
		{
			ID:     "add_tag",
			Label:  "Add Tag",
			Badge:  "TAG",
			Detail: "Attach one or more #tags across all marked records",
			Color:  "pink",
		},
		{
			ID:     "remove_tag",
			Label:  "Remove Tag",
			Badge:  "UNTAG",
			Detail: "Detach one or more #tags across all marked records",
			Color:  "amber",
		},
		{
			ID:     "assign_task",
			Label:  "Assign Task",
			Badge:  "TASK",
			Detail: "Link all marked records to a chosen task",
			Color:  "amber",
		},
		{
			ID:     "set_status",
			Label:  "Set Status",
			Badge:  "STATUS",
			Detail: "Set status property across all marked records",
			Color:  "cyan",
		},
		{
			ID:     "star",
			Label:  "Star All",
			Badge:  "STAR",
			Detail: "Star all marked records and clear marks",
			Color:  "amber",
		},
		{
			ID:     "pin",
			Label:  "Pin All",
			Badge:  "PIN",
			Detail: "Pin all marked records and clear marks",
			Color:  "violet",
		},
		{
			ID:     "archive",
			Label:  "Archive Marked",
			Badge:  "ARCHIVE",
			Detail: "Safely archive all marked records and clear marks (u to undo)",
			Color:  "rose",
		},
		{
			ID:     "clear_marks",
			Label:  "Clear Marks",
			Badge:  "CLEAR",
			Detail: "Unmark all marked records without modifying them",
			Color:  "muted",
		},
	}

	a.openPicker("Bulk Actions · "+summary, "Choose a bulk operation over all marked records", items, func(it picker.Item) {
		switch it.ID {
		case "add_tag":
			a.openBulkTagPicker("add", summary)
		case "remove_tag":
			a.openBulkTagPicker("remove", summary)
		case "assign_task":
			a.openBulkAssignTaskPicker(summary)
		case "set_status":
			a.openBulkStatusPicker(summary)
		case "star", "pin":
			_ = a.runAction("bulk.apply", map[string]any{
				"operation":  it.ID,
				"clearMarks": true,
			})
			a.refreshCacheIfNeeded()
		case "archive":
			_ = a.runAction("bulk.archive", map[string]any{
				"clearMarks": true,
			})
			a.refreshCacheIfNeeded()
		case "clear_marks":
			_ = a.runAction("record.clear_marks", map[string]any{})
			a.refreshCacheIfNeeded()
		}
	})
}

func (a *App) openBulkTagPicker(mode, summary string) {
	ctx := context.Background()
	tags, _ := a.store.List(ctx, domain.Query{Kind: "tag", SortBy: "id"})
	items := make([]picker.Item, 0, len(tags))
	seen := map[string]bool{}
	for _, tg := range tags {
		name := tg.StringProp("name")
		if name == "" {
			name = tg.Title()
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, picker.Item{
			ID:     name,
			Label:  "#" + name,
			Badge:  "tag",
			Detail: truncateTitle(tg.StringProp("description"), 46),
			Color:  tg.StringProp("color"),
		})
	}
	if mode == "remove" {
		marked, _ := a.store.List(ctx, domain.Query{Filters: map[string]string{"marked": "true"}})
		for _, rec := range marked {
			for _, existing := range rec.Tags() {
				key := strings.ToLower(existing)
				if seen[key] {
					continue
				}
				seen[key] = true
				items = append(items, picker.Item{
					ID:    existing,
					Label: "#" + existing,
					Badge: "tag",
					Color: "pink",
				})
			}
		}
	}

	title := "Bulk Add Tags · " + summary
	allowCreate := true
	if mode == "remove" {
		title = "Bulk Remove Tags · " + summary
		allowCreate = false
	}
	a.openDropdownDialog(form.DropdownAsk{
		FieldIdx:    -1,
		Title:       title,
		MultiSelect: true,
		AllowCreate: allowCreate,
		Items:       items,
		Selected:    map[string]bool{},
	}, false, func(chosen []string) {
		if len(chosen) == 0 {
			a.ui.setStatus("No tags selected", true)
			return
		}
		_ = a.runAction("bulk.tag", map[string]any{
			"tags":       chosen,
			"mode":       mode,
			"clearMarks": true,
		})
		a.refreshCacheIfNeeded()
	}, nil, nil)
}

func (a *App) openBulkAssignTaskPicker(summary string) {
	items := a.taskPickerItems(false)
	a.openPicker("Bulk Assign Task · "+summary, "Choose a task to assign all marked records to", items, func(it picker.Item) {
		if strings.TrimSpace(it.ID) == "" {
			return
		}
		_ = a.runAction("bulk.apply", map[string]any{
			"operation":  "assign_task",
			"taskId":     it.ID,
			"clearMarks": true,
		})
		a.refreshCacheIfNeeded()
	})
}

func (a *App) openBulkStatusPicker(summary string) {
	statuses := []picker.Item{
		{ID: "todo", Label: "Todo", Badge: "todo", Detail: "Queued / not started", Color: "violet"},
		{ID: "in_progress", Label: "In Progress", Badge: "in_progress", Detail: "Actively being worked on", Color: "blue"},
		{ID: "review", Label: "Review", Badge: "review", Detail: "Ready for review or QA", Color: "cyan"},
		{ID: "blocked", Label: "Blocked", Badge: "blocked", Detail: "Blocked on external input", Color: "rose"},
		{ID: "done", Label: "Done", Badge: "done", Detail: "Completed", Color: "emerald"},
	}
	a.openPicker("Bulk Set Status · "+summary, "Choose status to apply across all marked records", statuses, func(it picker.Item) {
		_ = a.runAction("bulk.apply", map[string]any{
			"operation":  "set_prop",
			"key":        "status",
			"value":      it.ID,
			"clearMarks": true,
		})
		a.refreshCacheIfNeeded()
	})
}
