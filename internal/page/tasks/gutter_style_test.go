package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestStatusAndPriorityGutterStylingAndFocusExclusivity(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t-sel", map[string]any{"title": "Focused Active", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t-p0", map[string]any{"title": "Urgent P0", "status": "todo", "priority": "p0", "level": 1, "starred": true}),
		rec("task", "t-p1", map[string]any{"title": "High P1", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t-p2", map[string]any{"title": "Normal P2", "status": "todo", "priority": "p2", "level": 1}),
		rec("task", "t-p3", map[string]any{"title": "Low P3", "status": "todo", "priority": "p3", "level": 1}),
		rec("task", "t-prog", map[string]any{"title": "Working Item", "status": "in_progress", "priority": "p2", "level": 1}),
		rec("task", "t-rev", map[string]any{"title": "Review Item", "status": "review", "priority": "p1", "level": 1}),
		rec("task", "t-blk", map[string]any{"title": "Blocked Item", "status": "blocked", "priority": "p1", "level": 1}),
		rec("task", "t-done", map[string]any{"title": "Done Item", "status": "done", "priority": "p0", "level": 1}),
		rec("task", "t-canc", map[string]any{"title": "Cancelled Item", "status": "cancelled", "priority": "p1", "level": 1}),
	}

	scr := renderScreen(p, s, 90, 20)
	pal := render.DefaultPalette()

	// Focused row (index 0) owns pal.Focus bar at x=0 and pal.FocusBg fill.
	ySel, _ := findRowContaining(scr, "Focused Active")
	if c := scr.CellAt(0, ySel); c.Rune != '▌' || c.FG != pal.Focus || c.BG != pal.FocusBg {
		t.Fatalf("focused row gutter = %+v, want ▌ Focus/FocusBg", c)
	}

	// Unfocused rows get distinct priority/status gutter bars at x=0, NEVER pal.Focus / pal.FocusBg, and NEVER sticky '│'.
	cases := []struct {
		title      string
		wantRune   rune
		wantFG     vt.Color
		wantTitle  vt.Color
		wantDim    bool
		wantStrike bool
	}{
		{"Urgent P0", '┃', pal.Crimson, pal.Amber, false, false}, // starred overrides title FG to Amber
		{"High P1", '▎', pal.Amber, pal.Text, false, false},
		{"Normal P2", '▏', pal.Slate, pal.Text, false, false},
		{"Low P3", '▏', pal.Muted, pal.TextDim, true, false},
		{"Working Item", '▎', pal.Blue, pal.Text, false, false},
		{"Review Item", '▎', pal.Cyan, pal.Cyan, false, false},
		{"Blocked Item", '┃', pal.Rose, pal.Rose, false, false},
		{"Done Item", '▏', pal.Muted, pal.Muted, false, true},
		{"Cancelled Item", '▏', pal.Muted, pal.Muted, true, false},
	}

	for _, tc := range cases {
		y, row := findRowContaining(scr, tc.title)
		if y < 0 {
			t.Fatalf("row %q not rendered:\n%s", tc.title, screenPlain(scr))
		}
		bar := scr.CellAt(0, y)
		if bar.Rune != tc.wantRune || bar.FG != tc.wantFG {
			t.Errorf("%q gutter cell(0,%d) = (%q, fg=%v), want (%q, fg=%v)", tc.title, y, bar.Rune, bar.FG, tc.wantRune, tc.wantFG)
		}
		if bar.Rune == '│' {
			t.Errorf("%q gutter must never reuse sticky rail rune '│'", tc.title)
		}
		titleCol := colOf(row, tc.title)
		tCell := scr.CellAt(titleCol, y)
		if tCell.FG != tc.wantTitle {
			t.Errorf("%q title FG = %v, want %v", tc.title, tCell.FG, tc.wantTitle)
		}
		if tc.wantDim && tCell.Attrs&vt.AttrDim == 0 {
			t.Errorf("%q expected AttrDim on title, got attrs=%v", tc.title, tCell.Attrs)
		}
		if tc.wantStrike {
			want := vt.AttrItalic | vt.AttrStrike
			if tCell.Attrs&want != want || tCell.Attrs&vt.AttrDim != 0 {
				t.Errorf("%q expected italic+strikethrough without dim, got attrs=%v", tc.title, tCell.Attrs)
			}
		}
		// Exclusive Focus color invariant across the entire unfocused row.
		for x := range 90 {
			cell := scr.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
				t.Fatalf("%q unfocused cell(%d,%d) leaked Focus color: %+v", tc.title, x, y, cell)
			}
		}
	}

	// Fixed 2-cell star gutter stays strictly column-aligned between starred (Urgent P0) and unstarred (High P1).
	yP0, rowP0 := findRowContaining(scr, "Urgent P0")
	yP1, rowP1 := findRowContaining(scr, "High P1")
	if scr.CellAt(1, yP0).Rune != '★' || scr.CellAt(1, yP1).Rune != ' ' {
		t.Fatalf("star gutter broken: p0=%q p1=%q", scr.CellAt(1, yP0).Rune, scr.CellAt(1, yP1).Rune)
	}
	if colOf(rowP0, "Urgent P0") != colOf(rowP1, "High P1") {
		t.Fatalf("star gutter misaligned titles: p0 col=%d p1 col=%d\n%q\n%q", colOf(rowP0, "Urgent P0"), colOf(rowP1, "High P1"), rowP0, rowP1)
	}

	// Opt-out via ui.tasks_gutter_styling=false suppresses unfocused left-gutter bars.
	s.flags["ui.tasks_gutter_styling"] = false
	scrOff := renderScreen(p, s, 90, 20)
	yBlkOff, _ := findRowContaining(scrOff, "Blocked Item")
	if c := scrOff.CellAt(0, yBlkOff); c.Rune != 0 && c.Rune != ' ' {
		t.Fatalf("ui.tasks_gutter_styling=false drew gutter rune %q on Blocked Item", c.Rune)
	}

	// Even if a custom theme sets Rose == Focus, resolveTaskGutterStyle guards against pal.Focus.
	customPal := render.DefaultPalette()
	customPal.Rose = customPal.Focus
	gs := resolveTaskGutterStyle(nodeClassic, "blocked", "p0", false, false, "◆", "cyan", customPal)
	if gs.barFG == customPal.Focus || gs.markerFG == customPal.Focus || gs.titleFG == customPal.Focus {
		t.Fatalf("gutter style leaked pal.Focus under colliding theme: %+v", gs)
	}
}

func TestTreeEditorKeepBlankSpacersAndTrimEndingEmpty(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.tasks_root_spacing"] = false
	t1 := rec("task", "t1", map[string]any{"title": "Alpha", "status": "todo", "priority": "p1", "level": 1})
	s.records["task"] = []domain.Record{t1}

	// 1. Insert below t1 -> blank b1 created -> press Enter -> b1 is KEPT as spacer and b2 is requested!
	p.Do(page.Command{Name: "insert_below"}, s)
	b1 := rec("task", "b1", map[string]any{"title": "", "status": "todo", "priority": "p1", "level": 1})
	s.records["task"] = []domain.Record{t1, b1}
	p.Do(page.Created{Record: b1}, s)
	if f := p.Facts(s); !f.Editing || f.Extra["editID"] != "b1" {
		t.Fatalf("expected editing b1, got %+v", f.Extra)
	}

	// Hit Enter on blank b1 -> keeps b1 (no Delete!) and emits InsertTask for next line below b1.
	enterEff := p.Do(page.Command{Name: "commit_and_new"}, s)
	hasInsert := false
	for _, ef := range enterEff {
		if _, isDel := ef.(page.Delete); isDel {
			t.Fatalf("Enter on blank spacer b1 must keep b1, got Delete: %#v", enterEff)
		}
		if ins, ok := ef.(page.InsertTask); ok && ins.AnchorID == "b1" && !ins.Above {
			hasInsert = true
		}
	}
	if !hasInsert {
		t.Fatalf("Enter on blank spacer b1 should insert next line below b1, got %#v", enterEff)
	}

	// Simulate app creating b2 below b1.
	b2 := rec("task", "b2", map[string]any{"title": "", "status": "todo", "priority": "p1", "level": 1})
	s.records["task"] = []domain.Record{t1, b1, b2}
	p.Do(page.Created{Record: b2}, s)
	if f := p.Facts(s); !f.Editing || f.Extra["editID"] != "b2" {
		t.Fatalf("expected editing b2, got %+v", f.Extra)
	}

	// 2. Hit Escape on trailing empty b2 -> deletes ONLY b2, keeps b1, and focuses b1!
	escEff := p.Do(page.Command{Name: "commit"}, s)
	if len(escEff) != 2 || escEff[0] != (page.Mode{Insert: false}) || escEff[1] != (page.Delete{Ref: b2.Ref()}) {
		t.Fatalf("Esc on trailing empty b2 = %#v, want [Mode{false}, Delete{b2}]", escEff)
	}
	s.records["task"] = []domain.Record{t1, b1}
	if f := p.Facts(s); f.Editing || f.Focused.ID != "b1" {
		t.Fatalf("after trimming b2, expected normal mode focused on kept spacer b1, got editing=%v focused=%s", f.Editing, f.Focused.ID)
	}

	// 3. Kept blank spacer b1 renders quietly without "(empty task)" noise while keeping focus highlight.
	scr := renderScreen(p, s, 80, 12)
	plain := screenPlain(scr)
	if strings.Contains(plain, "(empty task)") {
		t.Fatalf("kept blank spacer should render cleanly without '(empty task)':\n%s", plain)
	}

	// 4. Inspecting an existing kept spacer (edit -> esc without typing) does NOT delete it.
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	reEscEff := p.Do(page.Command{Name: "commit"}, s)
	for _, ef := range reEscEff {
		if _, isDel := ef.(page.Delete); isDel {
			t.Fatalf("Esc on existing kept spacer b1 must not delete it: %#v", reEscEff)
		}
	}

	// 5. Insert above (O) then immediate Esc deletes newly created blank and restores focus to anchor.
	p.Do(SelectTask(0), s) // t1
	p.Do(page.Command{Name: "insert_above"}, s)
	bAbove := rec("task", "b-above", map[string]any{"title": "", "status": "todo", "priority": "p1", "level": 1})
	s.records["task"] = []domain.Record{bAbove, t1, b1}
	p.Do(page.Created{Record: bAbove}, s)
	aboveEsc := p.Do(page.Command{Name: "commit"}, s)
	if len(aboveEsc) != 2 || aboveEsc[1] != (page.Delete{Ref: bAbove.Ref()}) {
		t.Fatalf("Esc after O = %#v, want Delete{b-above}", aboveEsc)
	}
	s.records["task"] = []domain.Record{t1, b1}
	if got := p.Facts(s).Focused.ID; got != "t1" {
		t.Fatalf("focus after cancelling O = %s, want t1", got)
	}

	// 6. Opt-out ui.tasks_keep_spacers=false prevents Enter from keeping blank spacer lines.
	s.flags["ui.tasks_keep_spacers"] = false
	p.Do(SelectTask(0), s)
	p.Do(page.Command{Name: "insert_below"}, s)
	bOpt := rec("task", "b-opt", map[string]any{"title": "", "status": "todo", "priority": "p1", "level": 1})
	s.records["task"] = []domain.Record{t1, bOpt, b1}
	p.Do(page.Created{Record: bOpt}, s)
	optEnter := p.Do(page.Command{Name: "commit_and_new"}, s)
	if len(optEnter) != 2 || optEnter[0] != (page.Mode{Insert: false}) || optEnter[1] != (page.Delete{Ref: bOpt.Ref()}) {
		t.Fatalf("ui.tasks_keep_spacers=false Enter on blank = %#v, want [Mode{false}, Delete{b-opt}]", optEnter)
	}
}

type searchSnap struct{ *fakeSnap }

func (searchSnap) Search() string { return "Alpha" }

// Under a search the blank line is only visible while it is edited. The next one still goes below it.
func TestEnterOnSpacerUnderSearchInsertsBelowIt(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := searchSnap{newFakeSnap()}
	s.flags["ui.tasks_hub_split"] = false
	t1 := rec("task", "t1", map[string]any{"title": "Alpha", "status": "todo", "level": 1})
	t2 := rec("task", "t2", map[string]any{"title": "Alpha child", "status": "todo", "level": 2, "parentId": "t1"})
	b1 := rec("task", "b1", map[string]any{"title": "", "status": "todo", "level": 2, "parentId": "t1"})
	s.records["task"] = []domain.Record{t1, t2} // what the search finds
	s.taskTree = []domain.Record{t1, t2, b1}
	p.Do(page.Created{Record: b1}, s)
	for _, ef := range p.Do(page.Command{Name: "commit_and_new"}, s) {
		if ins, ok := ef.(page.InsertTask); ok {
			if ins.AnchorID != "b1" || ins.ParentID != "t1" {
				t.Fatalf("next line goes below %q under %q, want b1 under t1", ins.AnchorID, ins.ParentID)
			}
			return
		}
	}
	t.Fatal("no next line")
}
