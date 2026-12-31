package sheet

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
)

// A pane is its own line, its last prompt on one line, and the start of its last answer. One that
// never got a prompt stays a single line, and so does every pane when the setting is 0.
func TestAPaneCardIsAsHighAsWhatItHasToSay(t *testing.T) {
	rows := []board.Row{
		{Title: "long", Asked: "do it", Said: "one\ntwo\nthree\nfour"},
		{Title: "shell"},
		{Title: "short", Asked: "do it", Said: "one"},
	}
	for _, c := range []struct {
		most int
		want []int
	}{{3, []int{5, 1, 3}}, {0, []int{1, 1, 1}}} {
		v := View{W: 90, H: 60, Gap: 1, Hidden: true, Places: map[string]Place{}, Section: board.Panes,
			Board: &board.Board{Sections: []board.Section{{ID: board.Panes, Rows: rows, Preview: c.most}}}}.Arranged()
		card, y := v.Cards[0], titleRows
		stops, _ := v.Stops(0)
		for i, want := range c.want {
			if got := card.Rows[i]; got.H != want || got.Y != y || got.Step != want+1 {
				t.Errorf("%d lines, %s: %+v, want %d lines at %d", c.most, rows[i].Title, got, want, y)
			}
			if i > 0 && stops[i+1].Top != card.Y+y {
				t.Errorf("%d lines, %s: the cursor stops at %d, want %d", c.most, rows[i].Title, stops[i+1].Top, card.Y+y)
			}
			y += want + 1
		}
		if card.H != y+1 {
			t.Errorf("%d lines: the card has %d, want %d", c.most, card.H, y+1)
		}
	}
}

func TestAPreviewEndsWhereItIsCut(t *testing.T) {
	got := board.Preview(board.Row{Asked: "do it", Said: "one\ntwo\n" + strings.Repeat("word ", 40)}, 20, 3)
	if len(got) != 4 || got[0].Text != "› do it" || got[1].Text != "one" || !strings.HasSuffix(got[3].Text, "…") {
		t.Fatalf("preview = %+v", got)
	}
	if w := render.StringWidth(got[3].Text); w > 20 {
		t.Errorf("the last line is %d wide", w)
	}
	if whole := board.Preview(board.Row{Said: "one\ntwo"}, 20, 3); len(whole) != 2 || whole[1].Text != "two" {
		t.Errorf("a short answer = %+v", whole)
	}
}

type drawSnapshot struct {
	page.Snapshot
	flags map[string]bool
}

func (drawSnapshot) Now() time.Time { return time.Unix(1000, 0) }
func (s drawSnapshot) Flag(name string, other bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return other
}

// drawn are the lines of a card with these rows, one line for each.
func drawn(sec board.Section, bars bool) []string {
	const w = 90
	v := View{W: w, H: 40, Hidden: true, Bars: bars, Places: map[string]Place{}, Section: sec.ID,
		Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
	scr, pal := render.NewScreen(w, 40), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	v.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: 40}, Palette: pal}, drawSnapshot{})
	var out []string
	for i := range sec.Rows {
		var b strings.Builder
		for x := range w {
			b.WriteRune(max(' ', scr.CellAt(x, HeaderRows+v.Cards[0].Y+v.Cards[0].Rows[i].Y).Rune))
		}
		out = append(out, b.String())
	}
	return out
}

func TestATitleHasTheRoomThatNothingElseTakes(t *testing.T) {
	title := strings.Repeat("x", 200)
	dots := []domain.DotSpec{{Ref: domain.Ref{Kind: "pr", ID: "1"}, Kind: "pr", Glyph: "o"}}
	style := render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}
	for _, list := range []string{board.Tasks, board.Flows, board.Links} {
		lines := drawn(board.Section{ID: list, Rows: []board.Row{
			{Title: title, Share: -1},
			{Title: title, Share: -1, Pills: []board.Pill{{Text: "lane"}}},
			{Title: title, Share: -1, Record: domain.Record{Kind: "task", ID: "a"}, Dots: dots, Style: style},
		}}, true)
		bare := strings.Count(lines[0], "x")
		if bare < 90-20 {
			t.Errorf("%s: a title alone has only %d cells: %q", list, bare, lines[0])
		}
		if got := bare - strings.Count(lines[1], "x"); got != len(" lane ")+1 || !strings.Contains(lines[1], " lane ") {
			t.Errorf("%s: one pill takes %d cells: %q", list, got, lines[1])
		}
		if got := bare - strings.Count(lines[2], "x"); got < 3 || got > 5 {
			t.Errorf("%s: one dot takes %d cells: %q", list, got, lines[2])
		}
	}
}

func TestACountHasABarBesideIt(t *testing.T) {
	sec := board.Section{ID: board.Tasks, Lists: true, Rows: []board.Row{
		{Title: "none", Share: 0, Count: "0/4"},
		{Title: "some", Share: 45, Count: "45/100"},
		{Title: "all", Share: 100, Count: "4/4"},
		{Title: "empty", Share: -1, Count: "0/0"},
	}}
	bars := []string{"▱▱▱▱▱▱▱▱", "▰▰▰▱▱▱▱▱", "▰▰▰▰▰▰▰▰", ""}
	at := map[int]bool{}
	for i, line := range drawn(sec, true) {
		if !strings.Contains(line, " "+sec.Rows[i].Count+" ") || !strings.Contains(line, bars[i]) || bars[i] == "" && strings.ContainsAny(line, "▰▱") {
			t.Errorf("%s: %q, want the bar %q", sec.Rows[i].Title, line, bars[i])
		}
		if bars[i] != "" {
			at[textWidth(line[:strings.Index(line, bars[i])])] = true
		}
	}
	if len(at) != 1 {
		t.Errorf("the bars begin at %v, want one column", at)
	}
	for i, line := range drawn(sec, false) {
		if !strings.Contains(line, " "+sec.Rows[i].Count+" ") || strings.ContainsAny(line, "▰▱") {
			t.Errorf("without bars %s: %q", sec.Rows[i].Title, line)
		}
	}
}

func TestPaneStatusBadgeRendersOnNarrowCardsAndRespectsOptOut(t *testing.T) {
	const w = 56 // narrower than the old 78-col secondary pill gate
	sec := board.Section{ID: board.Panes, Title: "Panes", Tone: "blue", Rows: []board.Row{
		{Title: "Worker A", Glyph: "●", Tone: "cyan", Status: "running", StatusBadge: board.Pill{Text: "working", Tone: "running"}, Share: -1},
		{Title: "Worker B", Glyph: "◆", Tone: "gold", Status: "needs_input", StatusBadge: board.Pill{Text: "needs you", Tone: "needs_input"}, Share: -1},
		{Title: "Shell", Glyph: "○", Tone: "slate", Status: "idle", StatusBadge: board.Pill{Text: "idle", Tone: "idle"}, Share: -1},
	}}
	renderWith := func(snap drawSnapshot) (*render.Screen, render.Palette, []string) {
		v := View{W: w, H: 30, Hidden: true, Places: map[string]Place{}, Section: board.Panes,
			Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
		scr, pal := render.NewScreen(w, 30), render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		v.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: 30}, Palette: pal}, snap)
		var out []string
		for i := range sec.Rows {
			var b strings.Builder
			y := HeaderRows + v.Cards[0].Y + v.Cards[0].Rows[i].Y
			for x := range w {
				cell := scr.CellAt(x, y)
				if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
					t.Errorf("row %d col %d leaked Focus color on unfocused card", i, x)
				}
				b.WriteRune(max(' ', cell.Rune))
			}
			out = append(out, b.String())
		}
		return scr, pal, out
	}

	_, _, lines := renderWith(drawSnapshot{})
	for i, want := range []string{" working ", " needs you ", " idle "} {
		if !strings.Contains(lines[i], want) || !strings.Contains(lines[i], sec.Rows[i].Glyph) {
			t.Errorf("row %d = %q, want badge %q and gutter glyph %q", i, lines[i], want, sec.Rows[i].Glyph)
		}
	}

	_, _, offLines := renderWith(drawSnapshot{flags: map[string]bool{domain.DashboardPaneStatusBadgeSetting: false}})
	for i, hidden := range []string{" working ", " needs you ", " idle "} {
		if strings.Contains(offLines[i], hidden) {
			t.Errorf("opt-out row %d still contains %q: %q", i, hidden, offLines[i])
		}
		if !strings.Contains(offLines[i], sec.Rows[i].Glyph) {
			t.Errorf("opt-out row %d lost gutter glyph %q: %q", i, sec.Rows[i].Glyph, offLines[i])
		}
	}
}

func TestAgentTasksStatusBadgeRendersOnLine1AndRespectsOptOut(t *testing.T) {
	const w = 72
	sec := board.Section{ID: board.Agents, Title: "Agent tasks", Tone: "teal", Rows: []board.Row{
		{
			Title: "Ship dashboard badges", Glyph: "◆", Tone: "amber", Status: "needs_you",
			StatusBadge: board.Pill{Text: "needs you", Tone: "needs_input"},
			Pills:       []board.Pill{{Text: "1 prompt", Tone: "violet"}},
			Detail:      "Waiting for approval", Share: -1,
		},
		{
			Title: "Fix flaky race", Glyph: "✗", Tone: "orange", Status: "blocked",
			StatusBadge: board.Pill{Text: "blocked", Tone: "blocked"},
			Pills:       []board.Pill{{Text: "2 prompts", Tone: "violet"}},
			Detail:      "Needs API key", Share: 50, Count: "1/2",
		},
		{
			Title: "Review PR", Glyph: "◇", Tone: "violet", Status: "in_review",
			StatusBadge: board.Pill{Text: "in review", Tone: "review"},
			Detail:      "Diff ready", Share: -1,
		},
	}}
	renderLines := func(snap drawSnapshot) (line1, line2 []string) {
		v := View{W: w, H: 40, Hidden: true, Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
		scr, pal := render.NewScreen(w, 40), render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		v.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: 40}, Palette: pal}, snap)
		readRow := func(y int) string {
			var b strings.Builder
			for x := range w {
				cell := scr.CellAt(x, y)
				if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
					t.Errorf("y=%d x=%d leaked Focus color on unfocused Agent tasks card", y, x)
				}
				b.WriteRune(max(' ', cell.Rune))
			}
			return b.String()
		}
		for i := range sec.Rows {
			y := HeaderRows + v.Cards[0].Y + v.Cards[0].Rows[i].Y
			line1 = append(line1, readRow(y))
			line2 = append(line2, readRow(y+1))
		}
		return line1, line2
	}

	l1, l2 := renderLines(drawSnapshot{})
	for i, wantBadge := range []string{" needs you ", " blocked ", " in review "} {
		if !strings.Contains(l1[i], wantBadge) {
			t.Errorf("row %d line 1 = %q, want badge %q", i, l1[i], wantBadge)
		}
		if strings.Contains(l2[i], wantBadge) {
			t.Errorf("row %d line 2 duplicated badge %q: %q", i, wantBadge, l2[i])
		}
		if !strings.Contains(l2[i], sec.Rows[i].Detail) {
			t.Errorf("row %d line 2 lost detail %q: %q", i, sec.Rows[i].Detail, l2[i])
		}
	}
	if !strings.Contains(l2[0], " 1 prompt ") {
		t.Errorf("row 0 line 2 lost secondary pill: %q", l2[0])
	}
	if !strings.Contains(l2[1], " 2 prompts ") || !strings.Contains(l2[1], "1/2") {
		t.Errorf("row 1 line 2 lost share/pill: %q", l2[1])
	}

	off1, off2 := renderLines(drawSnapshot{flags: map[string]bool{domain.DashboardAgentTaskStatusBadgeSetting: false}})
	for i, wantBadge := range []string{" needs you ", " blocked ", " in review "} {
		if strings.Contains(off1[i], wantBadge) {
			t.Errorf("opt-out row %d line 1 still shows %q: %q", i, wantBadge, off1[i])
		}
		if !strings.Contains(off2[i], wantBadge) {
			t.Errorf("opt-out row %d line 2 missing fallback status pill %q: %q", i, wantBadge, off2[i])
		}
	}
}

func TestChecklistTreeParityRendersCleanChromeAndDoneDivider(t *testing.T) {
	const w = 72
	sec := board.Section{
		ID: board.Tasks, Title: "Launch", Tone: "emerald", Back: "← Checklists",
		ChecklistTree: true, HasTreeIndent: true,
		Rows: []board.Row{
			{Title: "Parent", Glyph: "◐", Tone: "cyan", GutterBar: "▎", GutterTone: "cyan", StatePill: board.Pill{Text: "[doing]", Tone: "cyan"}, Share: -1, Branch: board.Branch{Depth: 0, Folds: true, Open: true}},
			{Title: "Child", Glyph: "☐", Tone: "muted", GutterBar: "▏", GutterTone: "slate", Fresh: true, Share: -1, Branch: board.Branch{Depth: 1}},
			{Title: "Folded", Glyph: "☐", Tone: "muted", GutterBar: "▏", GutterTone: "slate", Fresh: true, Share: -1, Branch: board.Branch{Depth: 0, Folds: true, Open: false, Hidden: 2}},
			{Blank: true, Share: -1},
			{Title: "Shipped", Glyph: "☑", Tone: "emerald", GutterBar: "▏", GutterTone: "muted", Done: true, Share: -1, Branch: board.Branch{Depth: 0, Divider: "Done (1)"}},
		},
	}
	v := View{W: w, H: 40, Hidden: true, Places: map[string]Place{}, Section: board.Tasks,
		Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
	scr, pal := render.NewScreen(w, 40), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	v.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: 40}, Palette: pal}, drawSnapshot{})
	var all strings.Builder
	for y := range 40 {
		for x := range w {
			all.WriteRune(max(' ', scr.CellAt(x, y).Rune))
		}
		all.WriteByte('\n')
	}
	got := all.String()
	for _, want := range []string{"▾", "▸", "(+2)", "[doing]", "▎", "─── Done (1)"} {
		if !strings.Contains(got, want) {
			t.Errorf("checklist tree parity missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "├─") || strings.Contains(got, "└─") {
		t.Errorf("checklist tree parity should not draw ASCII connectors:\n%s", got)
	}
}

func TestChecklistSecondPhaseSubtaskSpacing(t *testing.T) {
	rows := []board.Row{
		{Title: "Root A", Share: -1, Branch: board.Branch{Depth: 0, Folds: true, Open: true}},
		{Title: "Subtask A1", Share: -1, Branch: board.Branch{Depth: 1}},
		{Title: "Subtask A2", Share: -1, Branch: board.Branch{Depth: 1}},
		{Title: "Root B", Share: -1, Branch: board.Branch{Depth: 0}},
		{Blank: true, Share: -1, Branch: board.Branch{Depth: 0}},
		{Title: "Root C", Share: -1, Branch: board.Branch{Depth: 0}},
		{Title: "Root D", Share: -1, Branch: board.Branch{Depth: 0}},
	}

	t.Run("checklist tree parity keeps subtasks tight and avoids double-spaced blanks", func(t *testing.T) {
		sec := board.Section{ID: board.Tasks, ChecklistTree: true, Rows: rows}
		v := View{W: 72, H: 40, Gap: 1, Hidden: true, Places: map[string]Place{}, Section: board.Tasks,
			Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
		spans := v.Cards[0].Rows
		// Root A -> Subtask A1 (gap=0), Subtask A1 -> Subtask A2 (gap=0),
		// Subtask A2 -> Root B (gap=1), Root B -> Blank (gap=0), Blank -> Root C (gap=0),
		// Root C -> Root D (gap=1), Root D last (gap=1).
		wantSteps := []int{1, 1, 2, 1, 1, 2, 2}
		for i, want := range wantSteps {
			if spans[i].Step != want {
				t.Errorf("row %d (%q): Step = %d (H=%d), want %d", i, rows[i].Title, spans[i].Step, spans[i].H, want)
			}
		}
		if spans[1].Y != spans[0].Y+1 || spans[2].Y != spans[1].Y+1 {
			t.Errorf("subtasks not contiguous under root: Ys = [%d, %d, %d]", spans[0].Y, spans[1].Y, spans[2].Y)
		}
		if spans[3].Y != spans[2].Y+2 {
			t.Errorf("root B should keep Gap after root A tree: A2.Y=%d, B.Y=%d", spans[2].Y, spans[3].Y)
		}
		if spans[5].Y != spans[3].Y+2 {
			t.Errorf("blank spacer between Root B and Root C should occupy exactly 1 line, not double-spaced: B.Y=%d, Blank.Y=%d, C.Y=%d", spans[3].Y, spans[4].Y, spans[5].Y)
		}
	})

	t.Run("opt-out legacy mode preserves uniform Gap on every row", func(t *testing.T) {
		sec := board.Section{ID: board.Tasks, ChecklistTree: false, Rows: rows}
		v := View{W: 72, H: 40, Gap: 1, Hidden: true, Places: map[string]Place{}, Section: board.Tasks,
			Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
		for i, sp := range v.Cards[0].Rows {
			if sp.Step != sp.H+1 {
				t.Errorf("legacy row %d: Step = %d, want %d", i, sp.Step, sp.H+1)
			}
		}
	})
}

func TestTurnsRowRendersStatusBadgeAndAgentNamePillOnNarrowCard(t *testing.T) {
	const w = 60
	sec := board.Section{ID: board.Turns, Title: "Turns", Tone: "cyan", Rows: []board.Row{
		{
			Title: "Fix dashboard checklist spacing and configurable sections", Glyph: "●", Tone: "cyan",
			Status: "working", StatusBadge: board.Pill{Text: "working", Tone: "running"},
			Pills: []board.Pill{{Text: "Builder", Tone: "sky"}}, Share: -1,
		},
		{
			Title: "Summarize release", Glyph: "✓", Tone: "emerald", Unread: true,
			Status: "answered", StatusBadge: board.Pill{Text: "answered", Tone: "done"},
			Pills: []board.Pill{{Text: "Reviewer", Tone: "sky"}}, Share: -1,
		},
	}}
	// Even with ui.dashboard_pane_status_badge=false, Turns still shows its prompt status badge.
	snap := drawSnapshot{flags: map[string]bool{domain.DashboardPaneStatusBadgeSetting: false}}
	v := View{W: w, H: 30, Hidden: true, Places: map[string]Place{}, Section: board.Turns,
		Board: &board.Board{Sections: []board.Section{sec}}}.Arranged()
	scr, pal := render.NewScreen(w, 30), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	v.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: 30}, Palette: pal}, snap)
	for i, want := range [][2]string{{" working ", " Builder "}, {" answered ", " Reviewer "}} {
		var b strings.Builder
		y := HeaderRows + v.Cards[0].Y + v.Cards[0].Rows[i].Y
		for x := range w {
			cell := scr.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
				t.Errorf("row %d col %d leaked Focus color on unfocused Turns card", i, x)
			}
			b.WriteRune(max(' ', cell.Rune))
		}
		line := b.String()
		if !strings.Contains(line, want[0]) || !strings.Contains(line, want[1]) {
			t.Errorf("Turns row %d = %q, want status %q and agent %q", i, line, want[0], want[1])
		}
	}
}

func TestViewSectionsFiltersViaVisibleSections(t *testing.T) {
	v := View{
		W: 120, H: 40, Hidden: true, Places: map[string]Place{}, Section: board.Turns,
		VisibleSections: "tasks,turns,topics",
		Board: &board.Board{Sections: []board.Section{
			{ID: board.Agents, Title: "Agent tasks"},
			{ID: board.Flows, Title: "Lanes & pipelines"},
			{ID: board.Tasks, Title: "Checklists"},
			{ID: board.Turns, Title: "Turns"},
			{ID: board.Topics, Title: "Topics"},
		}},
	}.Arranged()
	secs := v.Sections()
	if len(secs) != 3 || secs[0].ID != board.Tasks || secs[1].ID != board.Turns || secs[2].ID != board.Topics {
		t.Fatalf("filtered Sections() = %+v, want [tasks turns topics]", secs)
	}
	if len(v.Cards) != 3 {
		t.Fatalf("Cards = %d, want 3", len(v.Cards))
	}
	stops, _ := v.Stops(0)
	if len(stops) == 0 {
		t.Fatalf("expected non-empty Stops")
	}
}
