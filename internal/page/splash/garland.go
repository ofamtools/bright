package splash

import (
	"math"

	"ofam.dev/mabuchii/internal/render"
)

var brailleBits = [4][2]rune{
	{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80},
}

// drawLanternAura paints a warm volumetric braille candlelight halo outside exclusion.
func drawLanternAura(scr *render.Screen, area, exclusion render.Rect, pal render.Palette, glowPct int) {
	padX, padY := 8, 2
	x0, x1 := max(area.X, exclusion.X-padX), min(area.X+area.W, exclusion.X+exclusion.W+padX)
	y0, y1 := max(area.Y, exclusion.Y-padY), min(area.Y+area.H, exclusion.Y+exclusion.H+padY)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	cx, cy := float64(exclusion.X)+float64(exclusion.W)*0.5, float64(exclusion.Y)+float64(exclusion.H)*0.5
	rx, ry := float64(exclusion.W)*0.5+float64(padX), float64(exclusion.H)*0.5+float64(padY)
	baseCol := render.BlendColor(pal.Amber, pal.Gold, glowPct, pal.Gold)
	pct := 34 + 14*glowPct/100
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if x >= exclusion.X && x < exclusion.X+exclusion.W && y >= exclusion.Y && y < exclusion.Y+exclusion.H {
				continue
			}
			var mask rune
			minD := 9.0
			for dy := range 4 {
				for dx := range 2 {
					d := math.Hypot((float64(x)+(float64(dx)+0.5)*0.5-cx)/rx, (float64(y)+(float64(dy)+0.5)*0.25-cy)/ry)
					if d > 1.02 {
						continue
					}
					if d < minD {
						minD = d
					}
					thresh := 7
					if d < 0.78 {
						thresh = 13
					}
					if ((x*2+dx)*41^(y*4+dy)*23)&31 < thresh+glowPct/25 {
						mask |= brailleBits[dy][dx]
					}
				}
			}
			if mask == 0 {
				continue
			}
			strength := pct
			if minD > 0.80 {
				strength = max(18, pct-16)
			}
			putRune(scr, x, y, rune(0x2800)|mask, render.BlendColor(pal.Bg, baseCol, strength, baseCol), pal.Bg, 0)
		}
	}
}
