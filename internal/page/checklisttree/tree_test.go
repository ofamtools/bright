package checklisttree

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestStatesCyclingAndVisuals(t *testing.T) {
	cl := domain.Record{Kind: "checklist", ID: "cl-1", Props: map[string]any{"states": []string{"todo", "doing", "blocked", "done"}}}
	states := ParseStates(cl)
	if !slices.Equal(states, []string{"todo", "doing", "blocked", "done"}) {
		t.Fatalf("ParseStates = %v", states)
	}
	if !HasCustomStates(states) {
		t.Fatal("expected custom states")
	}
	cur := states[0]
	var walked []string
	for range 4 {
		cur = NextState(cur, states, 1)
		walked = append(walked, cur)
	}
	if !slices.Equal(walked, []string{"doing", "blocked", "done", "todo"}) {
		t.Fatalf("cycled = %v", walked)
	}
	for _, st := range states {
		if tone := StateColorName(st, states); tone == "focus" || tone == "focusBg" || tone == "" {
			t.Errorf("state %q has invalid tone %q", st, tone)
		}
		if glyph := StateGlyph(st, states); glyph == "" {
			t.Errorf("state %q has empty glyph", st)
		}
	}
	if bar, tone := GutterBar("blocked", states, false); bar != "┃" || tone != "rose" {
		t.Errorf("blocked gutter = (%q, %q), want (┃, rose)", bar, tone)
	}
	if pill := StatePill("doing", states, false, true, false); pill != "[doing]" {
		t.Errorf("StatePill = %q, want [doing]", pill)
	}
	if label := DoneDividerLabel(states, 3); label != "Done (3)" {
		t.Errorf("DoneDividerLabel = %q, want Done (3)", label)
	}
}

func TestBuildTreeDoneBottomAndSpacerProgress(t *testing.T) {
	rec := func(id, title, parent, state string, order int) domain.Record {
		return domain.Record{Kind: "checklist_item", ID: id, Props: map[string]any{
			"title": title, "parentId": parent, "state": state, "order": order,
		}}
	}
	items := []domain.Record{
		rec("done-root", "Finished", "", "done", 1),
		rec("done-child", "Finished sub", "done-root", "done", 2),
		rec("spacer", "", "", "open", 5),
		rec("open-root", "Active", "", "open", 10),
		rec("open-child", "Sub", "open-root", "done", 2),
	}
	states := DefaultStates()
	ordered := OrderItemTree(items)
	nodes, doneFrom, doneTrees := BuildTree(ordered, states, true)
	var ids []string
	for _, n := range nodes {
		ids = append(ids, n.Rec.ID)
	}
	want := []string{"spacer", "open-root", "open-child", "done-root", "done-child"}
	if !slices.Equal(ids, want) {
		t.Fatalf("BuildTree order = %v, want %v", ids, want)
	}
	if doneFrom != 3 || doneTrees != 1 {
		t.Fatalf("doneFrom=%d doneTrees=%d, want 3 and 1", doneFrom, doneTrees)
	}
	if done, total := Progress(items, states, true); done != 3 || total != 4 {
		t.Fatalf("Progress(keepSpacers=true) = %d/%d, want 3/4", done, total)
	}
}
