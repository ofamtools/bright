// Package splash renders the animated wind-swayed colored ASCII Mabuchii chōchin lantern
// shown briefly on interactive terminal startup.
package splash

import (
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// FrameCount is the number of frames in one wind-sway cycle.
	FrameCount = 6
	// FrameInterval is the pacing between animation frames.
	FrameInterval = 130 * time.Millisecond
)

type swayPose struct {
	topDx  int
	bodyDx int
	tailDx int
	cord   string
	tail1  string
	tail2  string
	core   rune
	bright bool
}

var poses = [FrameCount]swayPose{
	{topDx: 0, bodyDx: 0, tailDx: 0, cord: "│", tail1: "│", tail2: "╵", core: '✦', bright: true},
	{topDx: 0, bodyDx: 1, tailDx: 2, cord: "╲", tail1: "╲", tail2: "╲", core: '✧', bright: false},
	{topDx: 1, bodyDx: 2, tailDx: 3, cord: "╲", tail1: "╲", tail2: "╵", core: '✦', bright: true},
	{topDx: 0, bodyDx: 1, tailDx: 0, cord: "│", tail1: "╱", tail2: "╵", core: '✶', bright: true},
	{topDx: 0, bodyDx: -1, tailDx: -2, cord: "╱", tail1: "╱", tail2: "╱", core: '✧', bright: false},
	{topDx: 0, bodyDx: 0, tailDx: -1, cord: "│", tail1: "│", tail2: "╵", core: '✦', bright: true},
}

type particle struct {
	dx, dy int
	ch     rune
	warm   bool
}

var windParticles = [FrameCount][]particle{
	{{-13, 3, '~', false}, {-12, 3, '~', false}, {11, 2, '·', true}, {13, 6, '✧', true}, {-10, 8, '˙', true}, {15, 9, '~', false}},
	{{-10, 3, '~', false}, {-9, 3, '~', false}, {12, 2, '✧', true}, {15, 6, '·', true}, {-8, 8, '·', true}, {17, 9, '~', false}},
	{{-7, 3, '~', false}, {-6, 3, '～', false}, {14, 2, '·', true}, {17, 6, '˙', true}, {-5, 8, '✧', true}, {-15, 5, '·', false}},
	{{-14, 6, '~', false}, {-13, 6, '~', false}, {10, 3, '✦', true}, {13, 7, '·', true}, {-9, 4, '˙', true}, {14, 10, '~', false}},
	{{-11, 6, '~', false}, {-10, 6, '~', false}, {11, 4, '·', true}, {14, 7, '✧', true}, {-7, 4, '·', true}, {16, 10, '~', false}},
	{{-15, 4, '~', false}, {-14, 4, '~', false}, {10, 2, '˙', true}, {12, 5, '✧', true}, {-11, 7, '·', true}, {13, 8, '·', false}},
}

type seg struct {
	text  string
	fg    vt.Color
	attrs vt.Attr
}

// Draw paints one centered frame of the swaying colored ASCII lantern splash into area.
// progress is in [0, 1] and drives the subtle bottom glow indicator.
func Draw(scr *render.Screen, area render.Rect, pal render.Palette, frame int, progress float64) {
	if scr == nil || area.W <= 0 || area.H <= 0 {
		return
	}
	scr.FillRect(area, ' ', pal.Text, pal.Bg, 0)
	if area.W < 20 || area.H < 7 {
		drawMinimal(scr, area, pal)
		return
	}
	p := poses[((frame%FrameCount)+FrameCount)%FrameCount]
	if area.H < 18 || area.W < 34 {
		drawCompact(scr, area, pal, p)
		return
	}

	cx := area.X + area.W/2
	const artH = 16
	topY := area.Y + max(0, (area.H-artH)/2)

	wood := pal.Muted
	lacquer := pal.Crimson
	rib := pal.Orange
	glow := pal.Amber
	core := pal.Gold
	if p.bright {
		glow = pal.Gold
		core = pal.Text
	}

	// Ambient drifting wind wisps & warm floating embers.
	for _, pt := range windParticles[((frame%FrameCount)+FrameCount)%FrameCount] {
		px, py := cx+pt.dx, topY+pt.dy
		if px >= area.X && px < area.X+area.W && py >= area.Y && py < area.Y+area.H {
			fg := pal.TextDim
			if pt.warm {
				fg = pal.Gold
				if !p.bright {
					fg = pal.Amber
				}
			}
			putRune(scr, px, py, pt.ch, fg, pal.Bg, 0)
		}
	}

	// Eaves bar and hanging cord.
	drawSegs(scr, area, cx-7, topY, pal.Bg,
		seg{"───────", wood, 0},
		seg{"╤", pal.Gold, vt.AttrBold},
		seg{"───────", wood, 0},
	)
	drawSegs(scr, area, cx+p.topDx, topY+1, pal.Bg, seg{p.cord, pal.Amber, vt.AttrBold})

	// Upper lacquer cap.
	bx := cx - 5 + p.bodyDx
	drawSegs(scr, area, cx-4+p.topDx, topY+2, pal.Bg,
		seg{"▄", pal.Border, 0},
		seg{"███████", lacquer, vt.AttrBold},
		seg{"▄", pal.Border, 0},
	)

	// Glowing ribbed paper chōchin lantern body.
	coreStr := string(p.core)
	drawSegs(scr, area, bx, topY+3, pal.Bg,
		seg{"╭", lacquer, vt.AttrBold},
		seg{"───", rib, 0},
		seg{"┴", pal.Gold, vt.AttrBold},
		seg{"───", rib, 0},
		seg{"╮", lacquer, vt.AttrBold},
	)
	drawSegs(scr, area, bx-1, topY+4, pal.Bg,
		seg{"╱ ", lacquer, vt.AttrBold},
		seg{"═══════", glow, vt.AttrBold},
		seg{" ╲", lacquer, vt.AttrBold},
	)
	drawSegs(scr, area, bx-1, topY+5, pal.Bg,
		seg{"│ ", lacquer, vt.AttrBold},
		seg{"══ ", rib, 0},
		seg{coreStr, core, vt.AttrBold},
		seg{" ══", rib, 0},
		seg{" │", lacquer, vt.AttrBold},
	)
	drawSegs(scr, area, bx-1, topY+6, pal.Bg,
		seg{"│ ", lacquer, vt.AttrBold},
		seg{"═ ", glow, vt.AttrBold},
		seg{"灯", pal.Gold, vt.AttrBold},
		seg{" ═", glow, vt.AttrBold},
		seg{" │", lacquer, vt.AttrBold},
	)
	drawSegs(scr, area, bx-1, topY+7, pal.Bg,
		seg{"╲ ", lacquer, vt.AttrBold},
		seg{"═══════", glow, vt.AttrBold},
		seg{" ╱", lacquer, vt.AttrBold},
	)
	drawSegs(scr, area, bx, topY+8, pal.Bg,
		seg{"╰", lacquer, vt.AttrBold},
		seg{"───", rib, 0},
		seg{"┬", pal.Gold, vt.AttrBold},
		seg{"───", rib, 0},
		seg{"╯", lacquer, vt.AttrBold},
	)

	// Lower lacquer cap and wind-lagging silk tassel.
	drawSegs(scr, area, cx-4+p.bodyDx, topY+9, pal.Bg,
		seg{"▀", pal.Border, 0},
		seg{"███████", lacquer, vt.AttrBold},
		seg{"▀", pal.Border, 0},
	)
	drawSegs(scr, area, cx+p.tailDx, topY+10, pal.Bg, seg{p.tail1, pal.Rose, vt.AttrBold})
	drawSegs(scr, area, cx+p.tailDx, topY+11, pal.Bg, seg{p.tail2, pal.Gold, 0})

	// Centered brand title, subtle progress bar, and dismiss caption.
	drawCentered(scr, area, topY+13, pal.Bg,
		seg{"─ ", pal.Muted, 0},
		seg{"✦", pal.Gold, vt.AttrBold},
		seg{"  ", pal.Bg, 0},
		seg{"m a b u c h i i", pal.Gold, vt.AttrBold},
		seg{"  ", pal.Bg, 0},
		seg{"✦", pal.Gold, vt.AttrBold},
		seg{" ─", pal.Muted, 0},
	)

	barW := min(22, max(8, area.W-12))
	clamped := max(0.0, min(1.0, progress))
	lit := int(clamped*float64(barW) + 0.5)
	drawCentered(scr, area, topY+14, pal.Bg,
		seg{strings.Repeat("━", lit), pal.Amber, vt.AttrBold},
		seg{strings.Repeat("─", barW-lit), pal.Border, 0},
	)

	drawCentered(scr, area, topY+15, pal.Bg,
		seg{"press any key or click to continue", pal.TextDim, vt.AttrItalic},
	)
}

func drawCompact(scr *render.Screen, area render.Rect, pal render.Palette, p swayPose) {
	cx := area.X + area.W/2
	topY := area.Y + max(0, (area.H-7)/2)
	drawSegs(scr, area, cx+p.topDx, topY, pal.Bg, seg{p.cord, pal.Amber, vt.AttrBold})
	drawSegs(scr, area, cx-3+p.bodyDx, topY+1, pal.Bg, seg{"╭─────╮", pal.Crimson, vt.AttrBold})
	drawSegs(scr, area, cx-3+p.bodyDx, topY+2, pal.Bg,
		seg{"│ ", pal.Crimson, vt.AttrBold},
		seg{"═", pal.Amber, vt.AttrBold},
		seg{string(p.core), pal.Gold, vt.AttrBold},
		seg{"═", pal.Amber, vt.AttrBold},
		seg{" │", pal.Crimson, vt.AttrBold},
	)
	drawSegs(scr, area, cx-3+p.bodyDx, topY+3, pal.Bg, seg{"╰─────╯", pal.Crimson, vt.AttrBold})
	drawSegs(scr, area, cx+p.tailDx, topY+4, pal.Bg, seg{p.tail1, pal.Rose, vt.AttrBold})
	drawCentered(scr, area, topY+5, pal.Bg, seg{"m a b u c h i i", pal.Gold, vt.AttrBold})
	drawCentered(scr, area, topY+6, pal.Bg, seg{"press any key to continue", pal.TextDim, vt.AttrItalic})
}

func drawMinimal(scr *render.Screen, area render.Rect, pal render.Palette) {
	y := area.Y + area.H/2
	drawCentered(scr, area, y, pal.Bg, seg{"✦ mabuchii ✦", pal.Gold, vt.AttrBold})
}

func drawCentered(scr *render.Screen, area render.Rect, y int, bg vt.Color, parts ...seg) {
	w := 0
	for _, s := range parts {
		w += runewidth.StringWidth(s.text)
	}
	drawSegs(scr, area, area.X+(area.W-w)/2, y, bg, parts...)
}

func drawSegs(scr *render.Screen, area render.Rect, x, y int, bg vt.Color, parts ...seg) {
	if y < area.Y || y >= area.Y+area.H {
		return
	}
	right := area.X + area.W
	for _, part := range parts {
		for _, r := range part.text {
			rw := runewidth.RuneWidth(r)
			if rw <= 0 {
				continue
			}
			if x >= right {
				return
			}
			if x >= area.X && x+rw <= right {
				putRune(scr, x, y, r, part.fg, bg, part.attrs)
			}
			x += rw
		}
	}
}

func putRune(scr *render.Screen, x, y int, r rune, fg, bg vt.Color, attrs vt.Attr) {
	w := runewidth.RuneWidth(r)
	if w <= 0 {
		w = 1
	}
	scr.SetCell(x, y, vt.Cell{Rune: r, Width: uint8(w), FG: fg, BG: bg, Attrs: attrs})
	if w == 2 {
		scr.SetCell(x+1, y, vt.Cell{Rune: 0, Width: 0, FG: fg, BG: bg, Attrs: attrs})
	}
}
