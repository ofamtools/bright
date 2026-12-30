package splash

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/render"
)

func renderString(scr *render.Screen, w, h int) string {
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

func TestDrawLanternSplashFramesAndCompactSizes(t *testing.T) {
	pal := render.DefaultPalette()
	seen := map[string]bool{}
	for frame := range FrameCount {
		scr := render.NewScreen(80, 24)
		Draw(scr, render.Rect{W: 80, H: 24}, pal, frame, float64(frame)/float64(FrameCount))
		out := renderString(scr, 80, 24)
		if !strings.Contains(out, "m a b u c h i i") {
			t.Fatalf("frame %d missing title:\n%s", frame, out)
		}
		if !strings.Contains(out, "灯") {
			t.Fatalf("frame %d missing lantern emblem:\n%s", frame, out)
		}
		seen[out] = true
	}
	if len(seen) < 4 {
		t.Fatalf("expected distinct wind-sway frames, got only %d unique frames", len(seen))
	}

	// Compact and minimal terminal sizes must render cleanly without panicking.
	for _, sz := range [][2]int{{32, 12}, {24, 9}, {18, 5}} {
		scr := render.NewScreen(sz[0], sz[1])
		Draw(scr, render.Rect{W: sz[0], H: sz[1]}, pal, 2, 0.5)
		out := renderString(scr, sz[0], sz[1])
		if !strings.Contains(out, "mabuchii") && !strings.Contains(out, "m a b u c h i i") {
			t.Errorf("size %dx%d missing brand title:\n%s", sz[0], sz[1], out)
		}
	}
}
