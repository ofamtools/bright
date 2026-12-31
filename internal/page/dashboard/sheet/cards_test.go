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

type drawSnapshot struct{ page.Snapshot }

func (drawSnapshot) Now() time.Time                 { return time.Unix(1000, 0) }
func (drawSnapshot) Flag(_ string, other bool) bool { return other }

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
