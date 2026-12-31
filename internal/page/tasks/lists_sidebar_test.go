package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
)

func TestListsSidebarOrderingScopingAndDisplayKnobs(t *testing.T) {
	s := newFakeSnap()
	s.records["checklist"] = []domain.Record{
		{Kind: "checklist", ID: "cl-buy", Props: map[string]any{"title": "To Buy", "icon": "🛒", "color": "amber", "order": 20, "showHub": false, "showPaneDock": false}},
		{Kind: "checklist", ID: "cl-pin", Props: map[string]any{"title": "Pinned Ops", "icon": "★", "color": "violet", "pinned": true, "order": 10}},
		{Kind: "checklist", ID: domain.DefaultTasksChecklistID, Props: map[string]any{"title": "Tasks", "icon": "☑", "color": "cyan", "pinned": true, "isDefault": true, "order": 0}},
	}
	s.records["task"] = []domain.Record{
		{Kind: "task", ID: "t-default-empty", Props: map[string]any{"title": "Unstamped task", "status": "todo"}},
		{Kind: "task", ID: "t-default-explicit", Props: map[string]any{"title": "Explicit default task", "checklistId": domain.DefaultTasksChecklistID, "status": "done"}},
		{Kind: "task", ID: "t-buy-1", Props: map[string]any{"title": "Buy coffee", "checklistId": "cl-buy", "status": "open"}},
	}

	entries := lists.BuildEntries(s)
	if len(entries) != 3 {
		t.Fatalf("entries len = %d, want 3", len(entries))
	}
	if entries[0].ID != domain.DefaultTasksChecklistID || entries[1].ID != "cl-pin" || entries[2].ID != "cl-buy" {
		t.Fatalf("unexpected sidebar order: %s, %s, %s", entries[0].ID, entries[1].ID, entries[2].ID)
	}
	if entries[0].OpenCount != 1 || entries[0].TotalCount != 2 {
		t.Fatalf("list-tasks counts = %d/%d, want 1/2", entries[0].OpenCount, entries[0].TotalCount)
	}
	if lists.PinnedSplitIndex(entries) != 2 {
		t.Fatalf("PinnedSplitIndex = %d, want 2", lists.PinnedSplitIndex(entries))
	}

	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	screen := renderPage(p, s, 120, 24)
	if !strings.Contains(screen, "LISTS") || !strings.Contains(screen, "Pinned Ops") || !strings.Contains(screen, "To Buy") {
		t.Fatalf("expected Lists sidebar rendered:\n%s", screen)
	}
	if !strings.Contains(screen, "Unstamped task") || !strings.Contains(screen, "Explicit default task") || strings.Contains(screen, "Buy coffee") {
		t.Fatalf("default list-tasks should include empty+list-tasks tasks and exclude cl-buy:\n%s", screen)
	}

	// Switching to cl-buy scopes tasks and honors showHub=false / showPaneDock=false.
	p.Do(OpenChecklist("cl-buy", ""), s)
	if p.canSplit(s) {
		t.Fatalf("expected showHub=false on cl-buy to disable split/hub")
	}
	if p.activePanesDockVisible(s) {
		t.Fatalf("expected showPaneDock=false on cl-buy to hide pane dock")
	}
	buyScreen := renderPage(p, s, 120, 24)
	if !strings.Contains(buyScreen, "Buy coffee") || strings.Contains(buyScreen, "Unstamped task") {
		t.Fatalf("cl-buy should show only its own tasks:\n%s", buyScreen)
	}

	// Opt-out setting hides the Lists sidebar rail and exposes the reopen chip.
	s.flags[lists.SettingSidebar] = false
	hidden := renderPage(p, s, 120, 24)
	if strings.Contains(hidden, "LISTS") || !strings.Contains(hidden, "Lists ▸") {
		t.Fatalf("opt-out should hide LISTS rail and show reopen chip:\n%s", hidden)
	}

	// Verify FocusLists re-enables the sidebar when hidden.
	eff := p.Do(FocusLists(), s)
	if len(eff) == 0 {
		t.Fatalf("expected FocusLists to emit patch when sidebar disabled")
	}
	if patch, ok := eff[0].(page.Patch); !ok || patch.Ref.ID != lists.SettingSidebar {
		t.Fatalf("expected patch on %s, got %#v", lists.SettingSidebar, eff[0])
	}
}

func TestListsSidebarFollowsChecklistAtRemovedIndex(t *testing.T) {
	s := newFakeSnap()
	for _, id := range []string{"a", "b", "c", "d"} {
		s.records["checklist"] = append(s.records["checklist"], rec("checklist", id, map[string]any{"title": id}))
	}
	spec, _ := Specs()
	p := spec.New()
	size := page.Settle{W: 120, H: 24}
	p.Do(size, s)
	p.Do(FocusLists(), s)
	p.Do(page.Select{Index: 2}, s)
	for _, want := range []string{"d", "b"} {
		rows := s.records["checklist"]
		s.records["checklist"] = append(rows[:2:2], rows[3:]...)
		s.version++
		p.Do(size, s)
		if f := p.Facts(s); f.Focused.ID != want || f.Extra["checklistId"] != want {
			t.Fatalf("after removal focused %s, checklist %s, want %s", f.Focused.ID, f.Extra["checklistId"], want)
		}
	}
}
