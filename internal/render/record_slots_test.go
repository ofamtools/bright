package render

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestDrawMarksTakesTheFirstBlankCell(t *testing.T) {
	pal := DefaultPalette()
	marked := domain.Record{Kind: "task", ID: "a", Props: map[string]any{"marked": true}}
	plain := domain.Record{Kind: "task", ID: "b"}
	for _, tc := range []struct {
		name, text, want string
		rec              domain.Record
	}{
		{"empty gutter", "   Title  ", "✓  Title  ", marked},
		{"starred", "★  Title  ", "★✓ Title  ", marked},
		{"focused and starred", "▌★ Title  ", "▌★✓Title  ", marked},
		{"no gutter", "Title     ", "Title    ✓", marked},
		{"wide rune", "日本 Titl ", "日本 Titl✓", marked},
		{"full", "TitleTitle", "TitleTitle", marked},
		{"not marked", "   Title  ", "   Title  ", plain},
	} {
		scr := NewScreen(10, 2)
		scr.BeginFrame(pal.Bg)
		for y := range 2 { // the same record on two lines: each has its mark
			scr.DrawText(0, y, 10, tc.text, pal.Text, pal.Bg, 0)
			scr.MarkRecord(tc.rec, Rect{X: 0, Y: y, W: 10, H: 1})
			scr.MarkRecord(tc.rec, Rect{X: 0, Y: y, W: 10, H: 1}) // a view inside of the row
		}
		scr.DrawMarks(pal)
		for y := range 2 {
			got := ""
			for x := range 10 {
				if cell := scr.CellAt(x, y); cell.Width > 0 {
					got += string(cell.Rune)
				}
			}
			if got != tc.want {
				t.Errorf("%s, line %d: %q, want %q", tc.name, y, got, tc.want)
			}
		}
	}
}
