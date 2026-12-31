// Package splash renders the animated Mabuchii chōchin lantern splash screen
// with an optional Kitty-graphics hero lantern icon.
package splash

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// FrameCount is the number of frames in one wind-sway and twinkle cycle.
	FrameCount = len(poses)
	// FrameInterval is the pacing between animation frames.
	FrameInterval = 110 * time.Millisecond
)

// Style selects the visual preset for the startup splash screen (`ui.splash_style`).
type Style string

const (
	StyleAuto    Style = "auto"
	StyleArt     Style = "art"
	StyleClassic Style = "classic"
)

// Options configures optional visual layers for DrawWith.
type Options struct {
	Style    Style
	UseImage bool   // when true and Style is auto, reserves a blank centered slot for the Kitty PNG
	Status   string // optional hydration status line shown below the progress bar
}

type swayPose struct {
	bodyDx, tailDx     int
	cord, tail1, tail2 string
	glowPct            int
}

// The tassel leads the body into each swing. Stagger the changes by a
// cell and ease the light through both turnarounds and the loop seam.
var poses = [...]swayPose{
	{0, 0, "││", "│  │", "┃  ┃", 100},
	{0, 0, "││", "│  │", "╲  ╲", 98},
	{0, 1, "││", "╲  ╲", "╲  ╲", 93},
	{0, 1, "╲╲", "╲  ╲", "┃  ┃", 85},
	{1, 1, "╲╲", "│  │", "┃  ┃", 75},
	{1, 1, "╲╲", "│  │", "┃  ┃", 63},
	{1, 1, "╲╲", "│  │", "┃  ┃", 50},
	{1, 1, "╲╲", "│  │", "╱  ╱", 37},
	{1, 0, "╲╲", "╱  ╱", "╱  ╱", 25},
	{0, 0, "╲╲", "│  │", "╱  ╱", 15},
	{0, 0, "││", "│  │", "┃  ┃", 7},
	{0, 0, "││", "│  │", "┃  ┃", 2},
	{0, 0, "││", "│  │", "┃  ┃", 0},
	{0, 0, "││", "│  │", "╱  ╱", 2},
	{0, -1, "││", "╱  ╱", "╱  ╱", 7},
	{0, -1, "╱╱", "╱  ╱", "┃  ┃", 15},
	{-1, -1, "╱╱", "│  │", "┃  ┃", 25},
	{-1, -1, "╱╱", "│  │", "┃  ┃", 37},
	{-1, -1, "╱╱", "│  │", "┃  ┃", 50},
	{-1, -1, "╱╱", "│  │", "╲  ╲", 63},
	{-1, 0, "╱╱", "╲  ╲", "╲  ╲", 75},
	{0, 0, "╱╱", "│  │", "╲  ╲", 85},
	{0, 0, "││", "│  │", "┃  ┃", 93},
	{0, 0, "││", "│  │", "┃  ┃", 98},
}

type particle struct {
	dx, dy int
	ch     rune
	warm   bool
}

var windParticles = [...][]particle{
	{{-16, 3, '·', true}, {-14, 7, '✧', true}, {15, 2, '✦', true}, {17, 6, '·', true}, {-17, 10, '~', false}, {16, 11, '˙', true}},
	{{-15, 2, '✧', true}, {-13, 6, '·', true}, {16, 3, '·', true}, {18, 7, '✧', true}, {-15, 10, '~', false}, {17, 10, '·', true}},
	{{-14, 2, '·', true}, {-15, 8, '˙', true}, {17, 4, '✧', true}, {15, 8, '✦', true}, {-18, 5, '~', false}, {18, 11, '~', false}},
	{{-16, 4, '✦', true}, {-14, 9, '·', true}, {15, 3, '˙', true}, {17, 9, '·', true}, {-16, 11, '~', false}, {16, 5, '✧', true}},
	{{-17, 3, '·', true}, {-13, 5, '✧', true}, {16, 2, '✦', true}, {18, 8, '˙', true}, {-15, 9, '·', true}, {17, 11, '~', false}},
	{{-15, 4, '✧', true}, {-16, 7, '·', true}, {15, 5, '·', true}, {16, 10, '✧', true}, {-17, 11, '˙', true}, {18, 3, '·', true}},
	{{-16, 5, '·', true}, {-14, 3, '✦', true}, {17, 4, '✧', true}, {15, 9, '·', true}, {-15, 8, '~', false}, {16, 11, '˙', true}},
	{{-18, 4, '~', false}, {-15, 6, '✧', true}, {16, 3, '·', true}, {18, 7, '✦', true}, {-16, 10, '·', true}, {15, 10, '✧', true}},
	{{-15, 3, '˙', true}, {-17, 8, '·', true}, {15, 2, '✧', true}, {17, 6, '·', true}, {-14, 11, '✧', true}, {18, 9, '~', false}},
	{{-16, 2, '✧', true}, {-14, 7, '✦', true}, {16, 5, '˙', true}, {18, 8, '·', true}, {-17, 9, '~', false}, {16, 11, '·', true}},
	{{-15, 4, '·', true}, {-16, 6, '˙', true}, {15, 3, '✦', true}, {17, 9, '✧', true}, {-14, 10, '·', true}, {17, 4, '·', true}},
	{{-17, 5, '✧', true}, {-13, 3, '·', true}, {16, 4, '·', true}, {15, 8, '˙', true}, {-16, 11, '✦', true}, {18, 10, '~', false}},
}

type seg struct {
	text  string
	fg    vt.Color
	bg    vt.Color
	attrs vt.Attr
}

// ParseStyle normalizes a ui.splash_style setting string into a Style value.
func ParseStyle(raw string) Style {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(StyleArt):
		return StyleArt
	case string(StyleClassic):
		return StyleClassic
	default:
		return StyleAuto
	}
}

// Draw paints one centered frame of the Mabuchii lantern splash into area.
// progress is in [0, 1] and drives the subtle bottom glow indicator.
func Draw(scr *render.Screen, area render.Rect, pal render.Palette, frame int, progress float64) {
	DrawWith(scr, area, pal, frame, progress, Options{Style: StyleAuto})
}

// DrawWith paints one frame of the splash screen using opts. When opts.UseImage is true
// and the terminal is large enough, it reserves a clean blank rectangle for the custom
// Kitty-graphics lantern PNG and returns (slot, true).
func DrawWith(scr *render.Screen, area render.Rect, pal render.Palette, frame int, progress float64, opts Options) (render.Rect, bool) {
	if scr == nil || area.W <= 0 || area.H <= 0 {
		return render.Rect{}, false
	}
	scr.FillRect(area, ' ', pal.Text, pal.Bg, 0)
	if area.W < 22 || area.H < 10 {
		drawCentered(scr, area, area.Y+area.H/2, pal.Bg, seg{"✦ mabuchii ✦", pal.Gold, pal.Bg, vt.AttrBold})
		return render.Rect{}, false
	}
	f := ((frame % FrameCount) + FrameCount) % FrameCount
	p := poses[f]
	style := ParseStyle(string(opts.Style))
	if area.H < 20 || area.W < 42 {
		drawCompact(scr, area, pal, p, progress, opts.Status)
		return render.Rect{}, false
	}

	cx := area.X + area.W/2
	if opts.UseImage && style == StyleAuto {
		imgH := 12
		if area.H >= 24 && area.W >= 64 {
			imgH = 13
		}
		imgW := imgH * 2
		imgTop := area.Y + max(0, (area.H-(imgH+4))/2)
		slot := render.Rect{X: cx - imgW/2 + p.bodyDx, Y: imgTop, W: imgW, H: imgH}
		drawLanternAura(scr, area, slot, pal, p.glowPct)
		drawEmbers(scr, area, cx, imgTop+1, slot, pal, f, p.glowPct)
		scr.FillRect(slot, ' ', pal.Text, pal.Bg, 0)
		drawBrandFooter(scr, area, imgTop+imgH+1, pal, progress, opts.Status)
		return slot, true
	}

	topY := area.Y + max(0, (area.H-18)/2)
	lanternBox := render.Rect{X: cx - 10 + p.bodyDx, Y: topY + 2, W: 20, H: 9}
	drawLanternAura(scr, area, lanternBox, pal, p.glowPct)
	drawEmbers(scr, area, cx, topY, lanternBox, pal, f, p.glowPct)
	drawHeroLantern(scr, area, cx, topY, pal, p)
	drawBrandFooter(scr, area, topY+15, pal, progress, opts.Status)
	return render.Rect{}, false
}

// drawHeroLantern paints the 20-cell wide, 14-row tall glowing chōchin lantern.
// Every single row has an even display width centered on [cx-1, cx] so the
// double-width `灯` crest sits at dead center with zero right-side drift.
func drawHeroLantern(scr *render.Screen, area render.Rect, cx, topY int, pal render.Palette, p swayPose) {
	lacquer, rib := pal.Crimson, pal.Orange
	capFill := render.BlendColor(pal.Bg, pal.Crimson, 72, pal.Crimson)
	glow := render.BlendColor(pal.Amber, pal.Gold, p.glowPct, pal.Gold)
	core := render.BlendColor(pal.Gold, pal.Text, p.glowPct, pal.Gold)
	innerPct, heartPct := 48+6*p.glowPct/100, 56+10*p.glowPct/100
	bgEdge := render.BlendColor(pal.Bg, pal.Crimson, 24, pal.Bg)
	bgMid := render.BlendColor(pal.Bg, pal.Orange, 36, pal.Bg)
	bgInner := render.BlendColor(pal.Bg, pal.Amber, innerPct, pal.Bg)
	bgHeart := render.BlendColor(pal.Bg, pal.Gold, heartPct, pal.Bg)

	row := func(x, dy int, parts ...seg) { drawSegs(scr, area, x, topY+dy, pal.Bg, parts...) }
	left, tx := cx-10+p.bodyDx, cx-2+p.tailDx

	row(cx-10, 0, seg{"━━━", pal.Border, pal.Bg, 0}, seg{"═══", pal.Muted, pal.Bg, 0}, seg{"───", pal.Amber, pal.Bg, 0},
		seg{"╤╤", pal.Gold, pal.Bg, vt.AttrBold}, seg{"───", pal.Amber, pal.Bg, 0}, seg{"═══", pal.Muted, pal.Bg, 0}, seg{"━━━", pal.Border, pal.Bg, 0})
	row(cx-1, 1, seg{p.cord, pal.Amber, pal.Bg, vt.AttrBold})
	row(left+4, 2, seg{"▄", pal.Border, pal.Bg, 0}, seg{"██████████", capFill, pal.Bg, vt.AttrBold}, seg{"▄", pal.Border, pal.Bg, 0})
	row(left+3, 3, seg{"╭", lacquer, pal.Bg, vt.AttrBold}, seg{"──", rib, bgEdge, 0}, seg{"════════", pal.Gold, bgMid, vt.AttrBold}, seg{"──", rib, bgEdge, 0}, seg{"╮", lacquer, pal.Bg, vt.AttrBold})
	row(left+1, 4, seg{"╱", lacquer, pal.Bg, vt.AttrBold}, seg{" ", lacquer, bgEdge, 0}, seg{"───", rib, bgMid, 0},
		seg{"════════", glow, bgInner, vt.AttrBold}, seg{"───", rib, bgMid, 0}, seg{" ", lacquer, bgEdge, 0}, seg{"╲", lacquer, pal.Bg, vt.AttrBold})
	row(left, 5, seg{"│", lacquer, pal.Bg, vt.AttrBold}, seg{" ", lacquer, bgEdge, 0}, seg{"───", rib, bgMid, 0}, seg{"═══", glow, bgInner, vt.AttrBold},
		seg{" ", glow, bgHeart, 0}, seg{"◢◣", core, bgHeart, vt.AttrBold}, seg{" ", glow, bgHeart, 0},
		seg{"═══", glow, bgInner, vt.AttrBold}, seg{"───", rib, bgMid, 0}, seg{" ", lacquer, bgEdge, 0}, seg{"│", lacquer, pal.Bg, vt.AttrBold})
	row(left, 6, seg{"│", lacquer, pal.Bg, vt.AttrBold}, seg{" ", lacquer, bgEdge, 0}, seg{"──", rib, bgMid, 0}, seg{"════", glow, bgInner, vt.AttrBold},
		seg{" ", glow, bgHeart, 0}, seg{"灯", core, bgHeart, vt.AttrBold}, seg{" ", glow, bgHeart, 0},
		seg{"════", glow, bgInner, vt.AttrBold}, seg{"──", rib, bgMid, 0}, seg{" ", lacquer, bgEdge, 0}, seg{"│", lacquer, pal.Bg, vt.AttrBold})
	row(left, 7, seg{"│", lacquer, pal.Bg, vt.AttrBold}, seg{" ", lacquer, bgEdge, 0}, seg{"───", rib, bgMid, 0},
		seg{"══════════", glow, bgInner, vt.AttrBold}, seg{"───", rib, bgMid, 0}, seg{" ", lacquer, bgEdge, 0}, seg{"│", lacquer, pal.Bg, vt.AttrBold})
	row(left+1, 8, seg{"╲", lacquer, pal.Bg, vt.AttrBold}, seg{" ", lacquer, bgEdge, 0}, seg{"───", rib, bgMid, 0},
		seg{"════════", glow, bgInner, vt.AttrBold}, seg{"───", rib, bgMid, 0}, seg{" ", lacquer, bgEdge, 0}, seg{"╱", lacquer, pal.Bg, vt.AttrBold})
	row(left+3, 9, seg{"╰", lacquer, pal.Bg, vt.AttrBold}, seg{"──", rib, bgEdge, 0}, seg{"════════", pal.Gold, bgMid, vt.AttrBold}, seg{"──", rib, bgEdge, 0}, seg{"╯", lacquer, pal.Bg, vt.AttrBold})
	row(left+4, 10, seg{"▀", pal.Border, pal.Bg, 0}, seg{"██████████", capFill, pal.Bg, vt.AttrBold}, seg{"▀", pal.Border, pal.Bg, 0})
	row(tx, 11, seg{p.tail1, pal.Crimson, pal.Bg, vt.AttrBold})
	row(tx, 12, seg{"●  ●", pal.Gold, pal.Bg, vt.AttrBold})
	row(tx, 13, seg{p.tail2, pal.Rose, pal.Bg, 0})
}

func drawEmbers(scr *render.Screen, area render.Rect, cx, topY int, avoid render.Rect, pal render.Palette, f int, glowPct int) {
	warm := render.BlendColor(pal.Amber, pal.Gold, glowPct, pal.Gold)
	for _, pt := range windParticles[f*len(windParticles)/FrameCount] {
		px, py := cx+pt.dx, topY+pt.dy
		if px < area.X || px >= area.X+area.W || py < area.Y || py >= area.Y+area.H {
			continue
		}
		if px >= avoid.X && px < avoid.X+avoid.W && py >= avoid.Y && py < avoid.Y+avoid.H {
			continue
		}
		fg := pal.TextDim
		if pt.warm {
			fg = warm
		}
		putRune(scr, px, py, pt.ch, fg, pal.Bg, 0)
	}
}

func drawBrandFooter(scr *render.Screen, area render.Rect, y int, pal render.Palette, progress float64, status string) {
	drawCentered(scr, area, y, pal.Bg,
		seg{"─ ", pal.Muted, pal.Bg, 0}, seg{"✦", pal.Gold, pal.Bg, vt.AttrBold}, seg{"  ", pal.Bg, pal.Bg, 0},
		seg{"m a b u c h i i", pal.Gold, pal.Bg, vt.AttrBold},
		seg{"  ", pal.Bg, pal.Bg, 0}, seg{"✦", pal.Gold, pal.Bg, vt.AttrBold}, seg{" ─", pal.Muted, pal.Bg, 0},
	)
	clamped := max(0.0, min(1.0, progress))
	barW := min(26, max(10, area.W-18))
	lit := int(clamped*float64(barW) + 0.5)
	barCol := pal.Amber
	if clamped >= 1.0 {
		barCol = pal.Gold
	}
	pct := fmt.Sprintf(" %3d%%", int(clamped*100+0.5))
	drawCentered(scr, area, y+1, pal.Bg,
		seg{strings.Repeat("━", lit), barCol, pal.Bg, vt.AttrBold},
		seg{strings.Repeat("─", barW-lit), pal.Border, pal.Bg, 0},
		seg{pct, pal.TextDim, pal.Bg, 0},
	)
	if strings.TrimSpace(status) == "" {
		status = "press any key or click to continue"
	}
	drawCentered(scr, area, y+2, pal.Bg, seg{status, pal.TextDim, pal.Bg, vt.AttrItalic})
}

func drawCompact(scr *render.Screen, area render.Rect, pal render.Palette, p swayPose, progress float64, status string) {
	cx := area.X + area.W/2
	topY := area.Y + max(0, (area.H-9)/2)
	bgInner := render.BlendColor(pal.Bg, pal.Amber, 40+6*p.glowPct/100, pal.Bg)
	left := cx - 5 + p.bodyDx
	drawSegs(scr, area, cx-1, topY, pal.Bg, seg{p.cord, pal.Amber, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, left, topY+1, pal.Bg, seg{"╭────────╮", pal.Crimson, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, left, topY+2, pal.Bg,
		seg{"│", pal.Crimson, pal.Bg, vt.AttrBold}, seg{" ══", pal.Amber, bgInner, vt.AttrBold},
		seg{"灯", pal.Gold, bgInner, vt.AttrBold}, seg{"══ ", pal.Amber, bgInner, vt.AttrBold}, seg{"│", pal.Crimson, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, left, topY+3, pal.Bg, seg{"╰────────╯", pal.Crimson, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, cx-2+p.tailDx, topY+4, pal.Bg, seg{p.tail1, pal.Rose, pal.Bg, vt.AttrBold})
	drawCentered(scr, area, topY+6, pal.Bg, seg{"m a b u c h i i", pal.Gold, pal.Bg, vt.AttrBold})
	clamped := max(0.0, min(1.0, progress))
	barW := min(18, max(8, area.W-12))
	lit := int(clamped*float64(barW) + 0.5)
	drawCentered(scr, area, topY+7, pal.Bg,
		seg{strings.Repeat("━", lit), pal.Amber, pal.Bg, vt.AttrBold},
		seg{strings.Repeat("─", barW-lit), pal.Border, pal.Bg, 0},
	)
	if strings.TrimSpace(status) == "" {
		status = "press any key or click to continue"
	}
	drawCentered(scr, area, topY+8, pal.Bg, seg{status, pal.TextDim, pal.Bg, vt.AttrItalic})
}

func drawCentered(scr *render.Screen, area render.Rect, y int, fallbackBG vt.Color, parts ...seg) {
	w := 0
	for _, s := range parts {
		w += runewidth.StringWidth(s.text)
	}
	drawSegs(scr, area, area.X+(area.W-w)/2, y, fallbackBG, parts...)
}

func drawSegs(scr *render.Screen, area render.Rect, x, y int, fallbackBG vt.Color, parts ...seg) {
	if y < area.Y || y >= area.Y+area.H {
		return
	}
	right := area.X + area.W
	for _, part := range parts {
		bg := part.bg
		if bg.IsDefault() {
			bg = fallbackBG
		}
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
