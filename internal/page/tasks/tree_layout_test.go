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

func renderScreen(p page.Page, s *fakeSnap, w, h int, scrolloff ...int) *render.Screen {
	s.w, s.h, s.fw = w, h, w
	off := 0
	if len(scrolloff) > 0 {
		off = scrolloff[0]
	}
	p.Do(page.Settle{W: w, H: h, Scrolloff: off}, s)
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	return scr
}

func screenRow(scr *render.Screen, y int) string {
	w, _ := scr.Size()
	var sb strings.Builder
	for x := range w {
		c := scr.CellAt(x, y)
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			sb.WriteByte(' ')
		} else {
			sb.WriteRune(c.Rune)
		}
	}
	return sb.String()
}

func findRowContaining(scr *render.Screen, substr string) (int, string) {
	_, h := scr.Size()
	for y := range h {
		row := screenRow(scr, y)
		if strings.Contains(row, substr) {
			return y, row
		}
	}
	return -1, ""
}

func colOf(row, substr string) int {
	idx := strings.Index(row, substr)
	if idx < 0 {
		return -1
	}
	return len([]rune(row[:idx]))
}

func TestOutlineLayoutH1H2BulletAndLowIndentation(t *testing.T) {
	fullSpec, modalSpec := Specs()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.tasks_tree_folding"] = true
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
	}
	s.records["task"] = []domain.Record{
		rec("task", "r1", map[string]any{"title": "Launch Plan", "status": "todo", "priority": "p0", "level": 1}),
		rec("task", "h2", map[string]any{"title": "Backend API", "status": "todo", "priority": "p1", "level": 2, "parentId": "r1"}),
		rec("task", "g1", map[string]any{"title": "Schema Design", "status": "todo", "priority": "p1", "level": 3, "parentId": "h2"}),
		rec("task", "gg1", map[string]any{"title": "Indexes", "status": "todo", "priority": "p2", "level": 4, "parentId": "g1"}),
		rec("task", "g2", map[string]any{"title": "Auth Flow", "status": "todo", "priority": "p1", "level": 3, "parentId": "h2"}),
		rec("task", "r2", map[string]any{"title": "Quick Wins", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "b1", map[string]any{"title": "Fix typo", "status": "todo", "priority": "p2", "level": 2, "parentId": "r2"}),
		rec("task", "b2", map[string]any{"title": "Update README", "status": "todo", "priority": "p2", "level": 2, "parentId": "r2"}),
	}

	full := fullSpec.New()
	scrOutline := renderScreen(full, s, 90, 30)
	plain := screenPlain(scrOutline)

	// Root 1 is H1 (# Launch Plan) at top of body (y=1, no blank line above first row) with blank line below (y=2).
	yR1, rowR1 := findRowContaining(scrOutline, "Launch Plan")
	if yR1 != 1 || !strings.Contains(rowR1, "# Launch Plan") {
		t.Fatalf("expected H1 '# Launch Plan' at y=1, got y=%d row=%q\n%s", yR1, rowR1, plain)
	}
	if strings.TrimSpace(screenRow(scrOutline, yR1+1)) != "" {
		t.Fatalf("expected blank line below H1 Launch Plan, got %q\n%s", screenRow(scrOutline, yR1+1), plain)
	}

	// Verify H1 uses Accent + Bold styling (not Focus).
	pal := render.DefaultPalette()
	hashCol := colOf(rowR1, "# Launch Plan")
	cellH1 := scrOutline.CellAt(hashCol, yR1)
	if cellH1.FG != pal.Accent || cellH1.Attrs&vt.AttrBold == 0 {
		t.Fatalf("H1 '#' styling = (%v, %v), want (Accent=%v, Bold)", cellH1.FG, cellH1.Attrs, pal.Accent)
	}

	// Level 2 WITH children is H2 (## Backend API) with blank lines on both sides.
	yH2, rowH2 := findRowContaining(scrOutline, "Backend API")
	if yH2 != yR1+2 || !strings.Contains(rowH2, "## Backend API") {
		t.Fatalf("expected H2 '## Backend API' at y=%d, got y=%d row=%q\n%s", yR1+2, yH2, rowH2, plain)
	}
	if strings.TrimSpace(screenRow(scrOutline, yH2-1)) != "" || strings.TrimSpace(screenRow(scrOutline, yH2+1)) != "" {
		t.Fatalf("expected blank lines on both sides of H2:\nabove=%q\nbelow=%q\n%s",
			screenRow(scrOutline, yH2-1), screenRow(scrOutline, yH2+1), plain)
	}

	// Children under H2 render as bullets with tight spacing (no blank lines between bullets).
	yG1, rowG1 := findRowContaining(scrOutline, "Schema Design")
	yGG1, rowGG1 := findRowContaining(scrOutline, "Indexes")
	yG2, rowG2 := findRowContaining(scrOutline, "Auth Flow")
	if yG1 != yH2+2 || !strings.Contains(rowG1, "• Schema Design") {
		t.Fatalf("expected bullet '• Schema Design' at y=%d, got y=%d row=%q\n%s", yH2+2, yG1, rowG1, plain)
	}
	if yGG1 != yG1+1 || !strings.Contains(rowGG1, "• Indexes") || yG2 != yGG1+1 || !strings.Contains(rowG2, "• Auth Flow") {
		t.Fatalf("expected contiguous bullet rows under H2: yG1=%d yGG1=%d yG2=%d\n%s", yG1, yGG1, yG2, plain)
	}

	// Second root (Quick Wins) is H1 with blank line above AND below; its childless level-2 children are regular bullets!
	yR2, rowR2 := findRowContaining(scrOutline, "Quick Wins")
	if yR2 != yG2+2 || !strings.Contains(rowR2, "# Quick Wins") {
		t.Fatalf("expected second H1 '# Quick Wins' with blank line above at y=%d, got y=%d row=%q\n%s", yG2+2, yR2, rowR2, plain)
	}
	if strings.TrimSpace(screenRow(scrOutline, yR2-1)) != "" || strings.TrimSpace(screenRow(scrOutline, yR2+1)) != "" {
		t.Fatalf("expected blank lines on both sides of second H1:\n%s", plain)
	}
	yB1, rowB1 := findRowContaining(scrOutline, "Fix typo")
	yB2, rowB2 := findRowContaining(scrOutline, "Update README")
	if yB1 != yR2+2 || yB2 != yB1+1 || !strings.Contains(rowB1, "• Fix typo") || !strings.Contains(rowB2, "• Update README") {
		t.Fatalf("childless level-2 items should be contiguous bullets:\n%s", plain)
	}
	if strings.Contains(rowB1, "##") || strings.Contains(rowB2, "##") {
		t.Fatalf("childless level-2 items must not render as H2:\n%s", plain)
	}

	// Compare horizontal indentation: outline indents strictly less than classic at deep levels!
	sClassic := newFakeSnap()
	sClassic.flags["ui.tasks_hub_split"] = false
	sClassic.flags["ui.tasks_tree_folding"] = true
	sClassic.records["task"] = s.records["task"]
	fullClassic := fullSpec.New()
	scrClassic := renderScreen(fullClassic, sClassic, 90, 30)
	_, rowGG1Classic := findRowContaining(scrClassic, "Indexes")
	if colOf(rowGG1, "Indexes") >= colOf(rowGG1Classic, "Indexes") {
		t.Fatalf("outline deep indent (%d) must be less than classic (%d)\noutline: %q\nclassic: %q",
			colOf(rowGG1, "Indexes"), colOf(rowGG1Classic, "Indexes"), rowGG1, rowGG1Classic)
	}

	// Modal also renders H1, H2, and bullets cleanly in outline layout.
	modal := modalSpec.New()
	scrModal := renderScreen(modal, s, 80, 26)
	mPlain := screenPlain(scrModal)
	for _, want := range []string{"# Launch Plan", "## Backend API", "• Schema Design", "# Quick Wins", "• Fix typo"} {
		if !strings.Contains(mPlain, want) {
			t.Fatalf("modal outline missing %q:\n%s", want, mPlain)
		}
	}
}

func TestRootWhitespaceSettingToggle(t *testing.T) {
	fullSpec, modalSpec := Specs()
	tasks := []domain.Record{
		rec("task", "r1", map[string]any{"title": "Root Alpha", "status": "todo", "level": 1}),
		rec("task", "c1", map[string]any{"title": "Child Alpha", "status": "todo", "level": 2, "parentId": "r1"}),
		rec("task", "r2", map[string]any{"title": "Root Beta", "status": "todo", "level": 1}),
	}

	// Classic full outliner: root spacing ON by default -> blank line above Root Beta.
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.records["task"] = tasks
	full := fullSpec.New()
	scrOn := renderScreen(full, s, 80, 16)
	yC1, _ := findRowContaining(scrOn, "Child Alpha")
	yR2, _ := findRowContaining(scrOn, "Root Beta")
	if yR2 != yC1+2 {
		t.Fatalf("classic full default: expected blank line before Root Beta (yC1=%d yR2=%d)\n%s", yC1, yR2, screenPlain(scrOn))
	}

	// Toggling ui.tasks_root_spacing=false removes blank line above Root Beta.
	s.flags["ui.tasks_root_spacing"] = false
	scrOff := renderScreen(full, s, 80, 16)
	yC1Off, _ := findRowContaining(scrOff, "Child Alpha")
	yR2Off, _ := findRowContaining(scrOff, "Root Beta")
	if yR2Off != yC1Off+1 {
		t.Fatalf("ui.tasks_root_spacing=false should remove root gap (yC1=%d yR2=%d)\n%s", yC1Off, yR2Off, screenPlain(scrOff))
	}

	// Classic modal: off by default, enabled cleanly when ui.tasks_root_spacing=true.
	modal := modalSpec.New()
	sModal := newFakeSnap()
	sModal.records["task"] = tasks
	scrMOff := renderScreen(modal, sModal, 70, 16)
	mC1, _ := findRowContaining(scrMOff, "Child Alpha")
	mR2, _ := findRowContaining(scrMOff, "Root Beta")
	if mR2 != mC1+1 {
		t.Fatalf("classic modal default should be compact (mC1=%d mR2=%d)\n%s", mC1, mR2, screenPlain(scrMOff))
	}
	sModal.flags["ui.tasks_root_spacing"] = true
	scrMOn := renderScreen(modal, sModal, 70, 16)
	mC1On, _ := findRowContaining(scrMOn, "Child Alpha")
	mR2On, _ := findRowContaining(scrMOn, "Root Beta")
	if mR2On != mC1On+2 {
		t.Fatalf("modal with ui.tasks_root_spacing=true should add blank line above Root Beta (mC1=%d mR2=%d)\n%s", mC1On, mR2On, screenPlain(scrMOn))
	}

	// Outline layout with ui.tasks_root_spacing=false removes blank line before Root Beta (preceded by bullet Child Alpha).
	sOut := newFakeSnap()
	sOut.flags["ui.tasks_hub_split"] = false
	sOut.flags["ui.tasks_root_spacing"] = false
	sOut.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
	}
	sOut.records["task"] = tasks
	scrOutOff := renderScreen(full, sOut, 80, 16)
	oC1, _ := findRowContaining(scrOutOff, "Child Alpha")
	oR2, _ := findRowContaining(scrOutOff, "Root Beta")
	if oR2 != oC1+1 {
		t.Fatalf("outline with ui.tasks_root_spacing=false should suppress gap before Root Beta (oC1=%d oR2=%d)\n%s", oC1, oR2, screenPlain(scrOutOff))
	}
}

func TestBranchFoldingInClassicAndOutlineLayouts(t *testing.T) {
	for _, layout := range []string{"classic", "outline"} {
		t.Run(layout, func(t *testing.T) {
			fullSpec, modalSpec := Specs()
			full := fullSpec.New()
			modal := modalSpec.New()
			s := newFakeSnap()
			s.flags["ui.tasks_hub_split"] = false
			s.flags["ui.tasks_tree_folding"] = true
			s.records["setting"] = []domain.Record{
				rec("setting", "ui.tasks_tree_layout", map[string]any{"value": layout}),
			}
			s.records["task"] = makeTreeRecords()

			// Fold root1 -> hides 3 descendants, renders ▸ and (+3) badge on both full and modal.
			full.Do(Fold("toggle", "root1"), s)
			if f := full.Facts(s); f.Cursor.Size != 3 || f.Focused.ID != "root1" {
				t.Fatalf("%s fold root1: size=%d focused=%s, want 3 root1", layout, f.Cursor.Size, f.Focused.ID)
			}
			fullPlain := screenPlain(renderScreen(full, s, 90, 20))
			if !strings.Contains(fullPlain, "▸") || !strings.Contains(fullPlain, "(+3)") || strings.Contains(fullPlain, "Stat 181k") {
				t.Fatalf("%s full folded output missing ▸/(+3) or leaked child:\n%s", layout, fullPlain)
			}
			modalPlain := screenPlain(renderScreen(modal, s, 80, 20))
			if !strings.Contains(modalPlain, "▸") || !strings.Contains(modalPlain, "(+3)") || strings.Contains(modalPlain, "Stat 181k") {
				t.Fatalf("%s modal folded output missing ▸/(+3) or leaked child:\n%s", layout, modalPlain)
			}

			// Expand root1, move cursor onto grandchild grand1, fold -> collapses child1 and focuses child1!
			full.Do(Fold("expand", "root1"), s)
			full.Do(page.Select{Index: 2}, s) // grand1
			full.Do(Fold("toggle", ""), s)
			if f := full.Facts(s); f.Focused.ID != "child1" || f.Cursor.Size != 5 {
				t.Fatalf("%s fold from leaf grand1: focused=%s size=%d, want child1 5", layout, f.Focused.ID, f.Cursor.Size)
			}
			afterChildFold := screenPlain(renderScreen(full, s, 90, 20))
			if !strings.Contains(afterChildFold, "(+1)") || strings.Contains(afterChildFold, "Stat 181k") {
				t.Fatalf("%s collapsed child1 should show (+1) and hide grand1:\n%s", layout, afterChildFold)
			}
			if layout == "outline" && !strings.Contains(afterChildFold, "## Hook") {
				t.Fatalf("outline collapsed H2 must keep '## Hook' heading:\n%s", afterChildFold)
			}
		})
	}
}

func makeDeepStickyTree() []domain.Record {
	rows := []domain.Record{
		rec("task", "d0", map[string]any{"title": "Root Epic", "status": "todo", "priority": "p0", "level": 1, "starred": true}),
		rec("task", "d1", map[string]any{"title": "Phase One", "status": "todo", "priority": "p1", "level": 2, "parentId": "d0"}),
		rec("task", "d2", map[string]any{"title": "Submodule A", "status": "todo", "priority": "p1", "level": 3, "parentId": "d1"}),
		rec("task", "d3", map[string]any{"title": "Deep Group", "status": "todo", "priority": "p1", "level": 4, "parentId": "d2"}),
	}
	for i := 1; i <= 14; i++ {
		rows = append(rows, rec("task", fmt.Sprintf("leaf-%02d", i), map[string]any{
			"title":    fmt.Sprintf("DeepLeaf %02d", i),
			"status":   "todo",
			"priority": "p2",
			"level":    5,
			"parentId": "d3",
		}))
	}
	return rows
}

func TestStickyAncestorsPinningNonOverlapAndOptOut(t *testing.T) {
	pal := render.DefaultPalette()

	for _, layout := range []string{"classic", "outline"} {
		t.Run(layout, func(t *testing.T) {
			fullSpec, modalSpec := Specs()
			full := fullSpec.New()
			modal := modalSpec.New()
			s := newFakeSnap()
			s.flags["ui.tasks_hub_split"] = false
			s.flags["ui.tasks_tree_folding"] = true
			s.flags["ui.tasks_sticky_ancestors"] = true
			s.records["setting"] = []domain.Record{
				rec("setting", "ui.tasks_tree_layout", map[string]any{"value": layout}),
			}
			s.records["task"] = makeDeepStickyTree()

			// At top of tree (scroll=0): NO sticky ancestor headers drawn!
			scrTop := renderScreen(full, s, 80, 12)
			for y := 1; y < 12; y++ {
				if scrTop.CellAt(0, y).Rune == '│' {
					t.Fatalf("%s at top should draw no sticky headers, found │ at y=%d:\n%s", layout, y, screenPlain(scrTop))
				}
			}

			// Jump to last deep leaf (index 17 = DeepLeaf 14, depth 4 with 4 ancestors d0..d3).
			// Body height = 11 -> max 3 sticky lines pinned (d1, d2, d3 — closest 3 ancestors)!
			full.Do(SelectTask(17), s)
			scrDeep := renderScreen(full, s, 80, 12)
			plainDeep := screenPlain(scrDeep)

			stickyRows := 0
			for y := 1; y < 12; y++ {
				if scrDeep.CellAt(0, y).Rune == '│' {
					stickyRows++
					// Sticky ancestor rows must NEVER use pal.Focus or pal.FocusBg!
					for x := range 80 {
						cell := scrDeep.CellAt(x, y)
						if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
							t.Fatalf("%s sticky row y=%d x=%d illegally used Focus color (%+v)", layout, y, x, cell)
						}
					}
				}
			}
			if stickyRows != maxStickyAncestors {
				t.Fatalf("%s expected %d capped sticky rows for depth-4 leaf, got %d:\n%s", layout, maxStickyAncestors, stickyRows, plainDeep)
			}
			// Top 3 sticky rows must be Phase One, Submodule A, Deep Group in top-down order.
			if !strings.Contains(screenRow(scrDeep, 1), "Phase One") ||
				!strings.Contains(screenRow(scrDeep, 2), "Submodule A") ||
				!strings.Contains(screenRow(scrDeep, 3), "Deep Group") {
				t.Fatalf("%s sticky rows not in expected top-down order:\n%s", layout, plainDeep)
			}
			// Focused row DeepLeaf 14 must be visible strictly below the sticky rows (y >= 4).
			yFocus, _ := findRowContaining(scrDeep, "DeepLeaf 14")
			if yFocus < 1+stickyRows {
				t.Fatalf("%s focused row overlapped sticky headers: yFocus=%d stickyRows=%d\n%s", layout, yFocus, stickyRows, plainDeep)
			}

			// Walk UP all the way to DeepLeaf 01 (index 4): focused row must NEVER overlap sticky headers!
			for idx := 16; idx >= 4; idx-- {
				full.Do(page.Select{Index: idx}, s)
				scrStep := renderScreen(full, s, 80, 12)
				stickyCount := 0
				for y := 1; y < 12; y++ {
					if scrStep.CellAt(0, y).Rune == '│' {
						stickyCount++
					}
				}
				label := fmt.Sprintf("DeepLeaf %02d", idx-3)
				yf, _ := findRowContaining(scrStep, label)
				if yf < 1+stickyCount {
					t.Fatalf("%s upward walk idx=%d (%s): focused y=%d overlapped %d sticky rows:\n%s",
						layout, idx, label, yf, stickyCount, screenPlain(scrStep))
				}
			}

			// Opt-out via ui.tasks_sticky_ancestors=false disables sticky headers completely.
			s.flags["ui.tasks_sticky_ancestors"] = false
			full.Do(SelectTask(17), s)
			scrOptOut := renderScreen(full, s, 80, 12)
			for y := 1; y < 12; y++ {
				if scrOptOut.CellAt(0, y).Rune == '│' {
					t.Fatalf("%s opt-out should draw zero sticky rows:\n%s", layout, screenPlain(scrOptOut))
				}
			}
			s.flags["ui.tasks_sticky_ancestors"] = true

			// Tiny viewport (H=3 -> bodyH=2): sticky caps to 0 so focused row is never starved!
			scrTiny := renderScreen(full, s, 80, 3)
			for y := 1; y < 3; y++ {
				if scrTiny.CellAt(0, y).Rune == '│' {
					t.Fatalf("%s tiny viewport must draw 0 sticky rows:\n%s", layout, screenPlain(scrTiny))
				}
			}
			if _, row := findRowContaining(scrTiny, "DeepLeaf 14"); row == "" {
				t.Fatalf("%s tiny viewport lost focused row:\n%s", layout, screenPlain(scrTiny))
			}

			// Modal also pins sticky ancestors cleanly without Focus color or overlap.
			modal.Do(SelectTask(17), s)
			scrModal := renderScreen(modal, s, 72, 14) // listAvail = 9
			mSticky := 0
			for y := 3; y < 12; y++ {
				if scrModal.CellAt(1, y).Rune == '│' {
					mSticky++
					for x := 1; x < 70; x++ {
						cell := scrModal.CellAt(x, y)
						if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
							t.Fatalf("%s modal sticky y=%d x=%d illegally used Focus color", layout, y, x)
						}
					}
				}
			}
			if mSticky != maxStickyAncestors {
				t.Fatalf("%s modal expected %d sticky rows, got %d:\n%s", layout, maxStickyAncestors, mSticky, screenPlain(scrModal))
			}
			yMFocus, _ := findRowContaining(scrModal, "DeepLeaf 14")
			if yMFocus < 3+mSticky {
				t.Fatalf("%s modal focused row y=%d overlapped %d sticky rows:\n%s", layout, yMFocus, mSticky, screenPlain(scrModal))
			}
		})
	}
}

func TestStarGutterAlignmentAcrossClassicOutlineAndSticky(t *testing.T) {
	for _, layout := range []string{"classic", "outline"} {
		t.Run(layout, func(t *testing.T) {
			fullSpec, modalSpec := Specs()
			full := fullSpec.New()
			modal := modalSpec.New()
			s := newFakeSnap()
			s.flags["ui.tasks_hub_split"] = false
			s.flags["ui.tasks_tree_folding"] = true
			s.flags["ui.tasks_sticky_ancestors"] = true
			s.records["setting"] = []domain.Record{
				rec("setting", "ui.tasks_tree_layout", map[string]any{"value": layout}),
			}
			tasks := []domain.Record{
				rec("task", "root", map[string]any{"title": "Starred Root", "status": "todo", "level": 1, "starred": true}),
			}
			for i := 1; i <= 12; i++ {
				tasks = append(tasks, rec("task", fmt.Sprintf("c%02d", i), map[string]any{
					"title":    fmt.Sprintf("Child %02d", i),
					"status":   "todo",
					"level":    2,
					"parentId": "root",
					"starred":  i%2 == 0,
				}))
			}
			s.records["task"] = tasks

			// Scroll down so Starred Root pins as sticky header while starred & unstarred children render below!
			full.Do(SelectTask(12), s)
			scr := renderScreen(full, s, 80, 10)
			ySticky, rowSticky := findRowContaining(scr, "Starred Root")
			yEven, rowEven := findRowContaining(scr, "Child 12") // starred
			yOdd, rowOdd := findRowContaining(scr, "Child 11")   // unstarred
			if ySticky != 1 || yEven < 2 || yOdd < 2 || !strings.Contains(rowSticky, "Starred Root") {
				t.Fatalf("%s missing rows: sticky=%d even=%d odd=%d\n%s", layout, ySticky, yEven, yOdd, screenPlain(scr))
			}
			// Starred sticky row and starred content row BOTH put ★ at x=1; unstarred puts ' ' at x=1,
			// and Child 12 / Child 11 titles start at the EXACT same column!
			if scr.CellAt(1, ySticky).Rune != '★' || scr.CellAt(1, yEven).Rune != '★' || scr.CellAt(1, yOdd).Rune != ' ' {
				t.Fatalf("%s star gutter mismatch: sticky=%q even=%q odd=%q\n%s",
					layout, scr.CellAt(1, ySticky).Rune, scr.CellAt(1, yEven).Rune, scr.CellAt(1, yOdd).Rune, screenPlain(scr))
			}
			if colOf(rowEven, "Child 12") != colOf(rowOdd, "Child 11") {
				t.Fatalf("%s star gutter misaligned titles: starred col=%d unstarred col=%d\n%q\n%q",
					layout, colOf(rowEven, "Child 12"), colOf(rowOdd, "Child 11"), rowEven, rowOdd)
			}

			// Modal star gutter alignment across sticky, starred, and unstarred rows (star at x=2).
			modal.Do(SelectTask(12), s)
			mScr := renderScreen(modal, s, 70, 12)
			mySticky, _ := findRowContaining(mScr, "Starred Root")
			myEven, mRowEven := findRowContaining(mScr, "Child 12")
			myOdd, mRowOdd := findRowContaining(mScr, "Child 11")
			if mScr.CellAt(2, mySticky).Rune != '★' || mScr.CellAt(2, myEven).Rune != '★' || mScr.CellAt(2, myOdd).Rune != ' ' {
				t.Fatalf("%s modal star gutter mismatch: sticky=%q even=%q odd=%q\n%s",
					layout, mScr.CellAt(2, mySticky).Rune, mScr.CellAt(2, myEven).Rune, mScr.CellAt(2, myOdd).Rune, screenPlain(mScr))
			}
			if colOf(mRowEven, "Child 12") != colOf(mRowOdd, "Child 11") {
				t.Fatalf("%s modal star gutter misaligned titles: starred=%d unstarred=%d",
					layout, colOf(mRowEven, "Child 12"), colOf(mRowOdd, "Child 11"))
			}
		})
	}
}

func TestOutlineScrolloffIntegrationPreservesSubRowScrolling(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.tasks_sticky_ancestors"] = false
	s.flags["ui.tasks_root_spacing"] = false

	// 20 single-line tasks, bodyH=10, scrolloff=3 -> moving to row 7 should scroll top to 1 (keeping 3 rows below: 7,8,9 -> wait: 7 >= 0+10-3=7 -> top = 7-10+1+3 = 1).
	for i := range 20 {
		s.records["task"] = append(s.records["task"], rec("task", fmt.Sprintf("t%02d", i), map[string]any{
			"title":  fmt.Sprintf("Task %02d", i),
			"status": "todo",
			"level":  1,
		}))
	}
	renderScreen(p, s, 80, 11, 3)
	p.Do(page.Select{Index: 6}, s)
	renderScreen(p, s, 80, 11, 3)
	if got := p.Facts(s).Extra["scroll"]; got != "0" {
		t.Fatalf("at row 6 with scrolloff=3 in 10-line viewport: scroll=%s, want 0", got)
	}
	p.Do(page.Select{Index: 7}, s)
	renderScreen(p, s, 80, 11, 3)
	if got := p.Facts(s).Extra["scroll"]; got != "1" {
		t.Fatalf("at row 7 with scrolloff=3 in 10-line viewport: scroll=%s, want 1", got)
	}
}

func TestInlineEditingUnchangedInOutlineLayout(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_tree_layout", map[string]any{"value": "outline"}),
	}
	s.records["task"] = []domain.Record{
		rec("task", "r1", map[string]any{"title": "Heading", "status": "todo", "level": 1}),
		rec("task", "c1", map[string]any{"title": "Bullet", "status": "todo", "level": 2, "parentId": "r1"}),
	}

	// Edit H1 with A, type suffix, commit with esc -> emits Patch with full updated title.
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	for _, r := range " One" {
		p.Do(page.Type{Rune: r}, s)
	}
	scr := renderScreen(p, s, 80, 14)
	if !strings.Contains(screenPlain(scr), "# Heading One") {
		t.Fatalf("expected live inline edit on H1 row:\n%s", screenPlain(scr))
	}
	if _, _, vis := scr.Cursor(); !vis {
		t.Fatalf("expected visible hardware cursor during outline inline edit")
	}
	eff := p.Do(page.Command{Name: "commit"}, s)
	if len(eff) < 2 {
		t.Fatalf("expected Mode + Patch effects, got %#v", eff)
	}
	patch, ok := eff[1].(page.Patch)
	if !ok || patch.Props["title"] != "Heading One" {
		t.Fatalf("unexpected inline edit patch: %#v", eff[1])
	}
}
