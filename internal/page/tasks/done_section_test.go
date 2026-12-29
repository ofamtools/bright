package tasks

import (
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func doneSectionSnap(layout string) *fakeSnap {
	s := newFakeSnap()
	s.layout = layout
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		// 1. Fully-done root tree with two done subtasks (including nested grandchild).
		rec("task", "done-tree-1", map[string]any{"title": "Done Root Alpha", "status": "done", "priority": "p1", "level": 1}),
		rec("task", "done-tree-1-c1", map[string]any{"title": "Done Child A1", "status": "done", "priority": "p2", "level": 2, "parentId": "done-tree-1"}),
		rec("task", "done-tree-1-g1", map[string]any{"title": "Done Grandchild A1", "status": "done", "priority": "p2", "level": 3, "parentId": "done-tree-1-c1"}),

		// 2. Active root (todo) with all subtasks done -> MUST stay in top active section.
		rec("task", "todo-root-done-kids", map[string]any{"title": "Todo Root With Done Kids", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "trdk-c1", map[string]any{"title": "Done Kid Under Todo", "status": "done", "priority": "p2", "level": 2, "parentId": "todo-root-done-kids"}),

		// 3. Root done + 1 todo subtask -> MUST stay in top active section.
		rec("task", "done-root-todo-kid", map[string]any{"title": "Done Root With Todo Kid", "status": "done", "priority": "p1", "level": 1}),
		rec("task", "drtk-c1", map[string]any{"title": "Done Kid Mixed", "status": "done", "priority": "p2", "level": 2, "parentId": "done-root-todo-kid"}),
		rec("task", "drtk-c2", map[string]any{"title": "Todo Kid Mixed", "status": "todo", "priority": "p2", "level": 2, "parentId": "done-root-todo-kid"}),

		// 4. Standalone fully-done root -> moves to bottom Done section AFTER done-tree-1 (relative order preserved).
		rec("task", "done-solo-2", map[string]any{"title": "Done Solo Beta", "status": "done", "priority": "p2", "level": 1}),

		// 5. Active standalone root -> stays in top active section AFTER done-root-todo-kid.
		rec("task", "active-last", map[string]any{"title": "Active Last Task", "status": "in_progress", "priority": "p0", "level": 1}),
	}
	return s
}

func visibleIDs(p *Page, s page.Snapshot) []string {
	vis := p.visible(s)
	out := make([]string, len(vis))
	for i, r := range vis {
		out[i] = r.ID
	}
	return out
}

func TestDoneSectionPartitionRulesAndFoldedDescendants(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := doneSectionSnap("lanes")

	wantExpanded := []string{
		"todo-root-done-kids", "trdk-c1",
		"done-root-todo-kid", "drtk-c1", "drtk-c2",
		"active-last",
		"done-tree-1", "done-tree-1-c1", "done-tree-1-g1",
		"done-solo-2",
	}
	if got := visibleIDs(p, s); strings.Join(got, ",") != strings.Join(wantExpanded, ",") {
		t.Fatalf("expanded order = %v,\nwant %v", got, wantExpanded)
	}
	fv := p.foldView(s)
	if !fv.hasDoneDivider() || fv.doneSplitIndex() != 6 || fv.doneCount() != 2 {
		t.Fatalf("divider meta = (has=%v idx=%d count=%d), want (true, 6, 2)", fv.hasDoneDivider(), fv.doneSplitIndex(), fv.doneCount())
	}

	// Fold BOTH done-root-todo-kid (has hidden todo subtask!) AND done-tree-1 (all hidden subtasks done).
	p.Do(Fold("collapse", "done-root-todo-kid"), s)
	p.Do(Fold("collapse", "done-tree-1"), s)

	// done-root-todo-kid MUST remain in top active section even though its todo subtask is folded!
	// done-tree-1 MUST remain in bottom Done section and Done root count stays 2!
	wantFolded := []string{
		"todo-root-done-kids", "trdk-c1",
		"done-root-todo-kid",
		"active-last",
		"done-tree-1",
		"done-solo-2",
	}
	if got := visibleIDs(p, s); strings.Join(got, ",") != strings.Join(wantFolded, ",") {
		t.Fatalf("folded order = %v,\nwant %v", got, wantFolded)
	}
	fvFolded := p.foldView(s)
	if !fvFolded.hasDoneDivider() || fvFolded.doneSplitIndex() != 4 || fvFolded.doneCount() != 2 {
		t.Fatalf("folded divider meta = (has=%v idx=%d count=%d), want (true, 4, 2)", fvFolded.hasDoneDivider(), fvFolded.doneSplitIndex(), fvFolded.doneCount())
	}
	// Folding done-tree-1 kept focus on done-tree-1 inside the Done section.
	if got := p.Facts(s).Focused.ID; got != "done-tree-1" {
		t.Fatalf("focused after folding done-tree-1 = %q, want done-tree-1", got)
	}
}

func TestDoneSectionRendersNavigatesScrollsAndHitTestsAcrossLayouts(t *testing.T) {
	pal := render.DefaultPalette()

	for _, layout := range []string{"lanes", "split"} {
		t.Run("layout="+layout, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New().(*Page)
			s := doneSectionSnap(layout)
			listMaxCol := 140
			if layout == "split" {
				listMaxCol = tasksSplitWidth(140, s)
			}

			scr := renderScreen(p, s, 140, 30)

			// Check divider text and vertical order: Active Last Task < Done (2) < Done Root Alpha < Done Solo Beta.
			yActive, _ := findRowInCols(scr, listMaxCol, "Active Last Task")
			yDiv, divRow := findRowInCols(scr, listMaxCol, "Done (2)")
			yDone1, _ := findRowInCols(scr, listMaxCol, "Done Root Alpha")
			yDone2, _ := findRowInCols(scr, listMaxCol, "Done Solo Beta")
			if yActive < 0 || yDiv < 0 || yDone1 < 0 || yDone2 < 0 {
				t.Fatalf("missing expected rows (active=%d div=%d done1=%d done2=%d):\n%s", yActive, yDiv, yDone1, yDone2, screenPlain(scr))
			}
			if !(yActive < yDiv && yDiv == yDone1-2 && yDone1 < yDone2) {
				t.Fatalf("row Y ordering wrong: active=%d div=%d done1=%d done2=%d\n%s", yActive, yDiv, yDone1, yDone2, screenPlain(scr))
			}
			// Clean blank breathing rows on BOTH sides of the divider (above and below).
			if yDiv-yActive < 2 {
				t.Fatalf("expected blank breathing row above Done divider: active=%d div=%d", yActive, yDiv)
			}
			if above := strings.TrimSpace(screenRow(scr, yDiv-1)[:min(listMaxCol, len(screenRow(scr, yDiv-1)))]); above != "" {
				t.Fatalf("expected blank row above Done divider (y=%d), got %q", yDiv-1, above)
			}
			if below := strings.TrimSpace(screenRow(scr, yDiv+1)[:min(listMaxCol, len(screenRow(scr, yDiv+1)))]); below != "" {
				t.Fatalf("expected blank row below Done divider (y=%d), got %q", yDiv+1, below)
			}
			// Divider uses standout accent rule (distinct from pal.Muted done style) and NEVER leaks Focus colors.
			if !strings.Contains(divRow, "─── Done (2) ─") {
				t.Fatalf("divider row = %q, want standout rule containing '─── Done (2) ─'", strings.TrimSpace(divRow))
			}
			labelCol := colOf(divRow, "Done (2)")
			if lc := scr.CellAt(labelCol, yDiv); lc.FG == pal.Muted || lc.FG == pal.Focus || lc.FG == pal.FocusBg || lc.Attrs&vt.AttrBold == 0 {
				t.Fatalf("divider label cell = %+v, want bold standout non-Muted non-Focus color", lc)
			}
			for x := range listMaxCol {
				c := scr.CellAt(x, yDiv)
				if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
					t.Fatalf("divider cell(%d,%d) leaked Focus color: %+v", x, yDiv, c)
				}
			}

			// Mouse hit-testing across the divider:
			// Clicking Active Last Task -> active-last (idx 5)
			// Clicking divider row -> NOT a task_row
			// Clicking Done Root Alpha -> done-tree-1 (idx 6)
			// Clicking Done Solo Beta -> done-solo-2 (idx 9)
			hitActive, ok := scr.HitAt(4, yActive)
			if !ok || hitActive.Kind != "task_row" || hitActive.ID != "active-last" || hitActive.Index != 5 {
				t.Fatalf("hit at Active Last Task (y=%d) = (%+v, %v), want task_row active-last idx=5", yActive, hitActive, ok)
			}
			if hitDiv, ok := scr.HitAt(4, yDiv); ok && hitDiv.Kind == "task_row" {
				t.Fatalf("clicking Done divider (y=%d) must not hit a task_row, got %+v", yDiv, hitDiv)
			}
			hitDone1, ok := scr.HitAt(4, yDone1)
			if !ok || hitDone1.Kind != "task_row" || hitDone1.ID != "done-tree-1" || hitDone1.Index != 6 {
				t.Fatalf("hit at Done Root Alpha (y=%d) = (%+v, %v), want task_row done-tree-1 idx=6", yDone1, hitDone1, ok)
			}
			hitDone2, ok := scr.HitAt(4, yDone2)
			if !ok || hitDone2.Kind != "task_row" || hitDone2.ID != "done-solo-2" || hitDone2.Index != 9 {
				t.Fatalf("hit at Done Solo Beta (y=%d) = (%+v, %v), want task_row done-solo-2 idx=9", yDone2, hitDone2, ok)
			}

			// Dispatch click on Done Solo Beta and verify focus updates cleanly.
			p.Do(page.Click{Kind: hitDone2.Kind, ID: hitDone2.ID, Index: hitDone2.Index}, s)
			if got := p.Facts(s).Focused.ID; got != "done-solo-2" {
				t.Fatalf("after clicking Done Solo Beta, focused = %q, want done-solo-2", got)
			}

			// Cursor navigation walks across every visible row without skipping or getting stuck on the divider.
			vis := p.visible(s)
			p.Do(page.Select{Index: 0}, s)
			for i, want := range vis {
				p.Do(page.Select{Index: i}, s)
				if got := p.Facts(s).Focused.ID; got != want.ID {
					t.Fatalf("step %d focused %q, want %q", i, got, want.ID)
				}
			}

			// Short viewport scrolling across the divider keeps the selected row visible on screen.
			s.h = 9
			p.Do(page.Select{Index: 0}, s)
			for i, want := range vis {
				p.Do(page.Select{Index: i}, s)
				shortScr := renderScreen(p, s, 140, 9)
				yCur, _ := findRowInCols(shortScr, listMaxCol, want.StringProp("title"))
				if yCur < 0 {
					t.Fatalf("layout=%s short viewport (h=9): focused row %d (%q) off screen:\n%s",
						layout, i, want.StringProp("title"), screenPlain(shortScr))
				}
			}
		})
	}
}

func TestDoneSectionModalConsistency(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New().(*Page)
	s := doneSectionSnap("split")

	scr := renderScreen(modal, s, 120, 30)
	yActive, _ := findRowInCols(scr, 120, "Active Last Task")
	yDiv, _ := findRowInCols(scr, 120, "Done (2)")
	yDone1, _ := findRowInCols(scr, 120, "Done Root Alpha")
	if yActive < 0 || yDiv < 0 || yDone1 < 0 {
		t.Fatalf("modal missing expected rows (active=%d div=%d done1=%d):\n%s", yActive, yDiv, yDone1, screenPlain(scr))
	}
	if !(yActive < yDiv && yDiv == yDone1-2) {
		t.Fatalf("modal Y ordering wrong: active=%d div=%d done1=%d\n%s", yActive, yDiv, yDone1, screenPlain(scr))
	}
	if hitAbove, ok := scr.HitAt(4, yDiv-1); ok && hitAbove.Kind == "task_row" {
		t.Fatalf("modal blank row above divider must not hit task_row, got %+v", hitAbove)
	}
	if hitDiv, ok := scr.HitAt(4, yDiv); ok && hitDiv.Kind == "task_row" {
		t.Fatalf("modal divider click must not hit task_row, got %+v", hitDiv)
	}
	if hitBelow, ok := scr.HitAt(4, yDiv+1); ok && hitBelow.Kind == "task_row" {
		t.Fatalf("modal blank row below divider must not hit task_row, got %+v", hitBelow)
	}
	hitDone1, ok := scr.HitAt(4, yDone1)
	if !ok || hitDone1.Kind != "task_row" || hitDone1.ID != "done-tree-1" || hitDone1.Index != 6 {
		t.Fatalf("modal hit at Done Root Alpha (y=%d) = (%+v, %v), want done-tree-1 idx=6", yDone1, hitDone1, ok)
	}
}

func TestDoneViewNoRedundantDividerAndOptOutSetting(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := doneSectionSnap("lanes")

	// Dedicated Done work view: must NOT render a redundant "── Done (" divider.
	p.Do(HubAction("task.hub_cycle_view", "done"), s)
	scrDone := renderScreen(p, s, 140, 30)
	if yDiv, _ := findRowInCols(scrDone, 140, "── Done ("); yDiv >= 0 {
		t.Fatalf("Done work view must not show redundant Done divider:\n%s", screenPlain(scrDone))
	}
	if p.foldView(s).hasDoneDivider() {
		t.Fatal("Done work view foldView.hasDoneDivider() = true, want false")
	}

	// Switch back to All view with ui.tasks_done_bottom=false: restores flat original order with no divider.
	p.Do(HubAction("task.hub_cycle_view", "all"), s)
	s.flags["ui.tasks_done_bottom"] = false
	visOff := visibleIDs(p, s)
	wantOrig := []string{
		"done-tree-1", "done-tree-1-c1", "done-tree-1-g1",
		"todo-root-done-kids", "trdk-c1",
		"done-root-todo-kid", "drtk-c1", "drtk-c2",
		"done-solo-2",
		"active-last",
	}
	if strings.Join(visOff, ",") != strings.Join(wantOrig, ",") {
		t.Fatalf("ui.tasks_done_bottom=false order = %v,\nwant %v", visOff, wantOrig)
	}
	scrOff := renderScreen(p, s, 140, 30)
	if yDiv, _ := findRowInCols(scrOff, 140, "── Done ("); yDiv >= 0 {
		t.Fatalf("ui.tasks_done_bottom=false must not show Done divider:\n%s", screenPlain(scrOff))
	}
}

func TestDoneSectionNoDividerWhenAllActiveOrAllDone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status string
	}{
		{"all_active", "todo"},
		{"all_done", "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New().(*Page)
			s := newFakeSnap()
			s.layout = "lanes"
			for i := range 3 {
				s.records["task"] = append(s.records["task"], rec("task", fmt.Sprintf("t%d", i), map[string]any{
					"title":  fmt.Sprintf("Task %d", i),
					"status": tc.status,
					"level":  1,
				}))
			}
			scr := renderScreen(p, s, 120, 20)
			if yDiv, _ := findRowInCols(scr, 120, "── Done ("); yDiv >= 0 {
				t.Fatalf("%s must not render Done divider:\n%s", tc.name, screenPlain(scr))
			}
		})
	}
}
