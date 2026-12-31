package commitlist

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

func screenText(scr *render.Screen) string {
	w, h := scr.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestCommitListHeadsAndRows(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	pal := render.DefaultPalette()
	scr := render.NewScreen(140, 4)
	scr.BeginFrame(pal.Bg)

	cols := Columns(3, 134)
	Heads(Pen{Screen: scr, Palette: pal, BG: pal.Bg, Y: 0}, cols)
	Draw(Pen{Screen: scr, Palette: pal, BG: pal.FocusBg, Y: 1, Selected: true}, cols, domain.Commit{
		Hash: "abcdef123456", Subject: "migrate view to declarative json",
		Names: []string{"main"}, Author: "alice", OnlyHere: true, New: true, At: now.Add(-2 * time.Hour),
	}, now)
	Draw(Pen{Screen: scr, Palette: pal, BG: pal.Bg, Y: 2}, cols, domain.Commit{
		Hash: "1234567890ab", Subject: "merge feature branch",
		Author: "bob", Merge: true, At: now.Add(-30 * time.Minute),
	}, now)

	out := screenText(scr)
	for _, want := range []string{"COMMIT", "MESSAGE", "ON IT", "AUTHOR", "KIND", "AGE", "●", "abcdef1", "migrate view to declarative json", "main", "alice", "only here", "2h", "1234567", "merge", "30m"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
