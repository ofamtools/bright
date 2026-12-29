package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestTaskTreeFoldKeysOnTasksPageAndModal(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Verify ui.tasks_tree_folding is seeded true.
	setRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_tree_folding"})
	if err != nil || !setRec.BoolProp("value") {
		t.Fatalf("expected seeded setting ui.tasks_tree_folding=true, got rec=%+v err=%v", setRec, err)
	}

	// Seed a 2-tree hierarchy: root1 -> child1 -> grand1, root2 -> leaf2.
	for _, row := range []struct {
		id    string
		props map[string]any
	}{
		{"root1", map[string]any{"title": "Part One", "status": "todo", "priority": "p1", "level": 1, "order": 10}},
		{"child1", map[string]any{"title": "Hook Beat", "status": "todo", "priority": "p1", "level": 2, "order": 10, "parentId": "root1"}},
		{"grand1", map[string]any{"title": "Stat Detail", "status": "todo", "priority": "p1", "level": 3, "order": 10, "parentId": "child1"}},
		{"root2", map[string]any{"title": "Part Two", "status": "todo", "priority": "p1", "level": 1, "order": 20}},
		{"leaf2", map[string]any{"title": "Chain Beat", "status": "todo", "priority": "p1", "level": 2, "order": 10, "parentId": "root2"}},
	} {
		if _, err := st.Create(ctx, "task", row.id, row.props); err != nil {
			t.Fatal(err)
		}
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	useTasksLayout(t, a, "split") // the hidden-count badge is part of the split tree
	a.SetSize(140, 36)
	a.ui.page = pageTasks

	render := func() string {
		var sink bytes.Buffer
		a.RenderFrame(&sink)
		return screenText(a)
	}
	press := func(names ...string) {
		for _, n := range names {
			var r rune
			if len(n) == 1 {
				r = rune(n[0])
			} else if n == "space" {
				r = ' '
			}
			a.HandleKeyForTest(keymap.Key{Name: n, Rune: r})
		}
	}

	// Initially all 5 tasks visible on [4] Tasks.
	scr := render()
	if !strings.Contains(scr, "Hook Beat") || !strings.Contains(scr, "Stat Detail") || !strings.Contains(scr, "▾") {
		t.Fatalf("expected expanded tree on [4] Tasks:\n%s", scr)
	}

	// Press space on Part One -> collapses Hook Beat & Stat Detail, shows ▸ and +2.
	press("space")
	scr = render()
	if strings.Contains(scr, "Hook Beat") || strings.Contains(scr, "Stat Detail") {
		t.Fatalf("space should collapse Part One subtasks:\n%s", scr)
	}
	if !strings.Contains(scr, "▸") || !strings.Contains(scr, "+2") {
		t.Fatalf("expected collapsed ▸ and +2 badge:\n%s", scr)
	}

	// Press z o -> expands Part One again.
	press("z", "o")
	scr = render()
	if !strings.Contains(scr, "Hook Beat") || !strings.Contains(scr, "Stat Detail") {
		t.Fatalf("z o should expand Part One subtasks:\n%s", scr)
	}

	// Press z M -> collapses all trees (both Part One and Part Two).
	press("z", "M")
	scr = render()
	if strings.Contains(scr, "Hook Beat") || strings.Contains(scr, "Chain Beat") {
		t.Fatalf("z M should collapse all trees:\n%s", scr)
	}
	if a.tasksFacts().Cursor.Size != 2 {
		t.Fatalf("after z M cursor size = %d, want 2", a.tasksFacts().Cursor.Size)
	}

	// Open Tasks modal (T) -> shares collapsed state; z R expands all inside modal!
	press("T")
	if !a.ui.tasksModalOpen() {
		t.Fatalf("expected Tasks modal open")
	}
	scr = render()
	if strings.Contains(scr, "Hook Beat") || !strings.Contains(scr, "+2") {
		t.Fatalf("Tasks modal should reflect collapsed state:\n%s", scr)
	}
	press("z", "R")
	scr = render()
	if !strings.Contains(scr, "Hook Beat") || !strings.Contains(scr, "Chain Beat") {
		t.Fatalf("z R inside Tasks modal should expand all:\n%s", scr)
	}
	// space inside Tasks modal toggles collapse on Part One.
	press("space")
	scr = render()
	if strings.Contains(scr, "Hook Beat") || !strings.Contains(scr, "+2") {
		t.Fatalf("space inside Tasks modal should collapse Part One:\n%s", scr)
	}
	press("esc") // close modal

	// Turning ui.tasks_tree_folding off shows everything expanded immediately.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_tree_folding"}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	scr = render()
	if !strings.Contains(scr, "Hook Beat") || !strings.Contains(scr, "Stat Detail") {
		t.Fatalf("disabling ui.tasks_tree_folding should show all tasks:\n%s", scr)
	}
}
