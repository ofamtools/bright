package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
)

func TestYankCopyPasteAndNoSingleYDuplicate(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	_, err := st.Create(ctx, "task", "tk-yank-1", map[string]any{
		"title":  "Original Task",
		"body":   "Original Task Body",
		"status": "in_progress",
		"level":  1,
		"order":  10,
	})
	if err != nil {
		t.Fatalf("create task 1: %v", err)
	}
	_, err = st.Create(ctx, "task", "tk-yank-2", map[string]any{
		"title":  "Second Task",
		"status": "todo",
		"level":  1,
		"order":  20,
	})
	if err != nil {
		t.Fatalf("create task 2: %v", err)
	}

	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.refreshCacheIfNeeded()

	// Single `y` MUST NOT duplicate anymore (buffers pending `y` chord for `yy`).
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	a.refreshCacheIfNeeded()
	if got := a.tasksFacts().Cursor.Size; got != 2 {
		t.Fatalf("single `y` must NOT duplicate task, got %d tasks", got)
	}
	if a.keymap.Pending() != "y" {
		t.Fatalf("expected pending chord 'y' after first y, got %q", a.keymap.Pending())
	}

	// Second `y` (`yy`) copies the focused task to yank register!
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.yankRec == nil || a.ui.yankRec.ID != "tk-yank-1" {
		t.Fatalf("expected yy to copy tk-yank-1, got %+v", a.ui.yankRec)
	}
	if a.ui.yankText != "Original Task Body" {
		t.Fatalf("expected yankText=%q, got %q", "Original Task Body", a.ui.yankText)
	}
	a.refreshCacheIfNeeded()
	if got := a.tasksFacts().Cursor.Size; got != 2 {
		t.Fatalf("yy copy alone must not create a new task, got %d", got)
	}

	// Press `p` -> pastes a copy directly below Original Task (index 1, before Second Task)!
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	a.refreshCacheIfNeeded()
	list := a.ui.cache.tasks
	if len(list) != 3 {
		t.Fatalf("expected p to paste 3rd task, got %d", len(list))
	}
	if list[1].Title() != "Original Task" || list[1].ID == "tk-yank-1" {
		t.Fatalf("expected pasted task at index 1 with same title and new ID, got %+v", list[1])
	}
	if list[2].ID != "tk-yank-2" {
		t.Fatalf("expected Second Task pushed to index 2, got %+v", list[2])
	}

	// Switch to Feed page and press `p` -> pastes yanked text into Feed composer!
	a.ui.page = pageFeed
	a.composer.Clear()
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if got := a.composer.Text(); got != "Original Task Body" {
		t.Fatalf("expected p on Feed to paste yanked text into composer, got %q", got)
	}
}

func TestTodayTTogglesAndRemovesTodayFromHistoryPreservingPastDays(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	today := todayISO()
	yesterday := time.Now().Local().AddDate(0, 0, -1).Format("2006-01-02")

	tk, err := st.Create(ctx, "task", "tk-today-toggle", map[string]any{
		"title":        "Toggle Today Task",
		"status":       "in_progress",
		"todayDate":    yesterday,
		"todayHistory": []string{yesterday},
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.refreshCacheIfNeeded()

	// 1. First `t d` marks task for Today (adds today to todayHistory while keeping yesterday).
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: tk.ID})
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if rec.StringProp("todayDate") != today || !taskOnDate(rec, today) || !taskOnDate(rec, yesterday) {
		t.Fatalf("expected first t d to mark task for today (%s) preserving yesterday (%s): props=%+v", today, yesterday, rec.Props)
	}

	// 2. Second `t d` toggles Today OFF AND removes today from todayHistory (preserving yesterday!).
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	rec, err = st.Get(ctx, domain.Ref{Kind: "task", ID: tk.ID})
	if err != nil {
		t.Fatalf("get task after toggle off: %v", err)
	}
	if taskOnDate(rec, today) {
		t.Fatalf("expected second t d to remove task from today (%s), still matched: props=%+v", today, rec.Props)
	}
	dates := taskDates(rec)
	if slices.Contains(dates, today) {
		t.Fatalf("expected today (%s) removed from todayHistory, still present: %v", today, dates)
	}
	if !slices.Contains(dates, yesterday) {
		t.Fatalf("expected yesterday (%s) preserved in todayHistory, got %v", yesterday, dates)
	}
	if rec.StringProp("todayDate") != yesterday {
		t.Fatalf("expected todayDate to fall back to %s, got %q", yesterday, rec.StringProp("todayDate"))
	}

	// 3. Also verify `t d` on Today page removes today from todayHistory too!
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'}) // re-add to Today
	a.ui.page = pageToday
	a.refreshCacheIfNeeded()
	if len(a.todayTasksForDate(today)) != 1 {
		t.Fatalf("expected 1 task on Today page before toggle")
	}
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.refreshCacheIfNeeded()
	if len(a.todayTasksForDate(today)) != 0 {
		t.Fatalf("expected 0 tasks on Today page after pressing t d, got %+v", a.todayTasksForDate(today))
	}
}

func TestTasksTodayViewIncludesFullAncestorChainAndAutoMarksNewTasks(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	today := todayISO()

	// Build 3-level hierarchy: Grandparent -> Parent -> Child (only Child explicitly Today) + unrelated task.
	gp, _ := st.Create(ctx, "task", "tk-gp", map[string]any{
		"title": "Grandparent Goal", "status": "todo", "level": 1, "order": 10,
	})
	par, _ := st.Create(ctx, "task", "tk-par", map[string]any{
		"title": "Parent Feature", "status": "todo", "level": 2, "parentId": gp.ID, "order": 20,
	})
	child, _ := st.Create(ctx, "task", "tk-child", map[string]any{
		"title": "Today Leaf Task", "status": "in_progress", "level": 3, "parentId": par.ID, "order": 30,
		"todayDate": today, "todayHistory": []string{today},
	})
	_, _ = st.Create(ctx, "task", "tk-other", map[string]any{
		"title": "Unrelated Backlog", "status": "todo", "level": 1, "order": 40,
	})

	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SetToday(today))
	a.refreshCacheIfNeeded()

	// 1. Full parent chain (Grandparent -> Parent -> Child) appears in tree order; unrelated task excluded.
	visibleRows := func() []domain.Record {
		n := a.tasksFacts().Cursor.Size
		out := make([]domain.Record, 0, n)
		for i := range n {
			a.tell(pageTasks, page.Select{Index: i})
			if rec, ok := a.focusedRecord(); ok {
				out = append(out, rec)
			}
		}
		return out
	}
	vis := visibleRows()
	if len(vis) != 3 || vis[0].ID != gp.ID || vis[1].ID != par.ID || vis[2].ID != child.ID {
		ids := make([]string, len(vis))
		for i, r := range vis {
			ids[i] = r.ID
		}
		t.Fatalf("expected [tk-gp tk-par tk-child] in Today Tasks view, got %v", ids)
	}
	todayList := a.todayTasksForDate(today)
	if len(todayList) != 3 || todayList[0].ID != gp.ID || todayList[1].ID != par.ID || todayList[2].ID != child.ID {
		t.Fatalf("expected todayTasksForDate to preserve ancestor chain, got %d items", len(todayList))
	}

	// 2. Pressing `o` while in Today view auto-marks the new task as Today and keeps it visible & focused!
	a.tell(pageTasks, tasks.SelectTask(2)) // focus tk-child
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	newID := a.tasksFacts().Extra["editID"]
	if !a.tasksEditing() || newID == "" {
		t.Fatalf("expected inline editing started on newly inserted Today task")
	}
	for _, r := range "Auto Marked Today" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	created, err := st.Get(ctx, domain.Ref{Kind: "task", ID: newID})
	if err != nil {
		t.Fatalf("get newly inserted task: %v", err)
	}
	if !taskOnDate(created, today) || created.StringProp("todayDate") != today {
		t.Fatalf("expected new task created in Today view to be auto-marked for %s, got props=%+v", today, created.Props)
	}
	a.refreshCacheIfNeeded()
	visAfter := visibleRows()
	foundNew := false
	for _, tk := range visAfter {
		if tk.ID == newID {
			foundNew = true
			break
		}
	}
	if !foundNew {
		t.Fatalf("expected auto-marked Today task %s to stay visible in Today view", newID)
	}

	// 3. quickCreateRefRecord("task", ...) while in Today view also auto-marks as Today!
	quickTask, err := a.quickCreateRefRecord("task", "Quick Today Task")
	if err != nil {
		t.Fatalf("quickCreateRefRecord task: %v", err)
	}
	if !taskOnDate(quickTask, today) {
		t.Fatalf("expected quick-created task in Today view to be auto-marked for %s, got props=%+v", today, quickTask.Props)
	}
}

func TestTodayModeAutoAssignsEveryCreationPathAndStaysVisibleOnEnter(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	today := todayISO()

	// Seed an in_progress Today root so Active + Today view has a starting row.
	root, _ := st.Create(ctx, "task", "tk-root-today", map[string]any{
		"title": "Root Today", "status": "in_progress", "level": 1, "order": 10,
		"todayDate": today, "todayHistory": []string{today},
	})
	a.ui.page = pageTasks
	a.reloadCache()
	a.tell(pageTasks, tasks.HubAction("task.hub_cycle_view", "active"))
	a.tell(pageTasks, tasks.SetToday(today))
	a.refreshCacheIfNeeded()

	// 1. Active + Today mode: press o, type task 1, press Enter (commit_and_new), type task 2, press Esc.
	// BOTH tasks must be assigned Today AND BOTH must remain visible (no disappearing on Enter!).
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	id1 := a.tasksFacts().Extra["editID"]
	for _, r := range "First Today Task" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	id2 := a.tasksFacts().Extra["editID"]
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("expected two distinct created tasks on o + enter, got id1=%q id2=%q", id1, id2)
	}
	for _, r := range "Second Today Task" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.refreshCacheIfNeeded()

	for _, id := range []string{id1, id2} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if rec.StringProp("todayDate") != today {
			t.Fatalf("task %s (%q) expected todayDate=%s, got %q", id, rec.Title(), today, rec.StringProp("todayDate"))
		}
	}
	n := a.tasksFacts().Cursor.Size
	if n != 3 {
		t.Fatalf("expected all 3 tasks (root + 2 created) visible in Active+Today after Enter, got %d", n)
	}

	// 2. Tasks modal (T) while Today mode is active still auto-assigns Today!
	a.openTasksModal()
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	modalID := a.tasksFacts().Extra["editID"]
	for _, r := range "Modal Today Task" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.closeTasksModal()
	if rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: modalID}); err != nil || rec.StringProp("todayDate") != today {
		t.Fatalf("modal-created task while Today mode active expected todayDate=%s, got %+v err=%v", today, rec.Props, err)
	}

	// 3. runAction("task.create", ...) while Today mode is active auto-assigns Today!
	if err := a.runAction("task.create", map[string]any{"title": "Action Today Task"}); err != nil {
		t.Fatalf("runAction task.create: %v", err)
	}
	a.reloadCache()
	foundActionTask := false
	for _, tk := range a.ui.cache.tasks {
		if tk.Title() == "Action Today Task" {
			foundActionTask = true
			if tk.StringProp("todayDate") != today {
				t.Fatalf("task.create in Today mode expected todayDate=%s, got %q", today, tk.StringProp("todayDate"))
			}
		}
	}
	if !foundActionTask {
		t.Fatalf("Action Today Task not found")
	}

	// 4. Outdenting a child that inherited Today from its parent preserves Today directly on the task!
	sub, _ := st.Create(ctx, "task", "tk-sub-inherit", map[string]any{
		"title": "Inherited Sub", "status": "todo", "level": 2, "order": 10, "parentId": root.ID,
	})
	a.reloadCache()
	if err := a.runAction("task.outdent", map[string]any{"id": sub.ID, "todayDate": today}); err != nil {
		t.Fatalf("outdent: %v", err)
	}
	outdented, _ := st.Get(ctx, sub.Ref())
	if outdented.StringProp("parentId") != "" || outdented.StringProp("todayDate") != today {
		t.Fatalf("outdented task in Today mode expected parentId='' and todayDate=%s, got parent=%q todayDate=%q",
			today, outdented.StringProp("parentId"), outdented.StringProp("todayDate"))
	}

	// 5. Today page (`g y`) `a` picker ensure-mode never toggles a newly created Today task back off!
	a.ui.page = pageToday
	a.reloadCache()
	created, err := a.quickCreateRefRecord("task", "Today Picker New Task")
	if err != nil {
		t.Fatalf("quickCreateRefRecord on Today page: %v", err)
	}
	if err := a.runAction("task.mark_today", map[string]any{"id": created.ID, "ensure": true, "date": today}); err != nil {
		t.Fatalf("task.mark_today ensure: %v", err)
	}
	afterEnsure, _ := st.Get(ctx, created.Ref())
	if afterEnsure.StringProp("todayDate") != today {
		t.Fatalf("Today page add picker must keep todayDate=%s (not toggle off), got %q", today, afterEnsure.StringProp("todayDate"))
	}
}
