package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func viewRig(t *testing.T) (*App, *store.Store) {
	t.Helper()
	a, st := newProjectsAppHarness(t)
	mustCreate(t, st, "project", "proj-a", map[string]any{"title": "Alpha", "color": "violet"})
	mustCreate(t, st, "task", "task-1", map[string]any{
		"title": "Ship the view record", "status": "in_progress", "priority": "p0", "projectId": "proj-a",
		"body": "Ship the view record.\n\nLayouts are data, and one renderer draws them all.",
	})
	mustCreate(t, st, "task", "task-2", map[string]any{"title": "Write the renderer", "status": "done", "parentId": "task-1"})
	mustCreate(t, st, "lane", "lane-0", map[string]any{"title": "first lane", "laneStatus": "review", "taskId": "task-1"})
	time.Sleep(2 * time.Millisecond)
	mustCreate(t, st, "lane", "lane-1", map[string]any{"title": "second lane", "laneStatus": "planned", "taskId": "task-1", "branch": "feat/view-record"})
	mustCreate(t, st, "question", "q-1", map[string]any{"title": "Which key opens the picker?", "status": "open", "taskId": "task-1"})
	mustCreate(t, st, "question", "q-2", map[string]any{"title": "Already answered", "status": "answered", "taskId": "task-1"})
	a.refreshCacheIfNeeded()
	a.openRecordShow(domain.Ref{Kind: "task", ID: "task-1"})
	return a, st
}

func frame(a *App) string { return strings.Join(frameRows(a), "\n") }

func wants(t *testing.T, screen string, has []string, hasNot ...string) {
	t.Helper()
	for _, text := range has {
		if !strings.Contains(screen, text) {
			t.Errorf("screen lacks %q\n%s", text, screen)
		}
	}
	for _, text := range hasNot {
		if strings.Contains(screen, text) {
			t.Errorf("screen has %q\n%s", text, screen)
		}
	}
}

// A task's page comes from the task.show record: its text, its subtasks, lanes and open
// questions (each a query), its project (a value through a reference), then every property.
func TestTaskShowIsDrawnFromItsViewRecord(t *testing.T) {
	a, _ := viewRig(t)
	a.SetSize(140, 56)
	wants(t, frame(a), []string{
		"Ship the view record", " in_progress ", " p0 ", " Alpha ", "Layouts are data, and one renderer draws them all.",
		"SUBTASKS (1)", "Write the renderer", "LANES (2)", "second lane", "feat/view-record",
		"OPEN QUESTIONS (1)", "Which key opens the picker?", "PROPERTIES", "projectId            ↗ Alpha",
	})

	// A lane in review is cyan, as on the Tasks page: the square at the top, the square in
	// its row and the word beside it. Lanes keep the order they were made in.
	rows := frameRows(a)
	cyan := a.ui.cache.palette.Cyan
	for mark, cells := range map[string][]int{"▪▫": {0}, "▪ review": {0, 2}} {
		y := rowWith(rows, mark)
		if y < 0 {
			t.Fatalf("no row with %q", mark)
		}
		x := len([]rune(rows[y][:strings.Index(rows[y], mark)]))
		for _, dx := range cells {
			if fg := a.screen.CellAt(x+dx, y).FG; fg != cyan {
				t.Errorf("%q cell %d is drawn in %x, want cyan %x", mark, dx, uint32(fg), uint32(cyan))
			}
		}
	}

	// The cursor starts on the text, which is the task's; the next spot is the subtask, and
	// actions follow the cursor there.
	if rec, _ := a.focusedRecord(); rec.ID != "task-1" {
		t.Fatalf("focused %s, want task-1", rec.Ref())
	}
	press(a, "j")
	if rec, _ := a.focusedRecord(); rec.ID != "task-2" {
		t.Fatalf("focused %s after j, want the subtask task-2", rec.Ref())
	}
	press(a, "enter")
	if ref := a.showRef(); ref.ID != "task-2" {
		t.Fatalf("enter on the subtask shows %s, want task-2", ref)
	}
}

// g V lists the views, those for the noun first; choosing the generic one is the way back to
// the plain record page. It runs view.use, which writes the noun's views.
func TestViewPickerSetsTheNounsView(t *testing.T) {
	a, st := viewRig(t)
	press(a, "g", "V")
	items := pickerItems(a)
	if len(items) < 2 || items[0].ID != "task.show" || items[1].ID != "record.show" {
		t.Fatalf("picker lists %+v, want task.show then record.show first", items)
	}
	press(a, "down")
	pickFocused(a)
	noun, err := st.Get(context.Background(), domain.Ref{Kind: "noun", ID: "task"})
	if err != nil || noun.NounSchema().Views["show"] != "record.show" {
		t.Fatalf("noun:task views = %v (%v), want show: record.show", noun.Props["views"], err)
	}
	wants(t, frame(a), []string{"direct · ", "PROPERTIES"}, "SUBTASKS (")
}

// A view is a record like any other: an edit shows on the next frame, and a layout that
// cannot be drawn leaves the generic page with a line that names the bad node.
func TestEditedAndBrokenViews(t *testing.T) {
	ctx := context.Background()
	a, st := viewRig(t)
	layout := func(text string) map[string]any {
		return map[string]any{"layout": map[string]any{"show": "stack", "parts": []any{
			map[string]any{"show": "text", "text": text},
			map[string]any{"use": "record.details"},
		}}}
	}
	if _, err := st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.show"}, layout("MY OWN {title} / {projectId.title}")); err != nil {
		t.Fatal(err)
	}
	wants(t, frame(a), []string{"MY OWN Ship the view record / Alpha", "PROPERTIES"}, "SUBTASKS (")

	st.GuardWrites("view", nil) // as if it was saved before layouts were checked
	broken := layout("x")
	broken["layout"].(map[string]any)["parts"].([]any)[0].(map[string]any)["show"] = "tabel"
	if _, err := st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.show"}, broken); err != nil {
		t.Fatal(err)
	}
	wants(t, frame(a), []string{`view task.show: layout.parts[0]: unknown component "tabel"`, "showing record.show", "direct · ", "PROPERTIES"})
}
