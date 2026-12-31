package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func doneStyleTestSnap(layout string) *fakeSnap {
	s := newFakeSnap()
	s.layout = layout
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t-todo", map[string]any{"title": "Active Todo Task", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t-done-root", map[string]any{
			"title":    "Completed Root Task",
			"body":     "Completed Root Task\nSecond line of done task body",
			"status":   "done",
			"priority": "p0",
			"level":    1,
		}),
		rec("task", "t-done-sub", map[string]any{
			"title":    "Completed Child Task",
			"status":   "done",
			"priority": "p2",
			"level":    2,
			"parentId": "t-done-root",
		}),
		rec("task", "t-prog", map[string]any{"title": "Running Progress Task", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t-rev", map[string]any{"title": "Review Waiting Task", "status": "review", "priority": "p2", "level": 1}),
		rec("task", "t-blk", map[string]any{"title": "Blocked Issue Task", "status": "blocked", "priority": "p0", "level": 1}),
		rec("task", "t-canc", map[string]any{"title": "Cancelled Old Task", "status": "cancelled", "priority": "p2", "level": 1}),
	}
	proj := rec("project", "p-bright", map[string]any{"title": "Mabuchii", "color": "violet"})
	s.projects[domain.Ref{Kind: "task", ID: "t-done-root"}] = []domain.Record{proj}
	return s
}

func findRowInCols(scr *render.Screen, maxCol int, substr string) (int, string) {
	w, h := scr.Size()
	if maxCol <= 0 || maxCol > w {
		maxCol = w
	}
	for y := range h {
		var sb strings.Builder
		for x := range maxCol {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		row := sb.String()
		if strings.Contains(row, substr) {
			return y, row
		}
	}
	return -1, ""
}

func assertTextSpanAttrs(t *testing.T, scr *render.Screen, maxCol int, label string, wantHas, wantNot vt.Attr) {
	t.Helper()
	y, row := findRowInCols(scr, maxCol, label)
	if y < 0 {
		t.Fatalf("row containing %q within cols [0,%d) not found:\n%s", label, maxCol, screenPlain(scr))
	}
	start := colOf(row, label)
	for i := range len([]rune(label)) {
		c := scr.CellAt(start+i, y)
		if wantHas != 0 && c.Attrs&wantHas != wantHas {
			t.Fatalf("%q cell[%d] (%q) attrs=%#x, want bits %#x set", label, i, c.Rune, c.Attrs, wantHas)
		}
		if wantNot != 0 && c.Attrs&wantNot != 0 {
			t.Fatalf("%q cell[%d] (%q) attrs=%#x, want bits %#x clear", label, i, c.Rune, c.Attrs, wantNot)
		}
	}
}

func TestDoneTaskItalicAndStrikethroughAcrossLayouts(t *testing.T) {
	pal := render.DefaultPalette()

	for _, layout := range []string{"lanes", "split"} {
		t.Run("layout="+layout, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New()
			s := doneStyleTestSnap(layout)
			listMaxCol := 140
			if layout == "split" {
				listMaxCol = tasksSplitWidth(140, s)
			}

			scr := renderScreen(p, s, 140, 30)

			// Done tasks (root & child) carry italic + strikethrough without harsh AttrDim.
			for _, doneTitle := range []string{"Completed Root Task", "Completed Child Task"} {
				assertTextSpanAttrs(t, scr, listMaxCol, doneTitle, vt.AttrItalic|vt.AttrStrike, vt.AttrDim)

				y, row := findRowInCols(scr, listMaxCol, doneTitle)
				c := scr.CellAt(colOf(row, doneTitle), y)
				if c.FG != pal.Muted {
					t.Errorf("layout=%s %q FG = %v, want pal.Muted (%v)", layout, doneTitle, c.FG, pal.Muted)
				}
				if c.FG == pal.Focus || c.FG == pal.FocusBg || c.FG == pal.Violet || c.FG == pal.NoProject {
					t.Errorf("layout=%s %q FG %v collides with Focus or project color", layout, doneTitle, c.FG)
				}
			}

			// Non-done tasks never carry AttrStrike.
			for _, nonDone := range []string{
				"Active Todo Task",
				"Running Progress Task",
				"Review Waiting Task",
				"Blocked Issue Task",
				"Cancelled Old Task",
			} {
				assertTextSpanAttrs(t, scr, listMaxCol, nonDone, 0, vt.AttrStrike)
			}

			// Selecting a done task reverts its title to plain readable text by default,
			// while opting out via ui.tasks_focus_plain_title=false keeps italic+strikethrough.
			p.Do(page.Select{Index: 5}, s)
			if got := p.Facts(s).Focused.ID; got != "t-done-root" {
				t.Fatalf("layout=%s expected t-done-root focused, got %q", layout, got)
			}
			scrSelPlain := renderScreen(p, s, 140, 30)
			assertTextSpanAttrs(t, scrSelPlain, listMaxCol, "Completed Root Task", 0, vt.AttrItalic|vt.AttrStrike|vt.AttrDim)

			s.flags["ui.tasks_focus_plain_title"] = false
			scrSel := renderScreen(p, s, 140, 30)
			assertTextSpanAttrs(t, scrSel, listMaxCol, "Completed Root Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)

			// In split layout without hub split, expanded multiline body lines also carry italic+strikethrough when opted out.
			if layout == "split" {
				s.flags["ui.tasks_hub_split"] = false
				scrExpanded := renderScreen(p, s, 140, 30)
				assertTextSpanAttrs(t, scrExpanded, 140, "Completed Root Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
				assertTextSpanAttrs(t, scrExpanded, 140, "Second line of done task body", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
			}
		})
	}
}

func TestDoneTaskItalicAndStrikethroughInOutlineTreeAndModal(t *testing.T) {
	pal := render.DefaultPalette()

	for _, treeLayout := range []string{"classic", "outline"} {
		t.Run("modal_"+treeLayout, func(t *testing.T) {
			_, modalSpec := Specs()
			modal := modalSpec.New()
			s := doneStyleTestSnap("split")
			if treeLayout == "outline" {
				s.records["setting"] = []domain.Record{
					rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
				}
			}

			scr := renderScreen(modal, s, 120, 30)
			for _, doneTitle := range []string{"Completed Root Task", "Completed Child Task"} {
				assertTextSpanAttrs(t, scr, 120, doneTitle, vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
				y, row := findRowInCols(scr, 120, doneTitle)
				c := scr.CellAt(colOf(row, doneTitle), y)
				if c.FG != pal.Muted || c.FG == pal.Focus || c.FG == pal.FocusBg {
					t.Errorf("modal(%s) %q FG = %v, want non-focus pal.Muted", treeLayout, doneTitle, c.FG)
				}
			}
			for _, nonDone := range []string{"Active Todo Task", "Running Progress Task", "Blocked Issue Task", "Cancelled Old Task"} {
				assertTextSpanAttrs(t, scr, 120, nonDone, 0, vt.AttrStrike)
			}

			// Focused done task in modal reverts title/body to plain readable text by default,
			// and keeps italic+strikethrough when ui.tasks_focus_plain_title=false.
			modal.Do(page.Select{Index: 5}, s)
			if got := modal.Facts(s).Focused.ID; got != "t-done-root" {
				t.Fatalf("modal(%s) expected t-done-root focused, got %q", treeLayout, got)
			}
			scrSelPlain := renderScreen(modal, s, 120, 30)
			assertTextSpanAttrs(t, scrSelPlain, 120, "Completed Root Task", 0, vt.AttrItalic|vt.AttrStrike|vt.AttrDim)
			assertTextSpanAttrs(t, scrSelPlain, 120, "Second line of done task body", 0, vt.AttrItalic|vt.AttrStrike|vt.AttrDim)

			s.flags["ui.tasks_focus_plain_title"] = false
			scrSel := renderScreen(modal, s, 120, 30)
			assertTextSpanAttrs(t, scrSel, 120, "Completed Root Task", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
			assertTextSpanAttrs(t, scrSel, 120, "Second line of done task body", vt.AttrItalic|vt.AttrStrike, vt.AttrDim)
		})
	}
}

func TestDoneTaskStrikethroughOptOut(t *testing.T) {
	for _, layout := range []string{"lanes", "split"} {
		t.Run("page_"+layout, func(t *testing.T) {
			fullSpec, _ := Specs()
			p := fullSpec.New()
			s := doneStyleTestSnap(layout)
			s.flags["ui.tasks_done_strikethrough"] = false
			listMaxCol := 140
			if layout == "split" {
				listMaxCol = tasksSplitWidth(140, s)
			}

			scr := renderScreen(p, s, 140, 30)
			for _, doneTitle := range []string{"Completed Root Task", "Completed Child Task"} {
				assertTextSpanAttrs(t, scr, listMaxCol, doneTitle, vt.AttrDim, vt.AttrStrike)
			}
		})
	}

	for _, treeLayout := range []string{"classic", "outline"} {
		t.Run("modal_"+treeLayout, func(t *testing.T) {
			_, modalSpec := Specs()
			modal := modalSpec.New()
			s := doneStyleTestSnap("split")
			s.flags["ui.tasks_done_strikethrough"] = false
			if treeLayout == "outline" {
				s.records["setting"] = []domain.Record{
					rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
				}
			}

			scr := renderScreen(modal, s, 120, 30)
			for _, doneTitle := range []string{"Completed Root Task", "Completed Child Task"} {
				assertTextSpanAttrs(t, scr, 120, doneTitle, vt.AttrDim, vt.AttrStrike)
			}
		})
	}
}

func TestDoneTaskStyleNeverLeaksFocusColor(t *testing.T) {
	pal := render.DefaultPalette()
	pal.Muted = pal.Focus
	fg, attr := applyDoneTaskStyle("done", true, pal.Text, vt.AttrDim|vt.AttrBold, pal)
	if fg == pal.Focus || fg == pal.FocusBg {
		t.Fatalf("applyDoneTaskStyle leaked Focus color: %v", fg)
	}
	if attr != vt.AttrItalic|vt.AttrStrike {
		t.Fatalf("applyDoneTaskStyle attrs = %#x, want Italic|Strike without Dim/Bold", attr)
	}
}
