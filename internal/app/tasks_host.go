package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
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
	if cl, err := a.store.Get(ctx, domain.Ref{Kind: "checklist", ID: listID}); err == nil {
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
	newRec, err := a.store.Create(ctx, "task", "", af.Values)
	if err != nil {
		a.ui.setStatus("Create task failed: "+err.Error(), true)
		return
	}
	if e.ParentID != "" {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "child_of", domain.Ref{Kind: "task", ID: e.ParentID}, nil)
	}
	if cid := strings.TrimSpace(newRec.StringProp("checklistId")); cid != "" && cid != domain.DefaultTasksChecklistID {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "in_checklist", domain.Ref{Kind: "checklist", ID: cid}, nil)
	}
	if af.ProjectID != "" {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "in_project", domain.Ref{Kind: "project", ID: af.ProjectID}, nil)
	}
	if af.BindScopeID != "" {
		a.lib.bindTaskToScopeRecord(ctx, af.BindScopeID, newRec.Ref())
	}
	wantList := domain.TaskChecklistID(newRec)
	allTasks, _ := a.store.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	listTasks := make([]domain.Record, 0, len(allTasks))
	for _, t := range allTasks {
		if !t.BoolProp("archived") && domain.TaskChecklistID(t) == wantList {
			listTasks = append(listTasks, t)
		}
	}
	existingOrder := a.store.ChecklistItemOrder(ctx, wantList)
	var ranks map[string]int
	if len(existingOrder) > 0 {
		ranks = make(map[string]int, len(existingOrder))
		for i, id := range existingOrder {
			ranks[id] = i
		}
	}
	withoutNew := slices.DeleteFunc(slices.Clone(listTasks), func(t domain.Record) bool { return t.ID == newRec.ID })
	tree := domain.BuildTaskTree(withoutNew, ranks)
	parentID := strings.TrimSpace(e.ParentID)
	if parentID != "" && tree.IndexOf(parentID) < 0 {
		parentID = ""
	}
	placed := placeBeside(tree.Siblings(parentID), newRec, e.AnchorID, e.Above)
	nextOrder := domain.ApplyTaskSiblingOrder(listTasks, existingOrder, parentID, placed)
	_ = a.store.SaveChecklistItemOrder(ctx, wantList, nextOrder)
	a.refreshCacheIfNeeded()
	if msg := af.StatusText(); msg != "" {
		a.ui.setStatus(msg, false)
	}
	a.do(p, page.Created{Record: newRec})
}

func (a *App) deleteRecordForPage(ref domain.Ref) {
	ctx := context.Background()
	if ref.Kind == "task" && ref.ID != "" {
		if delRec, err := a.store.Get(ctx, ref); err == nil {
			newParent := strings.TrimSpace(delRec.StringProp("parentId"))
			if newParent == ref.ID {
				newParent = ""
			}
			newLevel := 1
			if newParent != "" {
				if pRec, perr := a.store.Get(ctx, domain.Ref{Kind: "task", ID: newParent}); perr == nil && !pRec.BoolProp("archived") {
					newLevel = max(1, pRec.IntProp("level")) + 1
				} else {
					newParent = ""
				}
			}
			if all, lerr := a.store.List(ctx, domain.Query{Kind: "task", Limit: 5000}); lerr == nil {
				for _, child := range all {
					if child.ID == ref.ID || child.BoolProp("archived") {
						continue
					}
					if strings.TrimSpace(child.StringProp("parentId")) == ref.ID {
						_, _ = a.store.Patch(ctx, child.Ref(), map[string]any{"parentId": newParent, "level": newLevel})
						_ = a.store.Unrelate(ctx, child.Ref(), "child_of", ref)
						if newParent != "" {
							_, _ = a.store.Relate(ctx, child.Ref(), "child_of", domain.Ref{Kind: "task", ID: newParent}, nil)
						}
					}
				}
			}
		}
	}
	_ = a.store.Delete(ctx, ref)
	a.refreshCacheIfNeeded()
}
