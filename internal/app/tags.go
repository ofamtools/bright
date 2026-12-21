package app

import (
	"context"
	"fmt"
	"strings"

	"bright/internal/domain"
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
	items := make([]pickerItem, 0, len(a.ui.cache.tags))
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
		items = append(items, pickerItem{
			id:     name,
			label:  "#" + name,
			badge:  "tag",
			detail: truncateTitle(detail, 46),
			color:  tg.StringProp("color"),
		})
	}
	// Include any ad-hoc tags already on the record that aren't in cache yet.
	sel := map[string]bool{}
	for _, existing := range rec.Tags() {
		sel[existing] = true
		if !seen[strings.ToLower(existing)] {
			items = append(items, pickerItem{
				id:    existing,
				label: "#" + existing,
				badge: "tag",
				color: "pink",
			})
		}
	}

	targetRef := rec.Ref()
	a.ui.overlay = overlayForm
	a.ui.overlayInsert = true
	a.ui.form = &recordForm{
		rec:     rec,
		editBuf: textedit.New(""),
		dropdown: &formDropdown{
			fieldIdx:    -1,
			title:       "Tags for " + truncateTitle(rec.Title(), 36),
			multiSelect: true,
			allowCreate: true,
			items:       items,
			selected:    sel,
			buf:         textedit.New(""),
			idx:         0,
			insertMode:  true,
			onConfirm: func(chosen []string) {
				a.runAction("tag.set", map[string]any{
					"kind": targetRef.Kind,
					"id":   targetRef.ID,
					"tags": chosen,
				})
				a.ui.overlay = overlayNone
				a.ui.overlayInsert = false
				a.ui.form = nil
			},
			onCancel: func() {
				a.ui.overlay = overlayNone
				a.ui.overlayInsert = false
				a.ui.form = nil
			},
		},
	}
}

// openTagFilterPicker opens the global tag filter picker (`g #`) so the user can scope
// Tasks, Focus, Feed, and Data views to a single tag (or clear back to all records).
func (a *App) openTagFilterPicker() {
	items := []pickerItem{{
		id:     "",
		label:  "All records (clear tag filter)",
		badge:  "ALL",
		detail: "Show everything without tag filtering",
		color:  "cyan",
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
		items = append(items, pickerItem{
			id:     name,
			label:  "#" + name,
			badge:  "tag",
			detail: truncateTitle(detail, 46),
			color:  tg.StringProp("color"),
		})
	}
	a.openPicker("Filter Views by Tag", "Fuzzy search tags (Enter to filter all views)", items, func(chosen pickerItem) {
		a.ui.activeTagFilter = chosen.id
		a.ui.cache.epoch = -1 // force immediate filtered refresh
		a.refreshCacheIfNeeded()
		if chosen.id == "" {
			a.setStatus("Tag filter cleared", false)
		} else {
			a.setStatus("Filtered by #"+chosen.id+" (press g # to clear)", false)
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
	items := make([]pickerItem, 0, 8)
	if defPipe != "" {
		pipeLabel := a.formRefLabel("pipeline", defPipe)
		items = append(items,
			pickerItem{
				id:     "unload_one_pipeline",
				label:  "Unload next 1 task -> " + pipeLabel + " (removes #" + tagName + ")",
				badge:  "QUEUE",
				detail: "Pop highest-priority tagged task and launch pipeline",
				color:  "violet",
			},
			pickerItem{
				id:     "run_all_pipeline",
				label:  "Run " + pipeLabel + " on ALL tasks tagged #" + tagName,
				badge:  "BATCH",
				detail: "Launch pipeline for every matching task",
				color:  "cyan",
			},
		)
	}
	items = append(items,
		pickerItem{
			id:     "dispatch_next",
			label:  "Dispatch agent on next 1 task (removes #" + tagName + ")",
			badge:  "QUEUE",
			detail: "Pop highest-priority tagged task and spawn agent",
			color:  "emerald",
		},
		pickerItem{
			id:     "mark_today",
			label:  "Mark all tasks tagged #" + tagName + " for Today",
			badge:  "BATCH",
			detail: "Run task.mark_today across matching tasks",
			color:  "amber",
		},
		pickerItem{
			id:     "cycle_status",
			label:  "Cycle status on all tasks tagged #" + tagName,
			badge:  "BATCH",
			detail: "Advance task status across matching tasks",
			color:  "blue",
		},
		pickerItem{
			id:     "filter_view",
			label:  "Filter views to #" + tagName,
			badge:  "VIEW",
			detail: "Scope Tasks, Focus & Data to this tag",
			color:  "pink",
		},
	)

	a.openPicker("Tag Actions · #"+tagName, "Choose queue unload or batch action", items, func(chosen pickerItem) {
		switch chosen.id {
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
			a.ui.cache.epoch = -1
			a.refreshCacheIfNeeded()
			a.setStatus(fmt.Sprintf("Filtered by #%s", tagName), false)
		}
	})
}
