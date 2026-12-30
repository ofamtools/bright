package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/checklists"
	"ofam.dev/mabuchii/internal/page/tasks"
)

func (a *App) unifiedChecklistsEnabled() bool {
	return a.ui.settingBool("ui.tasks_unified_checklists", true)
}

func (a *App) openChecklistsPageUnified() dispatch.Result {
	a.switchPage(pageTasks)
	a.tell(pageTasks, tasks.FocusLists())
	return dispatch.Result{Message: "Page -> Tasks · Lists"}
}

func (u *uiState) checklistModalOpen() bool { return u.showsOverlay(overlayChecklist) }
func (u *uiState) inlineModalOpen() bool    { return u.inlineModal() != overlayNone }
func (u *uiState) inlineModal() overlayKind {
	switch u.currentOverlay() {
	case overlayTasks, overlayChecklist:
		return u.currentOverlay()
	}
	return overlayNone
}

func (a *App) closeInlineModal() {
	if a.ui.tasksModalOpen() {
		a.closeTasksModal()
	} else if a.ui.checklistModalOpen() {
		a.tellModal(overlayChecklist, page.Command{Name: "close"})
	}
}

func (a *App) openNewChecklistModalAction(args map[string]any) (dispatch.Result, bool, error) {
	if a.unifiedChecklistsEnabled() {
		return a.openUnifiedChecklistModalAction(args)
	}
	ctx, autoInsert := context.Background(), a.ui.settingBool("ui.checklist_modal_auto_insert", true)
	a.refreshCacheIfNeeded()
	var cl domain.Record
	hasItems := false
	var err error
	if id := strings.TrimSpace(domain.FormatValue(args["id"])); id != "" {
		if cl, err = a.store.Get(ctx, domain.Ref{Kind: "checklist", ID: id}); err != nil {
			return dispatch.Result{}, true, err
		}
		// Without the filters of the page below: a list whose items they hide is not empty.
		hasItems = slices.ContainsFunc(a.search.findRecords("checklist_item", ""), func(it domain.Record) bool {
			return strings.TrimSpace(it.StringProp("checklistId")) == cl.ID
		})
	} else {
		props := map[string]any{"title": cmp.Or(strings.TrimSpace(domain.FormatValue(args["title"])), "Quick Checklist"), "states": checklists.DefaultStates()}
		proj := a.ui.activeProjectID()
		if proj != "" {
			props["projectId"] = proj
		}
		if cl, err = a.store.Create(ctx, "checklist", "", props); err != nil {
			return dispatch.Result{}, true, err
		}
		if proj != "" {
			_, _ = a.store.Relate(ctx, cl.Ref(), "in_project", domain.Ref{Kind: "project", ID: proj}, nil)
		}
	}
	show, created := cl, false // a list with items opens at its first row
	if !hasItems {
		if show, err = a.store.Create(ctx, "checklist_item", "", map[string]any{
			"title": "", "body": "", "checklistId": cl.ID, "parentId": "", "level": 1, "order": 10, "state": checklists.ParseStates(cl)[0],
		}); err != nil {
			return dispatch.Result{}, true, err
		}
		_, _ = a.store.Relate(ctx, show.Ref(), "in_checklist", cl.Ref(), nil)
		created = true
	}
	a.refreshCacheIfNeeded()
	a.resetPrefixes()
	a.openModal(overlayChecklist, page.Show{Record: show})
	if created && autoInsert {
		a.tellModal(overlayChecklist, page.Created{Record: show})
	}
	return dispatch.Result{Message: "Checklist modal · " + checklists.ChecklistTitle(cl), Done: cl}, true, nil
}

func (a *App) openUnifiedChecklistModalAction(args map[string]any) (dispatch.Result, bool, error) {
	ctx, autoInsert := context.Background(), a.ui.settingBool("ui.checklist_modal_auto_insert", true)
	a.refreshCacheIfNeeded()
	var cl domain.Record
	hasItems := false
	var err error
	if id := strings.TrimSpace(domain.FormatValue(args["id"])); id != "" {
		if cl, err = a.store.Get(ctx, domain.Ref{Kind: "checklist", ID: id}); err != nil {
			return dispatch.Result{}, true, err
		}
		hasItems = slices.ContainsFunc(a.search.findRecords("task", ""), func(t domain.Record) bool {
			return domain.TaskChecklistID(t) == cl.ID
		})
	} else {
		props := map[string]any{"title": cmp.Or(strings.TrimSpace(domain.FormatValue(args["title"])), "Quick Checklist"), "states": checklists.DefaultStates()}
		proj := a.ui.activeProjectID()
		if proj != "" {
			props["projectId"] = proj
		}
		if cl, err = a.store.Create(ctx, "checklist", "", props); err != nil {
			return dispatch.Result{}, true, err
		}
		if proj != "" {
			_, _ = a.store.Relate(ctx, cl.Ref(), "in_project", domain.Ref{Kind: "project", ID: proj}, nil)
		}
	}
	var showTask domain.Record
	created := false
	if !hasItems {
		initialState := "open"
		if states := domain.ChecklistStates(cl, true); len(states) > 0 {
			initialState = states[0].Name
		}
		taskProps := map[string]any{
			"title": "", "body": "", "checklistId": cl.ID, "parentId": "",
			"level": 1, "order": 10, "status": initialState,
		}
		if pid := strings.TrimSpace(cl.StringProp("projectId")); pid != "" {
			taskProps["projectId"] = pid
		}
		if showTask, err = a.store.Create(ctx, "task", "", taskProps); err != nil {
			return dispatch.Result{}, true, err
		}
		_, _ = a.store.Relate(ctx, showTask.Ref(), "in_checklist", cl.Ref(), nil)
		if pid := strings.TrimSpace(cl.StringProp("projectId")); pid != "" {
			_, _ = a.store.Relate(ctx, showTask.Ref(), "in_project", domain.Ref{Kind: "project", ID: pid}, nil)
		}
		created = true
	}
	a.refreshCacheIfNeeded()
	a.resetPrefixes()
	a.openModal(overlayTasks, page.Show{Record: cl})
	a.tellModal(overlayTasks, tasks.OpenChecklist(cl.ID, showTask.ID))
	if created && autoInsert {
		a.tellModal(overlayTasks, page.Created{Record: showTask})
	}
	return dispatch.Result{Message: "List modal · " + checklists.ChecklistTitle(cl), Done: cl}, true, nil
}

func (a *App) createRecordForPage(p page.Page, e page.Create) {
	if strings.TrimSpace(e.Kind) == "" {
		return
	}
	ctx := context.Background()
	a.refreshCacheIfNeeded()
	props := maps.Clone(e.Props)
	if props == nil {
		props = map[string]any{}
	}
	af := a.computeAutofill(e.Kind, e.ParentID, "", props)
	// All of them, also those that a filter hides: they keep their place beside the new one.
	existing := slices.SortedStableFunc(slices.Values(a.search.findRecords(e.Kind, "")), func(x, y domain.Record) int {
		return cmp.Or(cmp.Compare(x.IntProp("order"), y.IntProp("order")), x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
	newRec, err := a.store.Create(ctx, e.Kind, "", af.Values)
	if err != nil {
		a.ui.setStatus("Create "+e.Kind+" failed: "+err.Error(), true)
		return
	}
	if af.ProjectID != "" {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "in_project", domain.Ref{Kind: "project", ID: af.ProjectID}, nil)
	}
	if e.Kind == "checklist_item" {
		if cid := strings.TrimSpace(newRec.StringProp("checklistId")); cid != "" {
			_, _ = a.store.Relate(ctx, newRec.Ref(), "in_checklist", domain.Ref{Kind: "checklist", ID: cid}, nil)
		}
		if pid := strings.TrimSpace(newRec.StringProp("parentId")); pid != "" {
			_, _ = a.store.Relate(ctx, newRec.Ref(), "child_of", domain.Ref{Kind: "checklist_item", ID: pid}, nil)
		}
	}
	groupVal := ""
	if e.GroupProp != "" {
		groupVal = strings.TrimSpace(newRec.StringProp(e.GroupProp))
	}
	siblings := slices.DeleteFunc(slices.Clone(existing), func(rec domain.Record) bool {
		return e.GroupProp != "" && strings.TrimSpace(rec.StringProp(e.GroupProp)) != groupVal ||
			e.Kind == "checklist_item" && strings.TrimSpace(rec.StringProp("parentId")) != e.ParentID
	})
	a.ui.renumber(ctx, placeBeside(siblings, newRec, e.AnchorID, e.Above))
	a.refreshCacheIfNeeded()
	if fresh, err := a.store.Get(ctx, newRec.Ref()); err == nil {
		newRec = fresh
	}
	if msg := af.StatusText(); msg != "" {
		a.ui.setStatus(msg, false)
	}
	a.do(p, page.Created{Record: newRec})
}
