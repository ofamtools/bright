package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
)

func TestYankCopyPasteAndNoSingleYDuplicate(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "1")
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
	a.ui.taskIdx = 0
	a.refreshCacheIfNeeded()

	// Single `y` MUST NOT duplicate anymore (buffers pending `y` chord for `yy`).
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	a.refreshCacheIfNeeded()
	if got := len(a.visibleTasks()); got != 2 {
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
	if got := len(a.visibleTasks()); got != 2 {
		t.Fatalf("yy copy alone must not create a new task, got %d", got)
	}

	// Press `p` -> pastes a copy directly below Original Task (index 1, before Second Task)!
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	a.refreshCacheIfNeeded()
	tasks := a.visibleTasks()
	if len(tasks) != 3 {
		t.Fatalf("expected p to paste 3rd task, got %d", len(tasks))
	}
	if tasks[1].Title() != "Original Task" || tasks[1].ID == "tk-yank-1" {
		t.Fatalf("expected pasted task at index 1 with same title and new ID, got %+v", tasks[1])
	}
	if tasks[2].ID != "tk-yank-2" {
		t.Fatalf("expected Second Task pushed to index 2, got %+v", tasks[2])
	}

	// Switch to Feed page and press `p` -> pastes yanked text into Feed composer!
	a.ui.page = pageFeed
	a.ui.composerBuf.Clear()
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if got := a.ui.composerBuf.String(); got != "Original Task Body" {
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
	a.ui.taskIdx = 0
	a.refreshCacheIfNeeded()

	// 1. First `t` marks task for Today (adds today to todayHistory while keeping yesterday).
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: tk.ID})
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if rec.StringProp("todayDate") != today || !taskOnDate(rec, today) || !taskOnDate(rec, yesterday) {
		t.Fatalf("expected first t to mark task for today (%s) preserving yesterday (%s): props=%+v", today, yesterday, rec.Props)
	}

	// 2. Second `t` toggles Today OFF AND removes today from todayHistory (preserving yesterday!).
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	rec, err = st.Get(ctx, domain.Ref{Kind: "task", ID: tk.ID})
	if err != nil {
		t.Fatalf("get task after toggle off: %v", err)
	}
	if taskOnDate(rec, today) {
		t.Fatalf("expected second t to remove task from today (%s), still matched: props=%+v", today, rec.Props)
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

	// 3. Also verify `t` on Today page removes today from todayHistory too!
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'}) // re-add to Today
	a.ui.page = pageToday
	a.ui.todayDate = today
	a.ui.todayIdx = 0
	a.refreshCacheIfNeeded()
	if len(a.todayTasksForDate(today)) != 1 {
		t.Fatalf("expected 1 task on Today page before toggle")
	}
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.refreshCacheIfNeeded()
	if len(a.todayTasksForDate(today)) != 0 {
		t.Fatalf("expected 0 tasks on Today page after pressing t, got %+v", a.todayTasksForDate(today))
	}
}
