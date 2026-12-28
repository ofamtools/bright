package app

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/tasks"
)

func (a *App) mainSize() (w, h, fullW int) {
	sw, sh := a.screen.Size()
	w = sw - a.sideTabsWidth(sw)
	if a.ui.isInspectorOpen() && w >= 86 {
		w -= 36
	}
	return w, sh, sw
}

func (u *uiState) trackedTasks(ref domain.Ref) []string {
	return u.tracksOf(ref)
}

func (u *uiState) taskTreeRecords() []domain.Record { return u.cachedTaskTree() }

func (a *App) tasksFacts() page.Facts {
	f, _ := a.factsOf(pageTasks)
	return f
}

func (a *App) tasksEditing() bool { return a.tasksFacts().Extra["taskEditing"] == "true" }

func (a *App) taskCursorIdx() int {
	n, _ := strconv.Atoi(a.tasksFacts().Extra["taskIdx"])
	return n
}

// openedTask is the task whose own list the Tasks page shows, while it does.
func (a *App) openedTask() (domain.Record, bool) {
	if !a.ui.onPage(pageTasks) || a.ui.tasksModalOpen() {
		return domain.Record{}, false
	}
	id := a.tasksFacts().Extra["openTask"]
	if id == "" {
		return domain.Record{}, false
	}
	return a.lib.storedRecord(domain.Ref{Kind: "task", ID: id})
}

// pasteBeside says where a task pasted at rec goes: after it, or into the opened task from its
// heading.
func (a *App) pasteBeside(rec domain.Record) (param, id string) {
	if opened, ok := a.openedTask(); ok && opened.ID == rec.ID {
		return "parentId", rec.ID
	}
	return "afterId", rec.ID
}

func (u *uiState) tasksModalOpen() bool { return u.showsOverlay(overlayTasks) }

func (a *App) tasksModalOpen() bool { return a.ui.tasksModalOpen() }

// tellTasks sends an intent to the Tasks modal while it is open, or else to the Tasks page.
func (a *App) tellTasks(in page.Intent) {
	if a.ui.tasksModalOpen() {
		a.tellModal(overlayTasks, in)
		return
	}
	a.tell(pageTasks, in)
}

func (a *App) openTasksModal() {
	a.resetPrefixes()
	a.openModal(overlayTasks, page.Show{})
}

func (a *App) closeTasksModal() { a.tellModal(overlayTasks, tasks.CloseModal()) }

func (a *App) activeTodayFilterDate() string {
	if a.ui.onPage(pageToday) || a.ui.showsOverlay(overlayToday) {
		return a.activeTodayDate()
	}
	if a.ui.onPage(pageTasks) {
		f := a.tasksFacts()
		if f.Extra["todayView"] == domain.TodayViewCreatedModified {
			return ""
		}
		return f.Extra["todayDate"]
	}
	return ""
}

func (a *App) hubAction(id string, args map[string]any) bool {
	if !strings.HasPrefix(id, "task.hub_") {
		return false
	}
	if (id == "task.hub_compose" || id == "task.hub_pick_target") && (!a.ui.onPage(pageTasks) || a.ui.tasksModalOpen()) {
		a.ui.setStatus("Select a task and open the hub (g H, 88 columns)", false)
		return true
	}
	var arg string
	switch id {
	case "task.hub_cycle_view":
		arg = domain.FormatValue(args["view"])
	case "task.hub_cycle_today_view":
		arg = domain.FormatValue(args["view"])
	case "task.hub_cycle_tab":
		arg = domain.FormatValue(args["tab"])
	case "task.hub_cycle_lane_scope":
		arg = domain.FormatValue(args["mode"])
	case "task.hub_cycle_tag":
		arg = domain.FormatValue(args["tag"])
	case "task.hub_custom_view":
		arg = domain.FormatValue(args["view"])
	case "task.hub_create_tag_view":
		arg = domain.FormatValue(args["tags"])
	case "task.hub_pick_target":
		arg, _ = args["paneId"].(string)
	case "task.hub_filter_threads":
		arg = domain.FormatValue(args["panes"])
	case "task.hub_filter_artifacts":
		arg = domain.FormatValue(args["type"])
	case "task.hub_page":
		arg = domain.FormatValue(args["to"])
	}
	a.tell(pageTasks, tasks.HubAction(id, arg))
	return true
}

func (a *App) insertTaskForPage(p page.Page, e page.InsertTask) {
	ctx := context.Background()
	a.refreshCacheIfNeeded()
	props := map[string]any{
		"title":    "",
		"status":   "todo",
		"priority": "p2",
		"level":    max(1, e.Level),
		"parentId": e.ParentID,
	}
	td := cmp.Or(e.TodayDate, a.activeTodayFilterDate())
	if a.markNeeded(td, e.ParentID) {
		props["todayDate"] = td
		props["todayHistory"] = []string{td}
	}
	var inheritProjs []string
	if e.ParentID == "" {
		if activeProj := a.ui.activeProjectID(); activeProj != "" {
			inheritProjs = append(inheritProjs, activeProj)
		}
	}
	if len(inheritProjs) > 0 {
		props["projectId"] = inheritProjs[0]
	}
	scopeProjs, bindScopeID := a.lib.applyActiveScopeToNewTaskProps(props, e.ParentID)
	for _, sp := range scopeProjs {
		if !slices.Contains(inheritProjs, sp) {
			inheritProjs = append(inheritProjs, sp)
		}
	}
	newRec, err := a.store.Create(ctx, "task", "", props)
	if err != nil {
		a.ui.setStatus("Create task failed: "+err.Error(), true)
		return
	}
	if e.ParentID != "" {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "child_of", domain.Ref{Kind: "task", ID: e.ParentID}, nil)
	}
	for _, pid := range inheritProjs {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "in_project", domain.Ref{Kind: "project", ID: pid}, nil)
	}
	if bindScopeID != "" {
		a.lib.bindTaskToScopeRecord(ctx, bindScopeID, newRec.Ref())
	}
	allSibs := a.ui.taskTreeRecords()
	if len(allSibs) == 0 {
		allSibs = a.ui.cachedTasks()
	}
	siblings := slices.DeleteFunc(slices.Clone(allSibs), func(t domain.Record) bool { return t.StringProp("parentId") != e.ParentID })
	a.ui.renumber(ctx, placeBeside(siblings, newRec, e.AnchorID, e.Above))
	a.refreshCacheIfNeeded()
	a.do(p, page.Created{Record: newRec})
}
