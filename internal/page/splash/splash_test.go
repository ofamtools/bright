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
		for y := 0; y < 3; y++ {
			for x := 0; x < 80; x++ {
				if scr.CellAt(x, y).Rune == '●' {
					t.Fatalf("frame %d drew unexpected garland bulb at (%d,%d):\n%s", frame, x, y, out)
				}
			}
		}
		hasBraille := false
		for _, r := range out {
			if r >= 0x2800 && r <= 0x28ff {
				hasBraille = true
				break
			}
		}
		if !strings.Contains(out, "%") {
			t.Fatalf("frame %d missing hydration progress bar percentage:\n%s", frame, out)
		}
		if !hasBraille {
			t.Fatalf("frame %d missing braille lantern aura:\n%s", frame, out)
		}
		// Count the lantern itself, excluding the progress bar and status.
		seen[renderString(scr, 80, 17)] = true
	}
	if len(seen) < 4 {
		t.Fatalf("expected distinct animation frames, got only %d unique frames", len(seen))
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

func TestHeroLanternExactHorizontalSymmetry(t *testing.T) {
	// Render only the centered hero lantern at rest (frame 0) and verify that every
	// single row's left and right silhouette boundaries are exact mirrors around cx.
	pal := render.DefaultPalette()
	scr := render.NewScreen(80, 30)
	area := render.Rect{W: 80, H: 30}
	cx, topY := 40, 5
	drawHeroLantern(scr, area, cx, topY, pal, poses[0])

	for row := 0; row < 14; row++ {
		y := topY + row
		left, right := -1, -1
		for x := 0; x < 80; x++ {
			c := scr.CellAt(x, y)
			if c.Rune != 0 && c.Rune != ' ' {
				if left == -1 {
					left = x
				}
				end := x + max(1, int(c.Width)) - 1
				if end > right {
					right = end
				}
			}
		}
		if left == -1 {
			t.Fatalf("hero lantern row %d is unexpectedly empty", row)
		}
		leftDist := cx - left
		rightDist := right - (cx - 1)
		if leftDist != rightDist {
			t.Fatalf("hero lantern row %d misaligned: left=%d (dist %d) right=%d (dist %d)", row, left, leftDist, right, rightDist)
		}
	}
}

func TestDrawWithStyleClassicAndImageSlot(t *testing.T) {
	pal := render.DefaultPalette()

	// StyleClassic omits the top braille string-light garland.
	scr := render.NewScreen(80, 26)
	_, wantsImg := DrawWith(scr, render.Rect{W: 80, H: 26}, pal, 0, 0.5, Options{Style: StyleClassic, UseImage: true})
	if wantsImg {
		t.Fatal("StyleClassic should not request Kitty image slot")
	}
	for y := 0; y < 3; y++ {
		for x := 0; x < 80; x++ {
			if r := scr.CellAt(x, y).Rune; r == '●' {
				t.Fatalf("StyleClassic drew unexpected garland bulb at (%d,%d)", x, y)
			}
		}
	}

	// StyleAuto + UseImage reserves a completely blank centered slot for the PNG.
	scr2 := render.NewScreen(100, 32)
	slot, ok := DrawWith(scr2, render.Rect{W: 100, H: 32}, pal, 0, 0.5, Options{Style: StyleAuto, UseImage: true})
	if !ok || slot.W < 20 || slot.H < 10 {
		t.Fatalf("expected valid image slot, got ok=%v slot=%+v", ok, slot)
	}
	for y := slot.Y; y < slot.Y+slot.H; y++ {
		for x := slot.X; x < slot.X+slot.W; x++ {
			if r := scr2.CellAt(x, y).Rune; r != 0 && r != ' ' {
				t.Fatalf("image slot cell (%d,%d) is not blank: %q", x, y, r)
			}
		}
	}
}
