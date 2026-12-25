package vt

import "testing"

func TestAttrStrikeSGR(t *testing.T) {
	if AttrStrike != 1<<5 {
		t.Fatalf("AttrStrike = %#x, want %#x", AttrStrike, Attr(1<<5))
	}

	term := New(40, 4)
	// SGR 9 enables strikethrough; SGR 3+9 combines italic and strikethrough;
	// SGR 29 clears only strikethrough while keeping italic; SGR 0 clears all.
	_, _ = term.Write([]byte("A\x1b[9mB\x1b[3mC\x1b[29mD\x1b[9mE\x1b[0mF"))

	snap := term.Snapshot(nil)
	checks := []struct {
		col       int
		wantRune  rune
		wantAttrs Attr
	}{
		{0, 'A', 0},
		{1, 'B', AttrStrike},
		{2, 'C', AttrItalic | AttrStrike},
		{3, 'D', AttrItalic},
		{4, 'E', AttrItalic | AttrStrike},
		{5, 'F', 0},
	}
	for _, tc := range checks {
		got := snap.Cells[tc.col]
		if got.Rune != tc.wantRune || got.Attrs != tc.wantAttrs {
			t.Errorf("cell[%d] = (%q, attrs=%#x), want (%q, attrs=%#x)",
				tc.col, got.Rune, got.Attrs, tc.wantRune, tc.wantAttrs)
		}
	}
}
