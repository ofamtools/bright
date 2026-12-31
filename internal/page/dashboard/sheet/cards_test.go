package sheet

import (
	"strings"
	"testing"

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
