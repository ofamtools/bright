package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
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
	case overlayTasks, overlayChecklist, overlayPage:
		return u.currentOverlay()
	}
	return overlayNone
}

func (a *App) closeInlineModal() {
	if a.ui.tasksModalOpen() {
		a.closeTasksModal()
	} else if a.ui.checklistModalOpen() {
		a.tellModal(overlayChecklist, page.Command{Name: "close"})
	} else if a.ui.showsOverlay(overlayPage) {
		a.closeModal()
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
		if cl, err = a.stored(ctx, domain.Ref{Kind: "checklist", ID: id}); err != nil {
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
		change := optimistic.Making(newRef("checklist"), props)
		if cl, err = a.makesSoon(inProject(change, proj)); err != nil {
			return dispatch.Result{}, true, err
		}
	}
	show, created := cl, false // a list with items opens at its first row
	if !hasItems {
		ref := newRef("checklist_item")
		if show, err = a.makesSoon(optimistic.Making(ref, map[string]any{
			"title": "", "body": "", "checklistId": cl.ID, "parentId": "", "level": 1, "order": 10, "state": checklists.ParseStates(cl)[0],
		}).Link(ref, "in_checklist", cl.Ref())); err != nil {
			return dispatch.Result{}, true, err
		}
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
		if cl, err = a.stored(ctx, domain.Ref{Kind: "checklist", ID: id}); err != nil {
			return dispatch.Result{}, true, err
		}
		hasItems = slices.ContainsFunc(a.search.findRecords("task", ""), func(t domain.Record) bool {
			return domain.TaskChecklistID(t) == cl.ID
		}) || slices.ContainsFunc(a.search.findRecords("checklist_item", ""), func(it domain.Record) bool {
			return !it.BoolProp("archived") && strings.TrimSpace(it.StringProp("migratedToTaskId")) == "" && strings.TrimSpace(it.StringProp("checklistId")) == cl.ID
		})
	} else {
		props := map[string]any{"title": cmp.Or(strings.TrimSpace(domain.FormatValue(args["title"])), "Quick Checklist"), "states": checklists.DefaultStates()}
		proj := a.ui.activeProjectID()
		if proj != "" {
			props["projectId"] = proj
		}
		change := optimistic.Making(newRef("checklist"), props)
		if cl, err = a.makesSoon(inProject(change, proj)); err != nil {
			return dispatch.Result{}, true, err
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
			"level": 1, "status": initialState,
		}
		if pid := strings.TrimSpace(cl.StringProp("projectId")); pid != "" {
			taskProps["projectId"] = pid
		}
		ref := newRef("task")
		change := optimistic.Making(ref, taskProps).Link(ref, "in_checklist", cl.Ref())
		if showTask, err = a.makesSoon(inProject(change, strings.TrimSpace(cl.StringProp("projectId")))); err != nil {
			return dispatch.Result{}, true, err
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

// newRef names a record that is not made yet.
func newRef(kind string) domain.Ref { return domain.Ref{Kind: kind, ID: domain.NewID(kind)} }

// inProject puts what a change makes into a project, if there is one.
func inProject(change optimistic.Change, projectID string) optimistic.Change {
	if projectID == "" {
		return change
	}
	return change.Link(change.Ref(), "in_project", domain.Ref{Kind: "project", ID: projectID})
}

func (a *App) createRecordForPage(p page.Page, e page.Create) {
	if strings.TrimSpace(e.Kind) == "" {
		return
	}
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
	ref := newRef(e.Kind)
	change := inProject(optimistic.Making(ref, af.Values), af.ProjectID)
	newRec, ok := change.Made(time.Now())
	if !ok {
		a.ui.setStatus("Create "+e.Kind+" failed: its values make no record", true)
		return
	}
	if e.Kind == "checklist_item" {
		if cid := strings.TrimSpace(newRec.StringProp("checklistId")); cid != "" {
			change = change.Link(ref, "in_checklist", domain.Ref{Kind: "checklist", ID: cid})
		}
		if pid := strings.TrimSpace(newRec.StringProp("parentId")); pid != "" {
			change = change.Link(ref, "child_of", domain.Ref{Kind: "checklist_item", ID: pid})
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
	for i, rec := range placeBeside(siblings, newRec, e.AnchorID, e.Above) {
		order := map[string]any{"order": (i + 1) * 10}
		if rec.ID == ref.ID {
			change = change.Also(order)
		} else if rec.IntProp("order") != order["order"] {
			change = change.Follow(rec, order)
		}
	}
	newRec, err := a.makesSoon(change)
	if err != nil {
		a.ui.setStatus("Create "+e.Kind+" failed: "+err.Error(), true)
		return
	}
	a.refreshCacheIfNeeded()
	if msg := af.StatusText(); msg != "" {
		a.ui.setStatus(msg, false)
	}
	a.do(p, page.Created{Record: newRec})
}
