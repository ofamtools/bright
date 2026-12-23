package app

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

func (a *App) projectByID(id string) (domain.Record, bool) {
	for _, p := range a.ui.cache.projects {
		if p.ID == id {
			return p, true
		}
	}
	return domain.Record{}, false
}

func (a *App) projectVisual(proj domain.Record, pal render.Palette) (string, vt.Color, string) {
	icon := cmp.Or(strings.TrimSpace(proj.StringProp("icon")), "◈")
	colName := cmp.Or(strings.TrimSpace(proj.StringProp("color")), "cyan")
	return icon, pal.SemanticColor(colName), colName
}

func (a *App) projectsForRecord(ref domain.Ref) []domain.Record {
	return a.ui.cache.itemProjs[ref]
}

// drawProjectChips renders compact colored `<icon> <project>` chips up to maxX and returns next X.
func (a *App) drawProjectChips(x, y, maxX int, ref domain.Ref, pal render.Palette) int {
	for _, proj := range a.projectsForRecord(ref) {
		if x >= maxX-6 {
			break
		}
		icon, col, _ := a.projectVisual(proj, pal)
		lbl := icon + " " + truncateTitle(proj.Title(), 16)
		x = a.screen.DrawBadge(x, y, maxX, lbl, pal.Bg, col, true) + 1
	}
	return x
}

// openProjectAssignPicker opens a multi-select fuzzy picker (`@`) to assign ANY record
// to one or more Projects (many-to-many), with inline project creation.
func (a *App) openProjectAssignPicker(rec domain.Record) {
	if rec.Kind == "project" {
		a.openContextAttachPicker(rec, true)
		return
	}
	if fresh, err := a.store.Get(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	items := make([]picker.Item, 0, len(a.ui.cache.projects))
	for _, proj := range a.ui.cache.projects {
		icon, _, colName := a.projectVisual(proj, a.ui.cache.palette)
		detail := proj.StringProp("description")
		if th := proj.StringProp("themeId"); th != "" {
			if detail != "" {
				detail = "◐ " + th + " · " + detail
			} else {
				detail = "◐ theme: " + th
			}
		}
		items = append(items, picker.Item{
			ID:     proj.ID,
			Label:  icon + " " + proj.Title(),
			Badge:  fmt.Sprintf("%d", len(a.ui.cache.projectSet[proj.ID])),
			Detail: truncateTitle(detail, 46),
			Color:  colName,
		})
	}
	sel := map[string]bool{}
	for _, proj := range a.projectsForRecord(rec.Ref()) {
		sel[proj.ID] = true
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
		a.runAction("project.assign", map[string]any{
			"kind":     targetRef.Kind,
			"id":       targetRef.ID,
			"projects": chosen,
		})
		closePicker()
	}
	dd := newFormDropdown(-1, "Projects for "+truncateTitle(rec.Title(), 36), true, true, items, sel, 0, confirm, closePicker)
	dd.setFilterMode(a.activeModalFilterMode())
	dd.setCreateStyle("@", "project", "cyan")
	a.ui.form = &recordForm{
		rec:      rec,
		editBuf:  textedit.New(""),
		dropdown: dd,
	}
}

// openProjectFilterPicker opens the global project filter picker (`g @`) to scope views
// to one project and apply its associated theme (when ui.project_theme is enabled).
func (a *App) openProjectFilterPicker() {
	items := []picker.Item{{
		ID:     "",
		Label:  "All projects (clear project filter)",
		Badge:  "ALL",
		Detail: "Show everything across all projects",
		Color:  "cyan",
	}}
	for _, proj := range a.ui.cache.projects {
		icon, _, colName := a.projectVisual(proj, a.ui.cache.palette)
		detail := fmt.Sprintf("%d item(s)", len(a.ui.cache.projectSet[proj.ID]))
		if th := proj.StringProp("themeId"); th != "" {
			detail += " · ◐ " + th
		}
		if desc := proj.StringProp("description"); desc != "" {
			detail += " · " + desc
		}
		items = append(items, picker.Item{
			ID:     proj.ID,
			Label:  icon + " " + proj.Title(),
			Badge:  cmp.Or(proj.StringProp("status"), "active"),
			Detail: truncateTitle(detail, 50),
			Color:  colName,
		})
	}
	a.openPicker("Filter Views by Project", "Fuzzy search projects (Enter scopes views & applies project theme)", items, func(chosen picker.Item) {
		a.ui.activeProjectFilter = chosen.ID
		a.reloadCache()
		if chosen.ID == "" {
			a.setStatus("Project filter cleared", false)
		} else if proj, ok := a.projectByID(chosen.ID); ok {
			icon, _, _ := a.projectVisual(proj, a.ui.cache.palette)
			a.setStatus("Scoped to "+icon+" "+proj.Title()+" (press g @ to clear)", false)
		} else {
			a.setStatus("Scoped to project "+chosen.ID, false)
		}
	})
}

func isContextItemKind(kind string) bool {
	switch kind {
	case "link", "document", "pr", "snippet", "video", "question", "slack_message":
		return true
	default:
		return false
	}
}

// openContextAttachPicker opens a multi-select fuzzy search & filter picker (`g c`)
// to attach context items (links, docs, PRs, snippets, videos, questions, etc.)
// many-to-many with Projects and Tasks — working symmetrically from either side.
func (a *App) openContextAttachPicker(rec domain.Record, hasFocus bool) {
	if !hasFocus || (rec.Kind != "project" && rec.Kind != "task" && !isContextItemKind(rec.Kind)) {
		a.openContextTargetChooser()
		return
	}
	if fresh, err := a.store.Get(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}

	var title string
	var items []picker.Item
	sel := map[string]bool{}

	switch rec.Kind {
	case "project":
		title = "Attach Items -> " + truncateTitle(rec.Title(), 32)
		members := a.ui.cache.projectSet[rec.ID]
		items = a.allAttachableItems(true, rec.Ref())
		for ref := range members {
			sel[ref.String()] = true
		}

	case "task":
		title = "Attach Context -> " + truncateTitle(rec.Title(), 30)
		items = a.allAttachableItems(false, rec.Ref())
		for _, r := range a.allContextRecords() {
			if r.StringProp("taskId") == rec.ID {
				sel[r.Ref().String()] = true
				continue
			}
			for _, tid := range a.linkedTaskIDs(r.Ref()) {
				if tid == rec.ID {
					sel[r.Ref().String()] = true
					break
				}
			}
		}

	default:
		// Focused on a link/doc/pr/snippet/video/question/slack_message:
		// multi-select BOTH Projects AND Tasks to attach this context item to!
		title = "Assign " + truncateTitle(rec.Title(), 26) + " -> Projects & Tasks"
		for _, proj := range a.ui.cache.projects {
			icon, _, colName := a.projectVisual(proj, a.ui.cache.palette)
			detail := "project"
			if th := proj.StringProp("themeId"); th != "" {
				detail = "project · ◐ " + th
			}
			items = append(items, picker.Item{
				ID:     proj.Ref().String(),
				Label:  icon + " " + proj.Title(),
				Badge:  "PROJECT",
				Detail: detail,
				Color:  colName,
			})
		}
		for _, tk := range a.ui.cache.taskTree {
			items = append(items, picker.Item{
				ID:     tk.Ref().String(),
				Label:  "◆ " + tk.Title(),
				Badge:  "TASK",
				Detail: cmp.Or(tk.StringProp("status"), "todo") + " · " + cmp.Or(tk.StringProp("priority"), "p1"),
				Color:  "amber",
			})
		}
		for _, proj := range a.projectsForRecord(rec.Ref()) {
			sel[proj.Ref().String()] = true
		}
		if tid := rec.StringProp("taskId"); tid != "" {
			sel[domain.Ref{Kind: "task", ID: tid}.String()] = true
		}
		for _, tid := range a.linkedTaskIDs(rec.Ref()) {
			sel[domain.Ref{Kind: "task", ID: tid}.String()] = true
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
		a.runAction("context.attach", map[string]any{
			"targetKind": targetRef.Kind,
			"targetId":   targetRef.ID,
			"items":      chosen,
		})
		closePicker()
	}
	dd := newFormDropdown(-1, title, true, false, items, sel, 0, confirm, closePicker)
	if rec.Kind == "project" || rec.Kind == "task" {
		dd.enableCreateKinds(true, "document", "link")
	} else {
		dd.enableCreateKinds(true, "project", "task")
	}
	dd.setFilterMode(a.activeModalFilterMode())
	a.ui.form = &recordForm{
		rec:      rec,
		editBuf:  textedit.New(""),
		dropdown: dd,
	}
}

func (a *App) openContextTargetChooser() {
	var items []picker.Item
	for _, proj := range a.ui.cache.projects {
		icon, _, colName := a.projectVisual(proj, a.ui.cache.palette)
		items = append(items, picker.Item{
			ID:     proj.Ref().String(),
			Label:  icon + " " + proj.Title(),
			Badge:  "PROJECT",
			Detail: fmt.Sprintf("%d item(s)", len(a.ui.cache.projectSet[proj.ID])),
			Color:  colName,
		})
	}
	for _, tk := range a.ui.cache.taskTree {
		items = append(items, picker.Item{
			ID:     tk.Ref().String(),
			Label:  "◆ " + tk.Title(),
			Badge:  "TASK",
			Detail: cmp.Or(tk.StringProp("status"), "todo"),
			Color:  "amber",
		})
	}
	a.openPicker("Attach Context to Project or Task", "Choose target project or task (or create a new one)", items, func(chosen picker.Item) {
		k, id, ok := strings.Cut(chosen.ID, ":")
		if !ok {
			return
		}
		if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: k, ID: id}); err == nil {
			a.openContextAttachPicker(rec, true)
		}
	})
	a.enablePickerCreateRef("project", "task")
}

func (a *App) allContextRecords() []domain.Record {
	ctx := context.Background()
	showArchived := a.settingBool("ui.show_archived", false)
	kinds := []string{"page", "link", "document", "pr", "snippet", "video", "question", "slack_message"}
	var out []domain.Record
	for _, k := range kinds {
		list, _ := a.store.List(ctx, domain.Query{Kind: k, IncludeArchived: showArchived})
		out = append(out, list...)
	}
	return out
}

func (a *App) allAttachableItems(includeWork bool, exclude domain.Ref) []picker.Item {
	ctx := context.Background()
	showArchived := a.settingBool("ui.show_archived", false)
	kinds := []string{"page", "link", "document", "pr", "snippet", "video", "question", "slack_message"}
	if includeWork {
		kinds = append([]string{"task", "lane", "pipeline", "repo"}, kinds...)
	}
	var recs []domain.Record
	for _, k := range kinds {
		list, _ := a.store.List(ctx, domain.Query{Kind: k, IncludeArchived: showArchived})
		for _, r := range list {
			if r.Ref() != exclude {
				recs = append(recs, r)
			}
		}
	}
	sort.SliceStable(recs, func(i, j int) bool {
		if recs[i].Kind != recs[j].Kind {
			return recs[i].Kind < recs[j].Kind
		}
		return strings.ToLower(recs[i].Title()) < strings.ToLower(recs[j].Title())
	})
	items := make([]picker.Item, 0, len(recs))
	for _, r := range recs {
		icon, _, colName := a.nounStyle(r.Kind, a.ui.cache.palette)
		detail := cmp.Or(r.StringProp("url"), r.StringProp("path"), r.StringProp("language"), r.StringProp("status"))
		items = append(items, picker.Item{
			ID:     r.Ref().String(),
			Label:  r.Title(),
			Badge:  icon + " " + strings.ToUpper(r.Kind),
			Detail: truncateTitle(detail, 46),
			Color:  colName,
		})
	}
	return items
}

// projectTitleOf looks for the project on the record, then on its task, then on its pane.
func (a *App) projectTitleOf(rec domain.Record) string {
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		if proj, ok := a.projectByID(pid); ok {
			return proj.Title()
		}
		return pid
	}
	if projs := a.ui.cache.itemProjs[rec.Ref()]; len(projs) > 0 {
		return projs[0].Title()
	}
	if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
		if projs := a.ui.cache.itemProjs[domain.Ref{Kind: "task", ID: tid}]; len(projs) > 0 {
			return projs[0].Title()
		}
	}
	if pid := strings.TrimSpace(rec.StringProp("paneId")); pid != "" {
		if projs := a.ui.cache.itemProjs[domain.Ref{Kind: "pane", ID: pid}]; len(projs) > 0 {
			return projs[0].Title()
		}
	}
	return "Unassigned Project"
}
