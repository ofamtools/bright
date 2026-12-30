package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type searchFakeSnap struct {
	*fakeSnap
	search string
}

func (s *searchFakeSnap) Search() string { return s.search }

func makeTreeRecords() []domain.Record {
	return []domain.Record{
		rec("task", "root1", map[string]any{"title": "Part 1", "status": "todo", "priority": "p1", "level": 1, "order": 10}),
		rec("task", "child1", map[string]any{"title": "Hook", "status": "todo", "priority": "p1", "level": 2, "order": 10, "parentId": "root1"}),
		rec("task", "grand1", map[string]any{"title": "Stat 181k", "status": "todo", "priority": "p1", "level": 3, "order": 10, "parentId": "child1"}),
		rec("task", "child2", map[string]any{"title": "7% Mystery", "status": "todo", "priority": "p1", "level": 2, "order": 20, "parentId": "root1"}),
		rec("task", "root2", map[string]any{"title": "Part 2", "status": "todo", "priority": "p1", "level": 1, "order": 20}),
		rec("task", "leaf2", map[string]any{"title": "ContextChain", "status": "todo", "priority": "p1", "level": 2, "order": 10, "parentId": "root2"}),
	}
}

func renderPageText(p page.Page, s page.Snapshot, w, h int) string {
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	return screenPlain(scr)
}

func TestTaskTreeFoldToggleAllSharedModalAndAutoExpand(t *testing.T) {
	fullSpec, modalSpec := Specs()
	full := fullSpec.New()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_tree_folding"] = true
	s.records["task"] = makeTreeRecords()

	// All 6 tasks visible initially; expanded parents render ▾.
	if f := full.Facts(s); f.Cursor.Size != 6 || f.Focused.ID != "root1" {
		t.Fatalf("initial size=%d focused=%s, want 6 root1", f.Cursor.Size, f.Focused.ID)
	}
	if out := renderPageText(full, s, 140, 30); !strings.Contains(out, "▾") || !strings.Contains(out, "Stat 181k") {
		t.Fatalf("expected expanded tree markers and grandchild:\n%s", out)
	}

	// Toggle fold on root1 hides child1, grand1, child2 (3 descendants) on BOTH full page and modal.
	eff := full.Do(Fold("toggle", "root1"), s)
	if len(eff) != 1 {
		t.Fatalf("fold toggle effects = %#v", eff)
	}
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "3 subtasks hidden") {
		t.Fatalf("unexpected fold status: %#v", eff[0])
	}
	if f := full.Facts(s); f.Cursor.Size != 3 || f.Focused.ID != "root1" {
		t.Fatalf("after collapse root1: size=%d focused=%s, want 3 root1", f.Cursor.Size, f.Focused.ID)
	}
	if mf := modal.Facts(s); mf.Cursor.Size != 3 || mf.Focused.ID != "root1" {
		t.Fatalf("modal should share collapsed state: size=%d focused=%s", mf.Cursor.Size, mf.Focused.ID)
	}
	fullOut := renderPageText(full, s, 140, 30)
	if !strings.Contains(fullOut, "▸") || !strings.Contains(fullOut, "+3") || strings.Contains(fullOut, "Stat 181k") {
		t.Fatalf("expected collapsed chevron +3 and hidden children on full page:\n%s", fullOut)
	}
	modalOut := renderPageText(modal, s, 90, 24)
	if !strings.Contains(modalOut, "▸") || !strings.Contains(modalOut, "+3") || strings.Contains(modalOut, "Stat 181k") {
		t.Fatalf("expected collapsed chevron +3 and hidden children in modal:\n%s", modalOut)
	}

	// Expand root1 from modal -> full page sees all 6 again.
	modal.Do(Fold("expand", "root1"), s)
	if f := full.Facts(s); f.Cursor.Size != 6 {
		t.Fatalf("after modal expand: full size=%d, want 6", f.Cursor.Size)
	}

	// Toggle on a leaf (grand1) collapses its enclosing parent (child1) and focuses child1.
	full.Do(page.Select{Index: 2}, s) // grand1
	full.Do(Fold("toggle", ""), s)
	if f := full.Facts(s); f.Cursor.Size != 5 || f.Focused.ID != "child1" {
		t.Fatalf("leaf toggle should collapse parent child1: size=%d focused=%s", f.Cursor.Size, f.Focused.ID)
	}

	// Collapse all from child1 -> only 2 roots visible, focus moves to visible ancestor root1.
	full.Do(Fold("collapse_all", ""), s)
	if f := full.Facts(s); f.Cursor.Size != 2 || f.Focused.ID != "root1" {
		t.Fatalf("collapse_all: size=%d focused=%s, want 2 root1", f.Cursor.Size, f.Focused.ID)
	}

	// Open(grand1) auto-expands ancestors (root1 + child1) and selects grand1.
	full.Do(Open("grand1"), s)
	if f := full.Facts(s); f.Focused.ID != "grand1" || f.Cursor.Size != 5 {
		t.Fatalf("Open(grand1) should auto-expand root1+child1 (leaving root2 collapsed): size=%d focused=%s", f.Cursor.Size, f.Focused.ID)
	}

	// Created child under collapsed root2 auto-expands root2.
	newChild := rec("task", "leaf2b", map[string]any{"title": "New Sub", "status": "todo", "priority": "p1", "level": 2, "order": 20, "parentId": "root2"})
	s.records["task"] = append(s.records["task"], newChild)
	s.version++
	full.Do(page.Created{Record: newChild}, s)
	if f := full.Facts(s); f.Focused.ID != "leaf2b" || f.Cursor.Size != 7 {
		t.Fatalf("Created under collapsed parent should auto-expand: size=%d focused=%s", f.Cursor.Size, f.Focused.ID)
	}
	full.Do(page.Command{Name: "commit"}, s)

	// Collapse all, then expand all -> all 7 visible.
	full.Do(Fold("collapse_all", ""), s)
	if f := full.Facts(s); f.Cursor.Size != 2 {
		t.Fatalf("collapse_all size=%d, want 2", f.Cursor.Size)
	}
	full.Do(Fold("expand_all", ""), s)
	if f := full.Facts(s); f.Cursor.Size != 7 {
		t.Fatalf("expand_all size=%d, want 7", f.Cursor.Size)
	}
}

func TestTaskTreeFoldSearchBypassOptOutAndCycles(t *testing.T) {
	fullSpec, _ := Specs()
	full := fullSpec.New()
	base := newFakeSnap()
	base.flags["ui.tasks_tree_folding"] = true
	base.records["task"] = makeTreeRecords()
	s := &searchFakeSnap{fakeSnap: base}

	full.Do(Fold("collapse_all", ""), s)
	if f := full.Facts(s); f.Cursor.Size != 2 {
		t.Fatalf("collapsed size=%d, want 2", f.Cursor.Size)
	}

	// Active search bypasses collapse so matching subtasks are never hidden.
	s.search = "Stat"
	if f := full.Facts(s); f.Cursor.Size != 6 {
		t.Fatalf("search should bypass collapse: size=%d, want 6", f.Cursor.Size)
	}
	s.search = ""

	// Opt-out setting disables folding cleanly.
	base.flags["ui.tasks_tree_folding"] = false
	if f := full.Facts(s); f.Cursor.Size != 6 {
		t.Fatalf("opt-out should show all tasks: size=%d, want 6", f.Cursor.Size)
	}
	eff := full.Do(Fold("toggle", "root1"), s)
	if len(eff) != 1 {
		t.Fatalf("opt-out fold effects = %#v", eff)
	}
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "ui.tasks_tree_folding") {
		t.Fatalf("expected disabled status, got %#v", eff[0])
	}

	// Cycle-safe fold view handles self-parent and 2-node cycles without hanging.
	cyc := []domain.Record{
		rec("task", "a", map[string]any{"title": "A", "parentId": "b"}),
		rec("task", "b", map[string]any{"title": "B", "parentId": "a"}),
		rec("task", "self", map[string]any{"title": "Self", "parentId": "self"}),
	}
	fv := buildTaskFoldView(cyc, func(string) bool { return true }, true)
	if len(fv.rows()) == 0 {
		t.Fatalf("cycle broke all rows")
	}
}

func TestOnlyADispatchedTaskStartsFolded(t *testing.T) {
	fullSpec, _ := Specs()
	full := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_tree_folding"] = true
	s.records["task"] = makeTreeRecords()
	s.records["run"] = []domain.Record{rec("run", "r", map[string]any{"title": "Run", "taskId": "root1"})}
	if got := full.Facts(s).Cursor.Size; got != 6 {
		t.Fatalf("a linked run folded the tree: size=%d, want 6", got)
	}

	s.records["task"][0].Props["dispatchedAt"] = "2026-12-28T10:00:00Z"
	s.version++
	if got := full.Facts(s).Cursor.Size; got != 3 {
		t.Fatalf("dispatched root1: size=%d, want 3", got)
	}
	full.Do(Fold("expand", "root1"), s)
	if got := full.Facts(s).Cursor.Size; got != 6 {
		t.Fatalf("unfolded by hand: size=%d, want 6", got)
	}
}
