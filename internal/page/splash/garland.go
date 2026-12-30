package splash

import (
	"math"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const garlandHeight = 4

var brailleBits = [4][2]rune{
	{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80},
}

type bulb struct {
	x, y   int
	col    vt.Color
	bright bool
	idx    int
}

// drawGarland paints an Anthropic-inspired festive Unicode braille string-light garland
// across the top of area: a draped catenary braille wire with glowing multi-color bulbs
// and soft twinkling radial braille halos.
func drawGarland(scr *render.Screen, area render.Rect, topY int, pal render.Palette, frame int) {
	margin := 2
	if area.W < 30 {
		margin = 1
	}
	gw := area.W - margin*2
	if gw < 16 || topY < area.Y || topY+garlandHeight > area.Y+area.H {
		return
	}
	startX := area.X + margin

	const swagCells, swagSub = 10, 20
	wireMask := make([]rune, gw*2)
	for px := 0; px < gw*2; px++ {
		u := float64(px%swagSub) / float64(swagSub)
		py := max(0, min(7, int(math.Round(0.8+19.2*u*(1.0-u)))))
		wireMask[(py/4)*gw+px/2] |= brailleBits[py%4][px%2]
	}

	colors := []vt.Color{pal.Crimson, pal.Gold, pal.Sky, pal.Emerald, pal.Pink, pal.Amber}
	var bulbs []bulb
	for s := 0; s*swagCells < gw; s++ {
		for _, off := range []int{3, 7} {
			lx := s*swagCells + off
			if lx < 2 || lx >= gw-2 {
				continue
			}
			idx := len(bulbs)
			bulbs = append(bulbs, bulb{x: lx, y: 2, col: colors[idx%len(colors)], bright: ((frame + idx*2) % 6) < 3, idx: idx})
			wireMask[gw+lx] |= brailleBits[2][0] | brailleBits[3][0]
		}
	}

	wireFG := render.BlendColor(pal.Bg, pal.TextDim, 68, pal.Muted)
	for cy := range 2 {
		for cx := range gw {
			if m := wireMask[cy*gw+cx]; m != 0 {
				putRune(scr, startX+cx, topY+cy, rune(0x2800)|m, wireFG, pal.Bg, 0)
			}
		}
	}

	haloMask := make([]rune, gw*garlandHeight)
	haloCol := make([]vt.Color, gw*garlandHeight)
	haloStr := make([]int, gw*garlandHeight)
	for _, b := range bulbs {
		bcx, bcy := float64(b.x*2)+0.5, float64(b.y*4)+1.5
		radX, radY, strength := 4.4, 4.3, 42
		if b.bright {
			radX, radY, strength = 5.0, 4.8, 62
		}
		for py := 5; py < garlandHeight*4; py++ {
			for px := max(0, b.x*2-5); px <= min(gw*2-1, b.x*2+6); px++ {
				cx, cy := px/2, py/4
				if cx == b.x && cy == b.y {
					continue
				}
				d := math.Hypot((float64(px)-bcx)/radX, (float64(py)-bcy)/radY)
				if d > 1.05 {
					continue
				}
				hash := (px*37 ^ py*19 ^ b.idx*13 ^ ((frame + b.idx) / 2 * 7)) & 15
				if !((d < 0.62 && hash < 10) || (d >= 0.62 && hash < 5)) {
					continue
				}
				cell := cy*gw + cx
				haloMask[cell] |= brailleBits[py%4][px%2]
				pct := strength
				if d >= 0.62 {
					pct = max(24, strength-18)
				}
				if pct > haloStr[cell] {
					haloStr[cell], haloCol[cell] = pct, b.col
				}
			}
		}
	}

	for cy := 1; cy < garlandHeight; cy++ {
		for cx := range gw {
			cell := cy*gw + cx
			m := haloMask[cell]
			if m == 0 {
				continue
			}
			if cy == 1 {
				m |= wireMask[gw+cx]
			}
			putRune(scr, startX+cx, topY+cy, rune(0x2800)|m, render.BlendColor(pal.Bg, haloCol[cell], haloStr[cell], haloCol[cell]), pal.Bg, 0)
		}
	}

	for _, b := range bulbs {
		fg, attr := b.col, vt.Attr(0)
		if b.bright {
			fg, attr = render.BlendColor(b.col, pal.Text, 18, b.col), vt.AttrBold
		}
		putRune(scr, startX+b.x, topY+b.y, '●', fg, pal.Bg, attr)
	}
}

// drawLanternAura paints a warm volumetric braille candlelight halo outside exclusion.
func drawLanternAura(scr *render.Screen, area, exclusion render.Rect, pal render.Palette, frame int, bright bool) {
	padX, padY := 8, 2
	x0, x1 := max(area.X, exclusion.X-padX), min(area.X+area.W, exclusion.X+exclusion.W+padX)
	y0, y1 := max(area.Y, exclusion.Y-padY), min(area.Y+area.H, exclusion.Y+exclusion.H+padY)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	cx, cy := float64(exclusion.X)+float64(exclusion.W)*0.5, float64(exclusion.Y)+float64(exclusion.H)*0.5
	rx, ry := float64(exclusion.W)*0.5+float64(padX), float64(exclusion.H)*0.5+float64(padY)
	baseCol, pct := pal.Amber, 34
	if bright {
		baseCol, pct = pal.Gold, 48
	}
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
					if ((x*2+dx)*41^(y*4+dy)*23^(frame/2)*11)&31 < thresh {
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
