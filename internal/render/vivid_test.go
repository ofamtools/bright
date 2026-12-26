package render

import (
	"testing"

	"bright/internal/vt"
)

func TestALoopOfColorsStaysVividAndHasNoSeam(t *testing.T) {
	pal := DefaultPalette()
	colors := []vt.Color{pal.Amber, pal.Rose, pal.Violet, pal.Cyan, pal.Emerald}
	const steps = 1000
	loop := NewLoop(colors, 1, 0)
	last := loop.at(1 - 1.0/steps)
	for i := range steps {
		c := loop.at(float64(i) / steps)
		r, g, b := c.Components()
		pr, pg, pb := last.Components()
		if far := max(diff(r, pr), diff(g, pg), diff(b, pb)); far > 9 {
			t.Errorf("a jump of %d at %d of %d", far, i, steps)
		}
		if toneOf(c).strong < 0.11 {
			t.Errorf("the colour at %d of %d is grey: %v", i, steps, toneOf(c))
		}
		last = c
	}
	for i, c := range colors {
		if got := loop.at(float64(i) / float64(len(colors))); diffColor(got, c) > 1 {
			t.Errorf("colour %d is not in the loop", i)
		}
	}
}

func diff(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }

func diffColor(a, b vt.Color) int {
	r, g, bl := a.Components()
	x, y, z := b.Components()
	return max(diff(r, x), diff(g, y), diff(bl, z))
}
