package app

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/store"
)

// ProjectsInBackground lets repeated outline reads check the active host
// without rebuilding its revision (which includes all live panes).
func (d pageSnapshot) ProjectsInBackground() bool { return d.app.projectsInBackground() }
func (a *App) projectsInBackground() bool         { return a.projecting }

func (a *App) mainSize() (w, h, fullW int) {
	if a.projectionSize != nil {
		return a.projectionSize[0], a.projectionSize[1], a.projectionSize[2]
	}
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

func (a *App) activeTasksChecklistID() string {
	if a.ui.tasksModalOpen() {
		if p, ok := a.hosted.modal(overlayTasks); ok {
			if tp, is := p.(*tasks.Page); is {
				return strings.TrimSpace(tp.ActiveChecklistID())
			}
		}
	}
	if a.ui.onPage(pageTasks) {
		if p, ok := a.hosted.page(pageTasks); ok {
			if tp, is := p.(*tasks.Page); is {
				return strings.TrimSpace(tp.ActiveChecklistID())
			}
		}
	}
	return ""
}

func (a *App) initialStateForChecklist(ctx context.Context, listID string) string {
	if listID == "" || listID == domain.DefaultTasksChecklistID {
		return "todo"
	}
	if cl, err := a.stored(ctx, domain.Ref{Kind: "checklist", ID: listID}); err == nil {
		if states := domain.ChecklistStates(cl, true); len(states) > 0 {
			return states[0].Name
		}
	}
	return "todo"
}

func (a *App) stampActiveChecklistArgs(actionID string, args map[string]any) map[string]any {
	cid := a.activeTasksChecklistID()
	if cid == "" || cid == domain.DefaultTasksChecklistID {
		return args
	}
	switch actionID {
	case "task.create":
		if strings.TrimSpace(domain.FormatValue(args["checklistId"])) != "" {
			return args
		}
		cloned := make(map[string]any, len(args)+2)
		for k, v := range args {
			cloned[k] = v
		}
		cloned["checklistId"] = cid
		if strings.TrimSpace(domain.FormatValue(cloned["status"])) == "" {
			cloned["status"] = a.initialStateForChecklist(context.Background(), cid)
		}
		return cloned
	case "record.create":
		if !strings.EqualFold(strings.TrimSpace(domain.FormatValue(args["kind"])), "task") {
			return args
		}
		props, _ := args["props"].(map[string]any)
		if strings.TrimSpace(domain.FormatValue(props["checklistId"])) != "" {
			return args
		}
		pClone := make(map[string]any, len(props)+2)
		for k, v := range props {
			pClone[k] = v
		}
		pClone["checklistId"] = cid
		if strings.TrimSpace(domain.FormatValue(pClone["status"])) == "" {
			pClone["status"] = a.initialStateForChecklist(context.Background(), cid)
		}
		aClone := make(map[string]any, len(args)+1)
		for k, v := range args {
			aClone[k] = v
		}
		aClone["props"] = pClone
		return aClone
	}
	return args
}

func (a *App) insertTaskForPage(p page.Page, e page.InsertTask) {
	ctx := context.Background()
	a.refreshCacheIfNeeded()
	activeListID := ""
	if tp, ok := p.(*tasks.Page); ok {
		activeListID = strings.TrimSpace(tp.ActiveChecklistID())
	}
	base := map[string]any{
		"title": "", "status": a.initialStateForChecklist(ctx, activeListID),
		"priority": "p2", "level": max(1, e.Level), "parentId": e.ParentID,
	}
	if activeListID != "" && activeListID != domain.DefaultTasksChecklistID {
		base["checklistId"] = activeListID
	}
	af := a.computeAutofill("task", e.ParentID, e.TodayDate, base)
	ref := newRef("task")
	change := inProject(optimistic.Making(ref, af.Values), af.ProjectID)
	newRec, ok := change.Made(time.Now())
	if !ok {
		a.ui.setStatus("Create task failed: its values make no task", true)
		return
	}
	if e.ParentID != "" {
		change = change.Link(ref, "child_of", domain.Ref{Kind: "task", ID: e.ParentID})
	}
	if cid := strings.TrimSpace(newRec.StringProp("checklistId")); cid != "" && cid != domain.DefaultTasksChecklistID {
		change = change.Link(ref, "in_checklist", domain.Ref{Kind: "checklist", ID: cid})
	}
	now := a.store.Latest()
	if af.BindScopeID != "" {
		if scope, ok := now.Record(domain.Ref{Kind: "scope", ID: af.BindScopeID}); ok && !scope.BoolProp("archived") {
			ids := append(slices.Clone(domain.ParseScope(scope).TaskIDs), ref.ID)
			change = change.Follow(scope, map[string]any{"taskIds": ids}).Link(scope.Ref(), "includes", ref)
		}
	}
	newRec, err := a.makesSoon(withTaskOrder(change, newRec, now.List(domain.Query{Kind: "task", Limit: 5000}), now, e))
	if err != nil {
		a.ui.setStatus("Create task failed: "+err.Error(), true)
		return
	}
	a.refreshCacheIfNeeded()
	if msg := af.StatusText(); msg != "" {
		a.ui.setStatus(msg, false)
	}
	a.do(p, page.Created{Record: newRec})
}

// withTaskOrder puts a new task into the order of its list, which is on the record of the list.
func withTaskOrder(change optimistic.Change, newRec domain.Record, tasks []domain.Record, now *store.Snapshot, e page.InsertTask) optimistic.Change {
	list := domain.Ref{Kind: "checklist", ID: domain.TaskChecklistID(newRec)}
	inList := slices.DeleteFunc(slices.Clone(tasks), func(t domain.Record) bool {
		return t.BoolProp("archived") || domain.TaskChecklistID(t) != list.ID
	})
	var order []string
	listRec, there := now.Record(list)
	if there {
		order = domain.ChecklistItemOrder(listRec)
	}
	var ranks map[string]int
	if len(order) > 0 {
		ranks = make(map[string]int, len(order))
		for i, id := range order {
			ranks[id] = i
		}
	}
	tree := domain.BuildTaskTree(inList, ranks)
	parentID := strings.TrimSpace(e.ParentID)
	if parentID != "" && tree.IndexOf(parentID) < 0 {
		parentID = ""
	}
	placed := placeBeside(tree.Siblings(parentID), newRec, e.AnchorID, e.Above)
	next := domain.ApplyTaskSiblingOrder(append(inList, newRec), order, parentID, placed)
	switch {
	case there:
		return change.Follow(listRec, map[string]any{"itemOrder": next})
	case list.ID == domain.DefaultTasksChecklistID:
		return change.Make(list, map[string]any{"title": "Tasks", "isDefault": true, "pinned": true, "itemOrder": next})
	}
	return change
}

func (a *App) deleteRecordForPage(ref domain.Ref) {
	a.savedFirst()
	ctx := context.Background()
	if (ref.Kind == "task" || ref.Kind == "checklist_item") && ref.ID != "" {
		if delRec, err := a.stored(ctx, ref); err == nil {
			newParent := strings.TrimSpace(delRec.StringProp("parentId"))
			if newParent == ref.ID {
				newParent = ""
			}
			newLevel := 1
			if newParent != "" {
				if pRec, perr := a.stored(ctx, domain.Ref{Kind: ref.Kind, ID: newParent}); perr == nil && !pRec.BoolProp("archived") {
					newLevel = max(1, pRec.IntProp("level")) + 1
				} else {
					newParent = ""
				}
			}
			if all, lerr := a.store.List(ctx, domain.Query{Kind: ref.Kind, Limit: 5000}); lerr == nil {
				for _, child := range all {
					if child.ID == ref.ID || child.BoolProp("archived") {
						continue
					}
					if strings.TrimSpace(child.StringProp("parentId")) == ref.ID {
						_, _ = a.store.Patch(ctx, child.Ref(), map[string]any{"parentId": newParent, "level": newLevel})
						_ = a.store.Unrelate(ctx, child.Ref(), "child_of", ref)
						if newParent != "" {
							_, _ = a.store.Relate(ctx, child.Ref(), "child_of", domain.Ref{Kind: ref.Kind, ID: newParent}, nil)
						}
					}
				}
			}
		}
	}
	_ = a.store.Delete(ctx, ref)
	a.refreshCacheIfNeeded()
}
