package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/picker"
)

type refPickerEntry struct {
	item      picker.Item
	hasStatus bool
	rank      int
	updatedAt time.Time
}

func (a *App) livePaneInfoMap() map[string]mux.PaneInfo {
	if a.mux == nil {
		return nil
	}
	list := a.mux.List()
	out := make(map[string]mux.PaneInfo, len(list))
	for _, p := range list {
		out[p.ID] = a.lib.enrichPaneInfo(p)
	}
	return out
}

// resolveRecordStatus extracts a canonical duck-typed status for any record.
// For panes, live multiplexer state takes precedence over stale stored runStatus
// so exited or non-running panes are never mislabeled as running.
func (a *App) resolveRecordStatus(r domain.Record, livePanes map[string]mux.PaneInfo) (domain.RecordStatus, bool) {
	if r.Kind == "pane" {
		if livePanes != nil {
			if lp, ok := livePanes[r.ID]; ok && lp.Alive && !strings.EqualFold(strings.TrimSpace(lp.Status), "exited") {
				return domain.DuckStatusFromValue("runStatus", cmp.Or(strings.TrimSpace(lp.Status), "running")), true
			}
			return domain.DuckStatusFromValue("runStatus", "exited"), true
		}
		if alive, hasAlive := r.Props["alive"].(bool); hasAlive && !alive {
			return domain.DuckStatusFromValue("runStatus", "exited"), true
		}
		if st, ok := r.DuckStatus(); ok {
			return st, true
		}
		return domain.DuckStatusFromValue("runStatus", "exited"), true
	}
	return r.DuckStatus()
}

func (a *App) paneDetail(r domain.Record, lp mux.PaneInfo, hasLive bool) string {
	harness := r.StringProp("harness")
	model := r.StringProp("model")
	taskID := r.StringProp("taskId")
	if hasLive {
		harness = cmp.Or(lp.Harness, harness)
		model = cmp.Or(lp.Model, model)
		taskID = cmp.Or(lp.TaskID, taskID)
	}
	var base string
	if taskID != "" {
		base = "◆ " + a.ui.taskTitleByID(taskID)
		if harness != "" {
			base += " · " + harness
		}
	} else if harness != "" && model != "" {
		base = harness + " · " + model
	} else if harness != "" {
		base = harness + " · " + r.ID
	} else {
		base = cmp.Or(r.StringProp("description"), r.ID)
	}
	if a.mail != nil {
		base = a.mail.waitingMark(r.ID) + base
	}
	return truncateTitle(base, 42)
}

func (a *App) refPickerEntryFor(r domain.Record, livePanes map[string]mux.PaneInfo, includeKind bool) refPickerEntry {
	st, hasStatus := a.resolveRecordStatus(r, livePanes)
	lp, hasLive := mux.PaneInfo{}, false
	if r.Kind == "pane" && livePanes != nil {
		lp, hasLive = livePanes[r.ID]
	}

	label := cmp.Or(strings.TrimSpace(r.Title()), r.ID)
	if r.Kind == "pane" && hasLive && strings.TrimSpace(lp.Title) != "" && label == r.ID {
		label = strings.TrimSpace(lp.Title)
	}

	badge := r.Kind
	color := cmp.Or(a.ui.schemaFor(r.Kind).Color, "cyan")
	dim := false
	rank := 3
	if hasStatus {
		badge = st.Badge()
		color = st.Color
		dim = st.IsTerminal()
		rank = st.Rank
	}

	var detail string
	switch {
	case r.Kind == "pane":
		detail = a.paneDetail(r, lp, hasLive)
		if includeKind {
			detail = truncateTitle("pane · "+detail, 42)
		}
	case includeKind:
		if desc := strings.TrimSpace(r.StringProp("description")); desc != "" {
			detail = truncateTitle(r.Kind+" · "+desc, 42)
		} else {
			detail = r.Kind + " · " + r.ID
		}
	default:
		raw := cmp.Or(
			r.StringProp("description"),
			r.StringProp("model"),
			r.StringProp("harness"),
			r.StringProp("branch"),
			r.StringProp("url"),
			r.StringProp("path"),
			r.ID,
		)
		detail = truncateTitle(raw, 42)
	}

	id := r.ID
	if includeKind {
		id = r.Kind + ":" + r.ID
	}

	updatedAt := r.UpdatedAt
	if hasLive {
		if lp.LastOutput.After(updatedAt) {
			updatedAt = lp.LastOutput
		}
		if lp.StartedAt.After(updatedAt) {
			updatedAt = lp.StartedAt
		}
	}

	paneID := ""
	if r.Kind == "pane" {
		paneID = r.ID
	}
	return refPickerEntry{
		item: picker.Item{
			Pane:   paneID,
			ID:     id,
			Label:  label,
			Badge:  badge,
			Detail: detail,
			Color:  color,
			Dim:    dim,
		},
		hasStatus: hasStatus,
		rank:      rank,
		updatedAt: updatedAt,
	}
}

func sortRefPickerEntries(entries []refPickerEntry, sortRecent bool) {
	slices.SortStableFunc(entries, func(a, b refPickerEntry) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		if sortRecent {
			if a.updatedAt.After(b.updatedAt) {
				return -1
			}
			if b.updatedAt.After(a.updatedAt) {
				return 1
			}
			return cmp.Compare(a.item.ID, b.item.ID)
		}
		return 0
	})
}

func (a *App) buildActionRefPickerItems() []picker.Item {
	var specs []catalog.ActionSpec
	if a.dispatcher != nil {
		specs = a.dispatcher.AllActionSpecs(context.Background())
	} else if a.catalog != nil {
		specs = a.catalog.All()
	}
	sorted := slices.Clone(specs)
	slices.SortFunc(sorted, func(x, y catalog.ActionSpec) int {
		xLabel := cmp.Or(strings.TrimSpace(x.Title), x.ID)
		yLabel := cmp.Or(strings.TrimSpace(y.Title), y.ID)
		return cmp.Or(
			cmp.Compare(x.Noun, y.Noun),
			cmp.Compare(strings.ToLower(xLabel), strings.ToLower(yLabel)),
			cmp.Compare(x.ID, y.ID),
		)
	})

	items := make([]picker.Item, 0, len(sorted)+1)
	items = append(items, picker.Item{
		ID:     "",
		Label:  "(none)",
		Badge:  "clear",
		Detail: "Clear reference",
		Color:  "muted",
	})
	for _, sp := range sorted {
		mode := cmp.Or(strings.TrimSpace(sp.Mode), "normal")
		keyHint := cmp.Or(a.keyForMode(sp.ID, mode), strings.TrimSpace(sp.DefaultKey))
		parts := []string{sp.ID, mode}
		if keyHint != "" {
			parts = append(parts, "["+keyHint+"]")
		}
		if desc := strings.TrimSpace(sp.Description); desc != "" {
			parts = append(parts, desc)
		}
		color := strings.TrimSpace(a.ui.schemaFor(sp.Noun).Color)
		if color == "" || strings.EqualFold(color, "focus") {
			color = "cyan"
		}
		items = append(items, picker.Item{
			ID:     sp.ID,
			Label:  cmp.Or(strings.TrimSpace(sp.Title), sp.ID),
			Badge:  cmp.Or(strings.TrimSpace(sp.Noun), "action"),
			Detail: truncateTitle(strings.Join(parts, " · "), 72),
			Color:  color,
		})
	}
	return a.markOffLimits("action", items)
}

func (a *App) buildRefPickerItems(targetKind string) []picker.Item {
	if targetKind == "action" {
		return a.buildActionRefPickerItems()
	}
	recs, _ := a.store.List(context.Background(), domain.Query{Kind: targetKind, SortBy: "id"})
	if targetKind == "mode" {
		modeItems := sandboxModePickerItems(recs)
		items := make([]picker.Item, 0, len(modeItems)+1)
		items = append(items, picker.Item{
			ID:     "",
			Label:  "(none)",
			Badge:  "clear",
			Detail: "Clear reference",
			Color:  "muted",
		})
		items = append(items, modeItems...)
		return a.markOffLimits(targetKind, items)
	}
	var livePanes map[string]mux.PaneInfo
	if targetKind == "pane" {
		livePanes = a.livePaneInfoMap()
		if len(livePanes) > 0 {
			seen := make(map[string]bool, len(recs))
			for _, r := range recs {
				seen[r.ID] = true
			}
			for _, lp := range livePanes {
				if seen[lp.ID] {
					continue
				}
				seen[lp.ID] = true
				if a.mail != nil {
					recs = append(recs, a.mail.livePaneRecord(lp))
				} else {
					recs = append(recs, domain.Record{
						Kind: "pane",
						ID:   lp.ID,
						Props: map[string]any{
							"title":     cmp.Or(lp.Title, lp.ID),
							"harness":   lp.Harness,
							"model":     lp.Model,
							"runStatus": lp.Status,
							"alive":     lp.Alive,
						},
						UpdatedAt: cmp.Or(lp.LastOutput, lp.StartedAt),
					})
				}
			}
		}
	}

	entries := make([]refPickerEntry, 0, len(recs))
	anyStatus := false
	for _, r := range recs {
		ent := a.refPickerEntryFor(r, livePanes, false)
		if ent.hasStatus {
			anyStatus = true
		}
		entries = append(entries, ent)
	}
	if anyStatus {
		sortRefPickerEntries(entries, targetKind == "pane")
	}

	items := make([]picker.Item, 0, len(entries)+1)
	items = append(items, picker.Item{
		ID:     "",
		Label:  "(none)",
		Badge:  "clear",
		Detail: "Clear reference",
		Color:  "muted",
	})
	for _, ent := range entries {
		items = append(items, ent.item)
	}
	return a.markOffLimits(targetKind, items)
}

func (a *App) buildAllRecordTargetPickerItems() []picker.Item {
	if a.store == nil {
		return nil
	}
	rows, err := a.store.List(a.ctxBG(), domain.Query{IncludeArchived: false})
	if err != nil {
		return nil
	}
	livePanes := a.livePaneInfoMap()
	entries := make([]refPickerEntry, 0, len(rows))
	anyStatus := false
	for _, r := range rows {
		if r.Kind == "" || r.ID == "" {
			continue
		}
		ent := a.refPickerEntryFor(r, livePanes, true)
		if ent.hasStatus {
			anyStatus = true
		}
		entries = append(entries, ent)
	}
	if anyStatus {
		sortRefPickerEntries(entries, false)
	}
	items := make([]picker.Item, len(entries))
	for i, ent := range entries {
		items[i] = ent.item
	}
	return items
}

// enrichDropdownStatusDetail prepends duck-typed status badges onto Detail for
// form.Dropdown views, which render Label and Detail columns without a Badge column.
func enrichDropdownStatusDetail(targetKind string, items []picker.Item) {
	for i := range items {
		it := &items[i]
		if it.ID == "" || it.Badge == "" || it.Badge == targetKind || it.Badge == "clear" {
			continue
		}
		if it.Detail != "" {
			it.Detail = it.Badge + " · " + it.Detail
		} else {
			it.Detail = it.Badge
		}
	}
}

func actionRequiresLivePane(actionID string) bool {
	switch strings.TrimSpace(actionID) {
	case "pane.send", "pane.send_prompt", "pane.attach", "pane.snapshot",
		"pane.stop", "pane.interrupt", "pane.send_keys", "pane.write", "pane.resize", "pane.signal":
		return true
	default:
		return false
	}
}

func panePickerFeedback(actionID, targetKind string, items []picker.Item) (notice, noticeTone, hint string) {
	if targetKind != "pane" {
		return "", "", ""
	}
	live, exited := 0, 0
	for _, it := range items {
		if it.ID == "" {
			continue
		}
		if it.Dim {
			exited++
		} else {
			live++
		}
	}
	if actionRequiresLivePane(actionID) && live == 0 && exited > 0 {
		notice = "No live panes running — all listed panes have exited."
		noticeTone = "warn"
	}
	if live > 0 && exited > 0 {
		hint = fmt.Sprintf("%d live first, %d exited dimmed — type to filter", live, exited)
	} else if live > 0 {
		hint = fmt.Sprintf("%d live running — type to filter", live)
	} else if exited > 0 {
		hint = fmt.Sprintf("0 live, %d exited — type to filter", exited)
	}
	return notice, noticeTone, hint
}
