package tasks

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/checklisttree"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
	"ofam.dev/mabuchii/internal/render"
)

// Open clears Tasks page filters and selects a task by ID.
func Open(taskID string) page.Intent { return page.Command{Name: "open_task", Arg: taskID} }

// SelectTask moves the outliner cursor to idx regardless of hub focus.
func SelectTask(idx int) page.Intent { return page.Command{Name: "select_task", N: idx} }

// ReturnTo puts the cursor back on the task of ref. Row idx counts when the list is one tree.
func ReturnTo(ref domain.Ref, idx int) page.Intent {
	return page.Command{Name: "return_to", N: idx, Arg: ref.Kind + ":" + ref.ID}
}

// OpenList shows a root task with its tree under it, in the place of the root tasks.
func OpenList(taskID string) page.Intent { return page.Command{Name: "open_list", Arg: taskID} }

// LeaveList goes back to the root tasks.
func LeaveList() page.Intent { return page.Command{Name: "leave_list"} }

// Indent indents or outdents the focused or currently edited task in place.
func Indent(outdent bool) page.Intent {
	if outdent {
		return page.Command{Name: "outdent"}
	}
	return page.Command{Name: "indent"}
}

// CloseModal commits any active inline task edit and closes the Tasks modal.
func CloseModal() page.Intent { return page.Command{Name: "close"} }

// HubAction dispatches a task.hub_* catalog action to the Tasks page.
func HubAction(actionID, arg string) page.Intent { return page.Command{Name: actionID, Arg: arg} }

// FlipCard turns the focused thread card over: its summary, or all its turns.
func FlipCard(turnID string) page.Intent { return page.Command{Name: "flip_card", Arg: turnID} }

// FocusHub focuses the Hub on the given tab index (0=overview..4=thread).
func FocusHub(tab int) page.Intent { return page.Command{Name: "focus_hub", N: tab} }

// SetToday enables the Today filter for date (empty clears it).
func SetToday(date string) page.Intent { return page.Command{Name: "set_today", Arg: date} }

// Fold collapses or expands a task's subtask tree (toggle, collapse, expand, collapse_all, expand_all).
func Fold(state, taskID string) page.Intent {
	if state == "" {
		state = "toggle"
	}
	return page.Command{Name: "fold:" + state, Arg: taskID}
}

// FocusLists focuses the Lists sidebar rail on the Tasks page.
func FocusLists() page.Intent { return page.Command{Name: "focus_lists"} }

func pageKeys() []page.Key { return lists.PageKeys() }

// OpenChecklist scopes the Tasks page or modal to listID and optionally selects taskID.
// Passing an empty listID clears modal checklist scoping.
func OpenChecklist(listID, taskID string) page.Intent {
	return page.Command{Name: "open_checklist", Arg: listID + "|" + taskID}
}

const settingModalChecklistMode = "ui.tasks_modal_checklist_mode"

func modalChecklistMode(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag(settingModalChecklistMode, true)
}

func allChecklistItems(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	return slices.Collect(s.Records("checklist_item"))
}

func unfilteredChecklistItems(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	if found := s.Find("checklist_item", ""); len(found) > 0 {
		return found
	}
	return allChecklistItems(s)
}

func (p *Page) activeChecklistStateNames(s page.Snapshot) []string {
	if !p.modal || modalChecklistMode(s) || p.modalScoped {
		if cl, ok := p.activeChecklistRecord(s); ok {
			return checklisttree.ParseStatesFor(cl)
		}
	}
	return domain.ListStateNames(domain.DefaultTaskStates())
}

func (p *Page) unfilteredListRecords(s page.Snapshot) []domain.Record {
	listID := p.selectedListID()
	tree := lists.FilterTasks(s.TaskTree(), listID)
	items := lists.FilterChecklistItems(unfilteredChecklistItems(s), listID)
	if len(items) == 0 {
		return tree
	}
	return append(tree, items...)
}

// ActiveChecklistID returns the active checklist ID for new task creation.
func (p *Page) ActiveChecklistID() string {
	if p.modal && !p.modalScoped && strings.TrimSpace(p.activeListID) == "" {
		return ""
	}
	return p.selectedListID()
}

func (p *Page) selectedListID() string {
	return cmp.Or(strings.TrimSpace(p.activeListID), domain.DefaultTasksChecklistID)
}

func (p *Page) activeChecklistRecord(s page.Snapshot) (domain.Record, bool) {
	if s == nil {
		return domain.Record{}, false
	}
	return s.Record(domain.Ref{Kind: "checklist", ID: p.selectedListID()})
}

func (p *Page) activeChecklistConfig(s page.Snapshot) taskChecklistConfig {
	return checklistConfigFor(domain.Record{Kind: "task", Props: map[string]any{"checklistId": p.selectedListID()}}, s)
}

func (p *Page) listsSidebarVisibleFor(innerW int, s page.Snapshot) bool {
	if !lists.SidebarEnabled(s) || len(p.listsEntries(s)) == 0 {
		return false
	}
	if p.modal {
		if !modalChecklistMode(s) || p.modalScoped {
			return false
		}
		return lists.RailWidth(innerW) > 0
	}
	return lists.RailWidth(innerW) > 0
}

func (p *Page) listsSidebarVisible(s page.Snapshot) bool {
	if p.modal {
		w := max(0, p.area.W-2)
		if p.area.W == 0 {
			w = 70
		}
		return p.listsSidebarVisibleFor(w, s)
	}
	return p.listsSidebarVisibleFor(p.mainBody(s).W, s)
}

func (p *Page) listsFocused(s page.Snapshot) bool {
	return p.listsFocus && p.listsSidebarVisible(s)
}

func (p *Page) stepListsHorizontal(step int, s page.Snapshot) ([]page.Effect, bool) {
	if p.listsFocused(s) {
		if step > 0 {
			p.listsFocus = false
			return []page.Effect{page.Status{Text: "Tasks tree"}}, true
		}
		return nil, true
	}
	if !p.hubFocused(s) && step < 0 && p.listsSidebarVisible(s) {
		p.listsFocus = true
		return []page.Effect{page.Status{Text: "Lists"}}, true
	}
	return nil, false
}

func (p *Page) defaultModalListID(s page.Snapshot) string {
	if s == nil {
		return domain.DefaultTasksChecklistID
	}
	if id := p.b.stoodOn(); id != "" {
		if tk, ok := s.Record(domain.Ref{Kind: "task", ID: id}); ok && !tk.BoolProp("archived") {
			return domain.TaskChecklistID(tk)
		}
		if ci, ok := s.Record(domain.Ref{Kind: "checklist_item", ID: id}); ok && !ci.BoolProp("archived") {
			if cid := strings.TrimSpace(ci.StringProp("checklistId")); cid != "" {
				return cid
			}
		}
	}
	entries := p.listsEntries(s)
	if proj := strings.TrimSpace(settingText(s, "project.active")); proj != "" {
		for _, e := range entries {
			if !e.IsDefault && e.Pinned && strings.TrimSpace(e.Record.StringProp("projectId")) == proj {
				return e.ID
			}
		}
		if len(lists.FilterTasks(allTasks(s), domain.DefaultTasksChecklistID)) == 0 {
			for _, e := range entries {
				if !e.IsDefault && strings.TrimSpace(e.Record.StringProp("projectId")) == proj {
					return e.ID
				}
			}
		}
	}
	for _, e := range entries {
		if e.ID == domain.DefaultTasksChecklistID {
			return e.ID
		}
	}
	if len(entries) > 0 {
		return entries[0].ID
	}
	return domain.DefaultTasksChecklistID
}

func (p *Page) usesChecklistItems(listID string, s page.Snapshot) bool {
	if !p.modal || !modalChecklistMode(s) || strings.TrimSpace(listID) == "" {
		return false
	}
	if len(lists.FilterChecklistItems(allChecklistItems(s), listID)) > 0 {
		return true
	}
	return !s.Flag("ui.tasks_unified_checklists", true) && listID != domain.DefaultTasksChecklistID
}

func (p *Page) insertChecklistItem(listID, parentID, anchorID string, level int, above bool, s page.Snapshot) []page.Effect {
	initialState := "open"
	if cl, ok := s.Record(domain.Ref{Kind: "checklist", ID: listID}); ok && cl.Props != nil && cl.Props["states"] != nil {
		if states := domain.ParseListStates(cl.Props["states"]); len(states) > 0 {
			initialState = states[0].Name
		}
	}
	props := map[string]any{
		"title":       "",
		"body":        "",
		"checklistId": listID,
		"parentId":    parentID,
		"level":       max(1, level),
		"state":       initialState,
	}
	if cl, ok := s.Record(domain.Ref{Kind: "checklist", ID: listID}); ok {
		if pid := strings.TrimSpace(cl.StringProp("projectId")); pid != "" {
			props["projectId"] = pid
		}
	}
	return []page.Effect{page.Create{
		Kind:      "checklist_item",
		Props:     props,
		ParentID:  parentID,
		AnchorID:  anchorID,
		GroupProp: "checklistId",
		Above:     above,
	}}
}

func (p *Page) listScopedAllTasks(s page.Snapshot) []domain.Record {
	if p.modal && p.modalScoped && p.activeListID != "" {
		base := s.TaskTree()
		if len(base) == 0 {
			base = s.Find("task", "")
		}
		tasks := lists.FilterTasks(base, p.activeListID)
		items := lists.FilterChecklistItems(unfilteredChecklistItems(s), p.activeListID)
		if len(items) == 0 {
			return tasks
		}
		return append(tasks, items...)
	}
	if p.modal && !modalChecklistMode(s) {
		return allTasks(s)
	}
	listID := p.selectedListID()
	tasks := lists.FilterTasks(allTasks(s), listID)
	items := lists.FilterChecklistItems(allChecklistItems(s), listID)
	if len(items) == 0 {
		return tasks
	}
	return append(tasks, items...)
}

func (p *Page) selectListID(id string) {
	id = cmp.Or(strings.TrimSpace(id), domain.DefaultTasksChecklistID)
	if p.activeListID == id {
		return
	}
	p.activeListID, p.revealedID, p.screens = id, "", screens{}
	p.listIndex = -1
	p.b.selectAt(0, 0)
	p.oScroll.reset()
}

func (p *Page) selectListAt(idx int, s page.Snapshot) {
	if entries := p.listsEntries(s); len(entries) > 0 {
		idx = clamp(idx, len(entries))
		p.selectListID(entries[idx].ID)
		p.listIndex = idx
	}
}

// Keep the sidebar and task scope on the same checklist after removal.
func (p *Page) settleLists(s page.Snapshot) {
	if !p.listsFocus || p.b.isEditing() {
		return
	}
	entries := p.listsEntries(s)
	if len(entries) == 0 {
		return
	}
	id := p.selectedListID()
	if i := lists.IndexOf(entries, id); entries[i].ID == id {
		p.listIndex = i
	} else if p.listIndex >= 0 && p.activeListID != "" {
		p.selectListAt(p.listIndex, s)
	}
}

func (p *Page) listsFacts(s page.Snapshot, extra map[string]string) page.Facts {
	entries := p.listsEntries(s)
	at := lists.IndexOf(entries, p.selectedListID())
	extra["listsFocus"] = "true"
	f := page.Facts{
		ModeFor: "*", MarksMatches: true, NewKind: "checklist", Extra: extra,
		Cursor: page.Cursor{At: max(0, at), Size: len(entries), Chrome: 3, RowHeight: 1, ViewTop: 0, ViewBottom: max(0, len(entries)-1), HasViewport: true},
	}
	if at >= 0 && at < len(entries) {
		f.Focused, f.HasFocused = entries[at].Record, true
		extra["checklistId"] = entries[at].ID
	}
	p.addTasksGuards(&f, extra)
	return f
}

func (p *Page) listsCommand(c page.Command, s page.Snapshot) ([]page.Effect, bool) {
	switch c.Name {
	case "focus_lists":
		p.hubFocus, p.dockFocus, p.paneFilterFocus = false, false, false
		if !lists.SidebarEnabled(s) {
			p.listsFocus = true
			return []page.Effect{
				page.Patch{Ref: domain.Ref{Kind: "setting", ID: lists.SettingSidebar}, Props: map[string]any{"value": true}},
				page.Status{Text: "Tasks · Lists"},
			}, true
		}
		p.listsFocus = p.listsSidebarVisible(s)
		return []page.Effect{page.Status{Text: "Tasks · Lists"}}, true
	case "open_checklist":
		listID, taskID, _ := strings.Cut(c.Arg, "|")
		listID = strings.TrimSpace(listID)
		if p.modal {
			p.activeListID, p.modalScoped = listID, listID != ""
		} else if listID != "" {
			p.selectListID(listID)
			p.listsFocus = false
		}
		if taskID != "" {
			p.expandAncestors(taskID, p.listScopedAllTasks(s))
			if !p.b.selectByID(p.visible(s), taskID) {
				p.b.setPendingFocus(taskID)
			}
		} else {
			p.b.selectAt(0, len(p.visible(s)))
		}
		p.oScroll.reset()
		return nil, true
	case "lists_toggle":
		next := !lists.SidebarEnabled(s)
		if !next {
			p.listsFocus = false
		}
		msg := "Lists sidebar hidden"
		if next {
			msg = "Lists sidebar shown"
		}
		return []page.Effect{
			page.Patch{Ref: domain.Ref{Kind: "setting", ID: lists.SettingSidebar}, Props: map[string]any{"value": next}},
			page.Status{Text: msg},
		}, true
	case "lists_enter_tree":
		p.listsFocus = false
		return []page.Effect{page.Status{Text: "Tasks tree"}}, true
	}
	cl, hasCL := p.activeChecklistRecord(s)
	return lists.RecordCommand(c.Name, c.Arg, cl, hasCL)
}

func (p *Page) drawListsSidebar(c page.Canvas, r render.Rect, s page.Snapshot) {
	entries := p.listsEntries(s)
	if r.W < 6 || r.H < 2 || len(entries) == 0 {
		return
	}
	pal, focused, innerW := c.Palette, p.listsFocused(s) && c.Live, r.W-1
	c.Screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	border := pal.Border
	if focused {
		border = pal.Focus
	}
	c.Screen.DrawVLine(r.X+r.W-1, r.Y, r.H, border, pal.Bg)
	region(c, r, "lists")

	titleTone := "text"
	if focused {
		titleTone = "focus"
	}
	head := newBar(innerW).skip(1).text("LISTS", titleTone, "bold")
	if pad := innerW - head.used() - 5; pad > 0 {
		head.skip(pad)
	}
	head.text("+", "emerald", "bold").zone("list_new", "new", 0).skip(1)
	head.text("◂", "muted", "").zone("lists_toggle", "toggle", 0)
	p.drawBar(c, r.X, r.Y, innerW, "surface", head, s)

	footH := 0
	if r.H >= 4 {
		footH = 1
	}
	rows := lists.BuildRenderLines(entries, p.selectedListID(), focused, innerW, max(0, r.H-1-footH), colorName)
	for i, row := range rows {
		y := r.Y + 1 + i
		if row.Divider {
			p.drawBar(c, r.X, y, innerW, "", newBar(innerW).skip(1).text(strings.Repeat("─", max(1, innerW-2)), "muted", ""), s)
			continue
		}
		line := newBar(innerW).words(row.Words...)
		if row.Fill != "" {
			line.fill(row.Fill)
		}
		line.zone("list_row", row.ZoneID, row.Index)
		p.drawBar(c, r.X, y, innerW, row.Ground, line, s)
	}
	if footH > 0 {
		foot := newBar(innerW).skip(1)
		foot.text("+New", "emerald", "").zone("list_new", "new", 0).skip(2)
		foot.text("✎Edit", "cyan", "").zone("list_edit", "edit", 0).skip(2)
		foot.text("📌Pin", "amber", "").zone("list_pin", "pin", 0)
		p.drawBar(c, r.X, r.Y+r.H-1, innerW, "surface", foot, s)
	}
}
