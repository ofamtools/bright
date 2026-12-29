package render

import "testing"

func TestDrawTruncatedKeepsTheEllipsisInsideTheWidth(t *testing.T) {
	pal := DefaultPalette()
	for _, tc := range []struct {
		name, text string
		width      int
		want       map[int]rune
		end        int
	}{
		{"fits", "abc", 3, map[int]rune{0: 'a', 2: 'c'}, 3},
		{"cut", "abcdef", 4, map[int]rune{0: 'a', 2: 'c', 3: '…'}, 4},
		{"one cell", "abc", 1, map[int]rune{0: '…'}, 1},
		{"wide runes", "日本語", 5, map[int]rune{0: '日', 2: '本', 4: '…'}, 5},
	} {
		scr := NewScreen(12, 1)
		scr.BeginFrame(pal.Bg)
		if end := scr.DrawTruncated(0, 0, tc.width, tc.text, pal.Text, pal.Bg, 0); end != tc.end {
			t.Errorf("%s: end = %d, want %d", tc.name, end, tc.end)
		}
		for x, want := range tc.want {
			if got := scr.CellAt(x, 0).Rune; got != want {
				t.Errorf("%s: cell %d = %q, want %q", tc.name, x, got, want)
			}
		}
	}
}
