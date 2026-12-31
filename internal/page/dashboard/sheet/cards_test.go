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
