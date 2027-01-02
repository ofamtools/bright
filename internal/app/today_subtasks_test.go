package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/tasks"
)

func TestTodayKeysOnASubtaskNameTheParent(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	mark := map[string]any{"title": "Marked Parent", "level": 1, "order": 10, "todayDate": todayISO(), "todayHistory": []string{todayISO()}}
	_, _ = st.Create(ctx, "task", "tk-parent", mark)
	_, _ = st.Create(ctx, "task", "tk-sub", map[string]any{"title": "Sub", "level": 2, "order": 20, "parentId": "tk-parent"})
	a.ui.page = pageTasks
	press := func(key string) string {
		a.reloadCache()
		a.tell(pageTasks, tasks.SelectTask(1))
		for _, k := range strings.Fields(key) {
			a.HandleKeyForTest(keymap.Key{Name: k, Rune: rune(k[0])})
		}
		return a.ui.statusMsg
	}
	get := func() domain.Record {
		r, err := st.Get(ctx, domain.Ref{Kind: "task", ID: "tk-sub"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	for _, key := range []string{"t d", "R"} {
		if msg := press(key); !strings.Contains(msg, "through its parent Marked Parent") {
			t.Errorf("%s says %q, want the parent's name", key, msg)
		}
		all, _ := st.List(ctx, domain.Query{Kind: "task"})
		if len(taskDates(get())) != 0 || len(all) != 2 {
			t.Fatalf("%s must change nothing: dates %v, %d tasks", key, taskDates(get()), len(all))
		}
	}

	// A subtask with its own mark loses it and is told that it stays.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "task", ID: "tk-sub"}, "todayDate", todayISO())
	if msg := press("t d"); !strings.Contains(msg, "stays on Today through its parent Marked Parent") || len(taskDates(get())) != 0 {
		t.Errorf("t d says %q, dates %v", msg, taskDates(get()))
	}

	// A subtask added in the Today filter needs no mark of its own.
	a.tell(pageTasks, tasks.SetToday(todayISO()))
	press("o")
	id := a.tasksFacts().Extra["editID"]
	if added, err := st.Get(ctx, domain.Ref{Kind: "task", ID: id}); err != nil || added.StringProp("parentId") != "tk-parent" || len(taskDates(added)) != 0 {
		t.Errorf("added %+v, %v", added, err)
	}
}

func TestTasksTodayFilterSwitchesAssignedAndCreatedModifiedEndToEnd(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	today := todayISO()

	// Create one assigned task and one newly created (unassigned) task.
	_, _ = st.Create(ctx, "task", "tk-assigned", map[string]any{
		"title": "Assigned Today", "level": 1, "order": 10,
		"todayDate": today, "todayHistory": []string{today},
	})
	_, _ = st.Create(ctx, "task", "tk-created", map[string]any{
		"title": "Created Today Unassigned", "level": 1, "order": 20,
	})
	a.ui.page = pageTasks
	a.reloadCache()

	// Y turns Today filter on in Assigned view: only tk-assigned shows.
	a.HandleKeyForTest(keymap.Key{Name: "Y", Rune: 'Y'})
	if f := a.tasksFacts(); f.Extra["todayView"] != domain.TodayViewAssigned || f.Cursor.Size != 1 || f.Focused.ID != "tk-assigned" {
		t.Fatalf("after Y: facts=%+v size=%d focused=%s", f.Extra, f.Cursor.Size, f.Focused.ID)
	}

	// t y switches to Created & Modified: both tasks created today show.
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if f := a.tasksFacts(); f.Extra["todayView"] != domain.TodayViewCreatedModified || f.Cursor.Size != 2 {
		t.Fatalf("after t y: facts=%+v size=%d", f.Extra, f.Cursor.Size)
	}

	// Creating a task with `o` in Created & Modified stays visible without stamping todayDate.
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	newID := a.tasksFacts().Extra["editID"]
	if newID == "" {
		t.Fatal("expected inline create to start editing a new task")
	}
	created, err := st.Get(ctx, domain.Ref{Kind: "task", ID: newID})
	if err != nil {
		t.Fatalf("get created task: %v", err)
	}
	if created.StringProp("todayDate") != "" {
		t.Fatalf("task created in Created & Modified must not auto-stamp todayDate, got %q", created.StringProp("todayDate"))
	}
}

// The key keeps its meaning whatever row is focused on Tasks, and does nothing elsewhere.
func TestTodayViewKeyResolvesForEveryFocusedKind(t *testing.T) {
	res := keymap.NewResolver(catalog.NewDefault(), nil)
	feed := func(page, kind string) string {
		res.Reset()
		facts := domain.Facts{
			Page: page, MajorMode: "normal", MinorModes: []string{"minor." + kind}, FocusedKind: kind, HasFocus: kind != "",
		}
		_ = res.Feed("t", facts)
		return res.Feed("y", facts).Binding.Action
	}
	const want = "task.hub_cycle_today_view"
	for _, kind := range []string{"", "task", "lane", "run", "pane", "turn", "question", "document", "pr", "snippet", "link", "video"} {
		if got := feed("tasks", kind); got != want {
			t.Errorf("t y on a %q row runs %q, want %q", kind, got, want)
		}
	}
	if got := feed("agents", "pane"); got == want {
		t.Errorf("t y on Agents runs %q", got)
	}
}
