package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// tagColor resolves a tag name's declarative color token from cached `tag` records.
func (u *uiState) tagColor(tagName string, pal render.Palette) (vt.Color, string) {
	want := strings.ToLower(domain.NormalizeTagName(tagName))
	for _, tg := range u.cachedTags() {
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
func (c *chrome) drawTagChips(x, y, maxX int, tags []string, pal render.Palette) int {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		col, _ := c.ui.tagColor(tg, pal)
		x = c.screen.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, col, true) + 1
	}
	return x
}

// openTagMultiPicker opens a multi-select fuzzy tag picker for ANY focused record (`#`).
// Users toggle tags with Space/Tab, type to filter or create a brand-new tag, and press Enter to save.
func (a *App) tagDropdownItems(existing []string) []picker.Item {
	tags := a.ui.cachedTags()
	items := make([]picker.Item, 0, len(tags)+len(existing))
	seen := map[string]bool{}
	for _, tg := range tags {
		name := tg.StringProp("name")
		if name == "" {
			name = tg.Title()
		}
		seen[strings.ToLower(name)] = true
		detail := tg.StringProp("description")
		if pid := tg.StringProp("defaultPipelineId"); pid != "" {
			if detail != "" {
				detail = "⚡ " + a.lib.formRefLabel("pipeline", pid) + " · " + detail
			} else {
				detail = "⚡ " + a.lib.formRefLabel("pipeline", pid)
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
	for _, cur := range existing {
		if cur == "" || seen[strings.ToLower(cur)] {
			continue
		}
		seen[strings.ToLower(cur)] = true
		items = append(items, picker.Item{
			ID:    cur,
			Label: "#" + cur,
			Badge: "tag",
			Color: "pink",
		})
	}
	return items
}

func (a *App) openTagMultiPicker(rec domain.Record) {
	if fresh, err := a.store.Get(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	existing := rec.Tags()
	items := a.tagDropdownItems(existing)
	sel := map[string]bool{}
	for _, cur := range existing {
		sel[cur] = true
	}

	targetRef := rec.Ref()
	noticeMsg, noticeTone := a.emptyNotice(rec)
	a.openDropdownDialog(form.DropdownAsk{
		FieldIdx: -1, Title: "Tags for " + truncateTitle(rec.Title(), 36), MultiSelect: true, AllowCreate: true,
		Items: items, Selected: sel, Notice: noticeMsg, NoticeTone: noticeTone,
	}, false, func(chosen []string) {
		a.runAction("tag.set", map[string]any{"kind": targetRef.Kind, "id": targetRef.ID, "tags": chosen})
	}, nil, nil)
}

// activeTagCounts returns the count of non-archived records tagged with each normalized tag name.
func (a *App) activeTagCounts() map[string]int {
	counts := map[string]int{}
	if a.store == nil {
		return counts
	}
	ctx := a.ctxBG()
	rows, err := a.store.List(ctx, domain.Query{IncludeArchived: false})
	if err != nil {
		return counts
	}
	for _, r := range rows {
		if r.Kind == "tag" {
			continue
		}
		for _, tg := range r.Tags() {
			norm := strings.ToLower(domain.NormalizeTagName(tg))
			if norm != "" {
				counts[norm]++
			}
		}
	}
	return counts
}

// openTagFilterPicker opens the global tag filter picker (`g #`) so the user can scope
// Tasks, Focus, Feed, and Data views to a single tag (or clear back to all records).
// Only displays tags that currently have at least one active record tagged with them
// (controlled by `ui.tag_filter_active_only`, default true).
func (a *App) openTagFilterPicker() {
	activeOnly := a.ui.settingBool("ui.tag_filter_active_only", true)
	counts := a.activeTagCounts()
	items := []picker.Item{{
		ID:     "",
		Label:  "All records (clear tag filter)",
		Badge:  "ALL",
		Detail: "Show everything without tag filtering",
		Color:  "cyan",
	}}
	metaByNorm := map[string]domain.Record{}
	for _, tg := range a.ui.cachedTags() {
		name := tg.StringProp("name")
		if name == "" {
			name = tg.Title()
		}
		norm := strings.ToLower(domain.NormalizeTagName(name))
		if norm != "" {
			metaByNorm[norm] = tg
		}
	}
	seen := map[string]bool{}
	type tagEntry struct {
		name  string
		norm  string
		count int
		rec   domain.Record
		has   bool
	}
	var entries []tagEntry
	for norm, cnt := range counts {
		if cnt <= 0 {
			continue
		}
		rec, has := metaByNorm[norm]
		name := norm
		if has {
			if n := strings.TrimSpace(rec.StringProp("name")); n != "" {
				name = n
			}
		}
		seen[norm] = true
		entries = append(entries, tagEntry{name: name, norm: norm, count: cnt, rec: rec, has: has})
	}
	if !activeOnly {
		for norm, rec := range metaByNorm {
			if seen[norm] {
				continue
			}
			name := strings.TrimSpace(rec.StringProp("name"))
			if name == "" {
				name = norm
			}
			entries = append(entries, tagEntry{name: name, norm: norm, count: 0, rec: rec, has: true})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].count != entries[j].count {
			return entries[i].count > entries[j].count
		}
		return entries[i].name < entries[j].name
	})
	for _, e := range entries {
		detail := ""
		col := "pink"
		if e.has {
			detail = e.rec.StringProp("description")
			if pid := e.rec.StringProp("defaultPipelineId"); pid != "" {
				detail = "⚡ " + a.lib.formRefLabel("pipeline", pid) + " · " + detail
			}
			if c := strings.TrimSpace(e.rec.StringProp("color")); c != "" {
				col = c
			}
		}
		badge := fmt.Sprintf("%d", e.count)
		if e.count == 0 {
			badge = "unused"
		}
		items = append(items, picker.Item{
			ID:     e.name,
			Label:  "#" + e.name,
			Badge:  badge,
			Detail: truncateTitle(detail, 46),
			Color:  col,
		})
	}
	a.openPicker("Filter Views by Tag", "Active tags only · fuzzy search (Enter to filter)", items, func(chosen picker.Item) {
		a.ui.setTagFilter(chosen.ID)
		a.ui.forgetLoaded()
		a.refreshCacheIfNeeded()
		if chosen.ID == "" {
			a.ui.setStatus("Tag filter cleared", false)
		} else {
			a.ui.setStatus("Filtered by #"+chosen.ID+" (press g # to clear)", false)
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
		pipeLabel := a.lib.formRefLabel("pipeline", defPipe)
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
			a.ui.setTagFilter(tagName)
			a.reloadCache()
			a.ui.setStatus(fmt.Sprintf("Filtered by #%s", tagName), false)
		}
	})
}

// promptProfile is the profile for a new agent: the one of a tag in the prompt, the one chosen in
// the composer, the one of a tag on the task, or the usual one.
func (a *App) promptProfile(prompt string) domain.Record {
	book := a.store.TagBook(a.ctxBG())
	id := book.Profile("turn", domain.ActingTags(prompt))
	if task, ok := a.lib.storedRecord(domain.Ref{Kind: "task", ID: a.composer.Task()}); ok && id == "" && a.composer.Profile() == "" {
		id = book.Profile("task", task.ActingTags())
	}
	if prof, ok := a.lib.storedRecord(domain.Ref{Kind: "profile", ID: id}); ok && id != "" {
		return prof
	}
	return a.activeProfile()
}
