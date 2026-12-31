package app

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/app/autofill"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store/projectnorm"
	"ofam.dev/o-term/vt"
)

func (u *uiState) projectByID(id string) (domain.Record, bool) {
	for _, p := range u.cachedProjects() {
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

func (l *library) projectsForRecord(ref domain.Ref) []domain.Record {
	return l.projectIdx.projectsFor(ref)
}

func (l *library) projectMark(rec domain.Record) page.ProjectMark {
	return l.projectIdx.mark(rec, l.ui.currentPalette())
}

// drawProjectChips renders compact colored `<icon> <project>` chips up to maxX and returns next X.
func (a *App) drawProjectChips(x, y, maxX int, ref domain.Ref, pal render.Palette) int {
	for _, proj := range a.lib.projectsForRecord(ref) {
		if x >= maxX-6 {
			break
		}
		icon, col, _ := a.projectVisual(proj, pal)
		lbl := icon + " " + truncateTitle(proj.Title(), 16)
		x = a.screen.DrawBadge(x, y, maxX, lbl, pal.Bg, col, true) + 1
	}
	return x
}

type assignDialogPlan struct {
	ask         form.DropdownAsk
	multi       func([]string)
	single      func(string)
	needChooser bool
}

func (a *App) showAssignDialog(plan assignDialogPlan) {
	if plan.needChooser {
		a.openContextTargetChooser()
		return
	}
	a.openDropdownDialog(plan.ask, false, plan.multi, plan.single, nil)
}

// openProjectAssignPicker opens a multi-select fuzzy picker (`@`) to assign ANY record
// to one or more Projects (many-to-many), with inline project creation.
func (a *App) openProjectAssignPicker(rec domain.Record) {
	a.showAssignDialog(a.projectAssignPlan(rec))
}

func (a *App) projectAssignPlan(rec domain.Record) assignDialogPlan {
	if rec.Kind == "project" {
		return a.contextAttachPlan(rec, true)
	}
	if fresh, err := a.stored(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	items := make([]picker.Item, 0, len(a.ui.cachedProjects()))
	for _, proj := range a.ui.cachedProjects() {
		icon, _, colName := a.projectVisual(proj, a.ui.currentPalette())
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
			Badge:  fmt.Sprintf("%d", len(a.ui.projectMembers(proj.ID))),
			Detail: truncateTitle(detail, 46),
			Color:  colName,
		})
	}
	var assignedIDs []string
	for _, proj := range a.lib.projectsForRecord(rec.Ref()) {
		assignedIDs = append(assignedIDs, proj.ID)
	}
	single := projectnorm.IsSingleProjectKind(rec.Kind)
	titlePrefix := "Projects for "
	if single {
		titlePrefix = "Project for "
	}
	noticeMsg, noticeTone := a.emptyNotice(rec)
	ask := autofill.ProjectAssignAsk(rec, titlePrefix+truncateTitle(rec.Title(), 36), single, items, assignedIDs, noticeMsg, noticeTone)
	targetRef := rec.Ref()
	assign := func(chosen []string) {
		a.runAction("project.assign", map[string]any{"kind": targetRef.Kind, "id": targetRef.ID, "projects": chosen})
	}
	return assignDialogPlan{
		ask:    ask,
		multi:  assign,
		single: func(chosen string) { assign(autofill.ParseSingleProjectChoice(chosen)) },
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
	for _, proj := range a.ui.cachedProjects() {
		icon, _, colName := a.projectVisual(proj, a.ui.currentPalette())
		detail := fmt.Sprintf("%d item(s)", len(a.ui.projectMembers(proj.ID)))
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
		a.ui.setProjectFilter(chosen.ID)
		a.reloadCache()
		if chosen.ID == "" {
			a.ui.setStatus("Project filter cleared", false)
		} else if proj, ok := a.ui.projectByID(chosen.ID); ok {
			icon, _, _ := a.projectVisual(proj, a.ui.currentPalette())
			a.ui.setStatus("Scoped to "+icon+" "+proj.Title()+" (press g @ to clear)", false)
		} else {
			a.ui.setStatus("Scoped to project "+chosen.ID, false)
		}
	})
}

func isContextItemKind(kind string) bool {
	switch kind {
	case "context", "page", "link", "document", "pr", "snippet", "video", "question", "decision", "slack_message", "command", "service", "repo", "worktree":
		return true
	default:
		return false
	}
}

// openTaskAssignPicker opens a multi-select fuzzy picker (`g K`) to assign ANY record
// (built-in or custom noun) to one or more Tasks (many-to-many), with inline task creation.
// When focused on a task, it opens a multi-select picker of ANY non-task record to assign to that task.
func (a *App) openTaskAssignPicker(rec domain.Record) {
	a.showAssignDialog(a.taskAssignPlan(rec))
}

func (a *App) taskAssignPlan(rec domain.Record) assignDialogPlan {
	if fresh, err := a.stored(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	targetRef := rec.Ref()

	if rec.Kind == "task" {
		items, sel := a.lib.allTaskAssignableItems(rec)
		return assignDialogPlan{
			ask: form.DropdownAsk{
				FieldIdx:    -1,
				Title:       "Assign Items -> " + truncateTitle(rec.Title(), 32),
				MultiSelect: true,
				CreateKinds: []string{"context", "document", "link"},
				RefFormat:   true,
				Items:       items,
				Selected:    sel,
			},
			multi: func(chosen []string) {
				a.runAction("task.assign", map[string]any{
					"kind":  "task",
					"id":    targetRef.ID,
					"items": chosen,
				})
			},
		}
	}

	tasks := a.ui.taskTreeRecords()
	items := make([]picker.Item, 0, len(tasks))
	for _, tk := range tasks {
		indent := strings.Repeat("  ", max(0, tk.IntProp("level")-1))
		detail := cmp.Or(tk.StringProp("status"), "todo") + " · " + cmp.Or(tk.StringProp("priority"), "p2")
		items = append(items, picker.Item{
			ID:     tk.ID,
			Label:  indent + "◆ " + tk.Title(),
			Badge:  cmp.Or(tk.StringProp("status"), "todo"),
			Detail: detail,
			Color:  "amber",
		})
	}
	sel := map[string]bool{}
	if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
		sel[tid] = true
	}
	for _, tid := range a.lib.linkedTaskIDs(rec.Ref()) {
		sel[tid] = true
	}

	return assignDialogPlan{
		ask: form.DropdownAsk{
			FieldIdx:    -1,
			Title:       "Tasks for " + truncateTitle(rec.Title(), 36),
			MultiSelect: true,
			CreateKinds: []string{"task"},
			Items:       items,
			Selected:    sel,
		},
		multi: func(chosen []string) {
			a.runAction("task.assign", map[string]any{
				"kind":  targetRef.Kind,
				"id":    targetRef.ID,
				"tasks": chosen,
			})
		},
	}
}

func (l *library) allTaskAssignableItems(taskRec domain.Record) ([]picker.Item, map[string]bool) {
	ctx := context.Background()
	showArchived := l.ui.settingBool("ui.show_archived", false)
	skipKind := map[string]bool{
		"task": true, "noun": true, "setting": true, "theme": true,
		"binding": true, "mode": true, "harness": true, "profile": true,
		"step_signal": true, "tag": true,
	}
	var recs []domain.Record
	seen := map[domain.Ref]bool{taskRec.Ref(): true}
	for _, sc := range l.ui.nounSchemas() {
		if skipKind[sc.Kind] {
			continue
		}
		list, _ := l.store.List(ctx, domain.Query{Kind: sc.Kind, IncludeArchived: showArchived})
		for _, r := range list {
			if seen[r.Ref()] {
				continue
			}
			seen[r.Ref()] = true
			recs = append(recs, r)
		}
	}
	sort.SliceStable(recs, func(i, j int) bool {
		ti, tj := recordPinStarTier(recs[i]), recordPinStarTier(recs[j])
		if ti != tj {
			return ti < tj
		}
		if recs[i].Kind != recs[j].Kind {
			return recs[i].Kind < recs[j].Kind
		}
		return strings.ToLower(recs[i].Title()) < strings.ToLower(recs[j].Title())
	})
	sel := map[string]bool{}
	items := make([]picker.Item, 0, len(recs))
	for _, r := range recs {
		if r.StringProp("taskId") == taskRec.ID {
			sel[r.Ref().String()] = true
		} else {
			for _, tid := range l.linkedTaskIDs(r.Ref()) {
				if tid == taskRec.ID {
					sel[r.Ref().String()] = true
					break
				}
			}
		}
		icon, _, colName := l.ui.nounStyle(r.Kind, render.DefaultPalette())
		detail := cmp.Or(r.StringProp("url"), r.StringProp("path"), r.StringProp("command"), r.StringProp("status"), r.StringProp("runStatus"))
		items = append(items, picker.Item{
			ID:     r.Ref().String(),
			Label:  pickerLabelForRecord(r),
			Badge:  icon + " " + strings.ToUpper(r.Kind),
			Detail: truncateTitle(detail, 46),
			Color:  colName,
		})
	}
	return items, sel
}

// openContextAttachPicker opens a multi-select fuzzy search & filter picker (`g c`)
// to attach context items (links, docs, PRs, snippets, videos, questions, etc.)
// many-to-many with Projects and Tasks — working symmetrically from either side.
func (a *App) openContextAttachPicker(rec domain.Record, hasFocus bool) {
	a.showAssignDialog(a.contextAttachPlan(rec, hasFocus))
}

func (a *App) contextAttachPlan(rec domain.Record, hasFocus bool) assignDialogPlan {
	if !hasFocus || (rec.Kind != "project" && rec.Kind != "task" && !isContextItemKind(rec.Kind)) {
		return assignDialogPlan{needChooser: true}
	}
	if fresh, err := a.stored(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}

	var title string
	var items []picker.Item
	sel := map[string]bool{}

	switch rec.Kind {
	case "project":
		title = "Attach Items -> " + truncateTitle(rec.Title(), 32)
		members := a.ui.projectMembers(rec.ID)
		items = a.lib.allAttachableItems(true, rec.Ref())
		for ref := range members {
			sel[ref.String()] = true
		}

	case "task":
		title = "Attach Context -> " + truncateTitle(rec.Title(), 30)
		items = a.lib.allAttachableItems(false, rec.Ref())
		for _, r := range a.lib.allContextRecords() {
			if r.StringProp("taskId") == rec.ID {
				sel[r.Ref().String()] = true
				continue
			}
			for _, tid := range a.lib.linkedTaskIDs(r.Ref()) {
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
		for _, proj := range a.ui.cachedProjects() {
			icon, _, colName := a.projectVisual(proj, a.ui.currentPalette())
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
		for _, tk := range a.ui.cachedTaskTree() {
			items = append(items, picker.Item{
				ID:     tk.Ref().String(),
				Label:  "◆ " + tk.Title(),
				Badge:  "TASK",
				Detail: cmp.Or(tk.StringProp("status"), "todo") + " · " + cmp.Or(tk.StringProp("priority"), "p2"),
				Color:  "amber",
			})
		}
		for _, proj := range a.lib.projectsForRecord(rec.Ref()) {
			sel[proj.Ref().String()] = true
		}
		if tid := rec.StringProp("taskId"); tid != "" {
			sel[domain.Ref{Kind: "task", ID: tid}.String()] = true
		}
		for _, tid := range a.lib.linkedTaskIDs(rec.Ref()) {
			sel[domain.Ref{Kind: "task", ID: tid}.String()] = true
		}
	}

	targetRef := rec.Ref()
	createKinds := []string{"project", "task"}
	if rec.Kind == "project" || rec.Kind == "task" {
		createKinds = []string{"context", "document", "link", "dir"}
	}
	return assignDialogPlan{
		ask: form.DropdownAsk{
			FieldIdx:    -1,
			Title:       title,
			MultiSelect: true,
			CreateKinds: createKinds,
			RefFormat:   true,
			Items:       items,
			Selected:    sel,
		},
		multi: func(chosen []string) {
			a.runAction("context.attach", map[string]any{
				"targetKind": targetRef.Kind,
				"targetId":   targetRef.ID,
				"items":      chosen,
			})
		},
	}
}

func (a *App) openContextTargetChooser() {
	var items []picker.Item
	for _, proj := range a.ui.cachedProjects() {
		icon, _, colName := a.projectVisual(proj, a.ui.currentPalette())
		items = append(items, picker.Item{
			ID:     proj.Ref().String(),
			Label:  icon + " " + proj.Title(),
			Badge:  "PROJECT",
			Detail: fmt.Sprintf("%d item(s)", len(a.ui.projectMembers(proj.ID))),
			Color:  colName,
		})
	}
	for _, tk := range a.ui.cachedTaskTree() {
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
		if rec, err := a.stored(context.Background(), domain.Ref{Kind: k, ID: id}); err == nil {
			a.openContextAttachPicker(rec, true)
		}
	})
	a.enablePickerCreateRef("project", "task")
}

func (l *library) allContextRecords() []domain.Record {
	ctx := context.Background()
	showArchived := l.ui.settingBool("ui.show_archived", false)
	kinds := []string{"context", "page", "link", "document", "pr", "snippet", "video", "question", "decision", "slack_message", "command", "service", "dir", "repo", "worktree"}
	var out []domain.Record
	for _, k := range kinds {
		list, _ := l.store.List(ctx, domain.Query{Kind: k, IncludeArchived: showArchived})
		out = append(out, list...)
	}
	return out
}

func (l *library) allAttachableItems(includeWork bool, exclude domain.Ref) []picker.Item {
	ctx := context.Background()
	showArchived := l.ui.settingBool("ui.show_archived", false)
	var kinds []string
	if includeWork {
		// From a project, ANY non-system noun (built-in or custom, including tasks, panes, dirs, context, etc.) can be assigned!
		skip := map[string]bool{
			"project": true, "noun": true, "setting": true, "theme": true,
			"binding": true, "mode": true, "harness": true, "profile": true,
			"step_signal": true, "tag": true,
		}
		for _, sc := range l.ui.nounSchemas() {
			if !skip[sc.Kind] {
				kinds = append(kinds, sc.Kind)
			}
		}
	} else {
		kinds = []string{"context", "page", "link", "document", "pr", "snippet", "video", "question", "decision", "slack_message", "command", "service", "dir", "repo", "worktree"}
	}
	var recs []domain.Record
	for _, k := range kinds {
		list, _ := l.store.List(ctx, domain.Query{Kind: k, IncludeArchived: showArchived})
		for _, r := range list {
			if r.Ref() != exclude {
				recs = append(recs, r)
			}
		}
	}
	sort.SliceStable(recs, func(i, j int) bool {
		ti, tj := recordPinStarTier(recs[i]), recordPinStarTier(recs[j])
		if ti != tj {
			return ti < tj
		}
		if recs[i].Kind != recs[j].Kind {
			return recs[i].Kind < recs[j].Kind
		}
		return strings.ToLower(recs[i].Title()) < strings.ToLower(recs[j].Title())
	})
	items := make([]picker.Item, 0, len(recs))
	for _, r := range recs {
		icon, _, colName := l.ui.nounStyle(r.Kind, l.ui.currentPalette())
		detail := cmp.Or(r.StringProp("url"), r.StringProp("path"), r.StringProp("language"), r.StringProp("status"))
		items = append(items, picker.Item{
			ID:     r.Ref().String(),
			Label:  pickerLabelForRecord(r),
			Badge:  icon + " " + strings.ToUpper(r.Kind),
			Detail: truncateTitle(detail, 46),
			Color:  colName,
		})
	}
	return items
}
