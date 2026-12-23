package app

import (
	"context"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// tagColor resolves a tag name's declarative color token from cached `tag` records.
func (a *App) tagColor(tagName string, pal render.Palette) (vt.Color, string) {
	want := strings.ToLower(domain.NormalizeTagName(tagName))
	for _, tg := range a.ui.cache.tags {
		if strings.ToLower(tg.StringProp("name")) == want {
			colName := tg.StringProp("color")
			if colName == "" {
				colName = "pink"
			}
			return pal.SemanticColor(colName), colName
		}
	}
	return pal.Pink, "pink"
}

// drawTagChips renders compact colored `#tag` chips up to maxX and returns the next X.
func (a *App) drawTagChips(x, y, maxX int, tags []string, pal render.Palette) int {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		col, _ := a.tagColor(tg, pal)
		x = a.screen.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, col, true) + 1
	}
	return x
}

// openTagMultiPicker opens a multi-select fuzzy tag picker for ANY focused record (`#`).
// Users toggle tags with Space/Tab, type to filter or create a brand-new tag, and press Enter to save.
func (a *App) openTagMultiPicker(rec domain.Record) {
	if fresh, err := a.store.Get(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	items := make([]picker.Item, 0, len(a.ui.cache.tags))
	seen := map[string]bool{}
	for _, tg := range a.ui.cache.tags {
		name := tg.StringProp("name")
		if name == "" {
			name = tg.Title()
		}
		seen[strings.ToLower(name)] = true
		detail := tg.StringProp("description")
		if pid := tg.StringProp("defaultPipelineId"); pid != "" {
			if detail != "" {
				detail = "⚡ " + a.formRefLabel("pipeline", pid) + " · " + detail
			} else {
				detail = "⚡ " + a.formRefLabel("pipeline", pid)
			}
		}
		items = append(items, picker.Item{
			ID:     name,
			Label:  "#" + name,
			Badge:  "tag",
			Detail: truncateTitle(detail, 46),
			Color:  tg.StringProp("color"),
		})
	}
	// Include any ad-hoc tags already on the record that aren't in cache yet.
	sel := map[string]bool{}
	for _, existing := range rec.Tags() {
		sel[existing] = true
		if !seen[strings.ToLower(existing)] {
			items = append(items, picker.Item{
				ID:    existing,
				Label: "#" + existing,
				Badge: "tag",
				Color: "pink",
			})
		}
	}

	targetRef := rec.Ref()
	a.ui.overlay = overlayForm
	a.ui.overlayInsert = true
	closePicker := func() {
		a.ui.overlay = overlayNone
		a.ui.overlayInsert = false
		a.ui.form = nil
	}
	confirm := func(chosen []string) {
		a.runAction("tag.set", map[string]any{
			"kind": targetRef.Kind,
			"id":   targetRef.ID,
			"tags": chosen,
		})
		closePicker()
	}
	title := "Tags for " + truncateTitle(rec.Title(), 36)
	dd := newFormDropdown(-1, title, true, true, items, sel, 0, confirm, closePicker)
	dd.setFilterMode(a.activeModalFilterMode())
	a.ui.form = &recordForm{
		rec: rec, editBuf: textedit.New(""),
		dropdown: dd,
	}
}

// openTagFilterPicker opens the global tag filter picker (`g #`) so the user can scope
// Tasks, Focus, Feed, and Data views to a single tag (or clear back to all records).
func (a *App) openTagFilterPicker() {
	items := []picker.Item{{
		ID:     "",
		Label:  "All records (clear tag filter)",
		Badge:  "ALL",
		Detail: "Show everything without tag filtering",
		Color:  "cyan",
	}}
	for _, tg := range a.ui.cache.tags {
		name := tg.StringProp("name")
		if name == "" {
			name = tg.Title()
		}
		detail := tg.StringProp("description")
		if pid := tg.StringProp("defaultPipelineId"); pid != "" {
			detail = "⚡ " + a.formRefLabel("pipeline", pid) + " · " + detail
		}
		items = append(items, picker.Item{
			ID:     name,
			Label:  "#" + name,
			Badge:  "tag",
			Detail: truncateTitle(detail, 46),
			Color:  tg.StringProp("color"),
		})
	}
	a.openPicker("Filter Views by Tag", "Fuzzy search tags (Enter to filter all views)", items, func(chosen picker.Item) {
		a.ui.activeTagFilter = chosen.ID
		a.ui.cache.epoch = -1 // force immediate filtered refresh
		a.refreshCacheIfNeeded()
		if chosen.ID == "" {
			a.setStatus("Tag filter cleared", false)
		} else {
			a.setStatus("Filtered by #"+chosen.ID+" (press g # to clear)", false)
		}
	})
}

// openTagRunActionPicker launches tag-driven batch or queue-unload actions from a focused tag (`r`).
func (a *App) openTagRunActionPicker(tagRec domain.Record) {
	tagName := tagRec.StringProp("name")
	if tagName == "" {
		tagName = tagRec.Title()
	}
	defPipe := tagRec.StringProp("defaultPipelineId")
	items := make([]picker.Item, 0, 8)
	if defPipe != "" {
		pipeLabel := a.formRefLabel("pipeline", defPipe)
		items = append(items,
			picker.Item{
				ID:     "unload_one_pipeline",
				Label:  "Unload next 1 task -> " + pipeLabel + " (removes #" + tagName + ")",
				Badge:  "QUEUE",
				Detail: "Pop highest-priority tagged task and launch pipeline",
				Color:  "violet",
			},
			picker.Item{
				ID:     "run_all_pipeline",
				Label:  "Run " + pipeLabel + " on ALL tasks tagged #" + tagName,
				Badge:  "BATCH",
				Detail: "Launch pipeline for every matching task",
				Color:  "cyan",
			},
		)
	}
	items = append(items,
		picker.Item{
			ID:     "dispatch_next",
			Label:  "Dispatch agent on next 1 task (removes #" + tagName + ")",
			Badge:  "QUEUE",
			Detail: "Pop highest-priority tagged task and spawn agent",
			Color:  "emerald",
		},
		picker.Item{
			ID:     "mark_today",
			Label:  "Mark all tasks tagged #" + tagName + " for Today",
			Badge:  "BATCH",
			Detail: "Run task.mark_today across matching tasks",
			Color:  "amber",
		},
		picker.Item{
			ID:     "cycle_status",
			Label:  "Cycle status on all tasks tagged #" + tagName,
			Badge:  "BATCH",
			Detail: "Advance task status across matching tasks",
			Color:  "blue",
		},
		picker.Item{
			ID:     "filter_view",
			Label:  "Filter views to #" + tagName,
			Badge:  "VIEW",
			Detail: "Scope Tasks, Focus & Data to this tag",
			Color:  "pink",
		},
	)

	a.openPicker("Tag Actions · #"+tagName, "Choose queue unload or batch action", items, func(chosen picker.Item) {
		switch chosen.ID {
		case "unload_one_pipeline":
			a.runAction("tag.run_action", map[string]any{
				"tag":            tagName,
				"action":         "pipeline.run",
				"kind":           "task",
				"limit":          1,
				"removeTagAfter": true,
			})
		case "run_all_pipeline":
			a.runAction("tag.run_action", map[string]any{
				"tag":    tagName,
				"action": "pipeline.run",
				"kind":   "task",
			})
		case "dispatch_next":
			a.runAction("tag.run_action", map[string]any{
				"tag":            tagName,
				"action":         "task.dispatch_agent",
				"kind":           "task",
				"limit":          1,
				"removeTagAfter": true,
			})
		case "mark_today":
			a.runAction("tag.run_action", map[string]any{
				"tag":    tagName,
				"action": "task.mark_today",
				"kind":   "task",
			})
		case "cycle_status":
			a.runAction("tag.run_action", map[string]any{
				"tag":    tagName,
				"action": "task.cycle_status",
				"kind":   "task",
			})
		case "filter_view":
			a.ui.activeTagFilter = tagName
			a.reloadCache()
			a.setStatus(fmt.Sprintf("Filtered by #%s", tagName), false)
		}
	})
}
