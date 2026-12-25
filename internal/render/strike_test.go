package render

import (
	"bytes"
	"strings"
	"testing"

	"bright/internal/vt"
)

func TestWriteSGRAttrStrikeEmissionAndRoundTrip(t *testing.T) {
	scr := NewScreen(20, 3)
	pal := DefaultPalette()
	scr.BeginFrame(pal.Bg)
	scr.DrawText(0, 0, 10, "plain", pal.Text, pal.Bg, 0)
	scr.DrawText(0, 1, 10, "done", pal.Muted, pal.Bg, vt.AttrItalic|vt.AttrStrike)
	scr.DrawText(0, 2, 10, "strike", pal.Muted, pal.Bg, vt.AttrStrike)

	var out bytes.Buffer
	if _, _, err := scr.Flush(&out); err != nil {
		t.Fatalf("flush: %v", err)
	}
	ansi := out.String()
	if !strings.Contains(ansi, "\x1b[0;3;9;") {
		t.Fatalf("expected SGR ;3;9 sequence for italic+strikethrough, got %q", ansi)
	}
	if !strings.Contains(ansi, "\x1b[0;9;") {
		t.Fatalf("expected SGR ;9 sequence for strikethrough, got %q", ansi)
	}

	// Verify full round-trip through vt.Terminal preserves AttrItalic|AttrStrike.
	term := vt.New(20, 3)
	_, _ = term.Write(out.Bytes())
	snap := term.Snapshot(nil)

	plainCell := snap.Cells[0*20+0]
	if plainCell.Rune != 'p' || plainCell.Attrs != 0 {
		t.Fatalf("plain cell = %+v, want rune 'p' attrs 0", plainCell)
	}
	doneCell := snap.Cells[1*20+0]
	if doneCell.Rune != 'd' || doneCell.Attrs != vt.AttrItalic|vt.AttrStrike {
		t.Fatalf("done cell = %+v, want rune 'd' attrs Italic|Strike", doneCell)
	}
	strikeCell := snap.Cells[2*20+0]
	if strikeCell.Rune != 's' || strikeCell.Attrs != vt.AttrStrike {
		t.Fatalf("strike cell = %+v, want rune 's' attrs Strike", strikeCell)
	}
}
