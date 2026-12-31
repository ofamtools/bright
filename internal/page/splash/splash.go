// Package splash renders the animated Mabuchii chōchin lantern splash screen
// with an optional Kitty-graphics hero lantern icon. Layout chrome lives in view.json
// while the swaying lantern and volumetric braille aura paint onto named canvases.
package splash

import (
	"cmp"
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	FrameCount    = len(poses)             // frames in one wind-sway and twinkle cycle
	FrameInterval = 110 * time.Millisecond // pacing between animation frames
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

// The tassel leads the body into each swing.
var poses = [...]swayPose{
	{0, 0, "││", "│  │", "┃  ┃", 100}, {0, 0, "││", "│  │", "╲  ╲", 98}, {0, 1, "││", "╲  ╲", "╲  ╲", 93},
	{0, 1, "╲╲", "╲  ╲", "┃  ┃", 85}, {1, 1, "╲╲", "│  │", "┃  ┃", 75}, {1, 1, "╲╲", "│  │", "┃  ┃", 63},
	{1, 1, "╲╲", "│  │", "┃  ┃", 50}, {1, 1, "╲╲", "│  │", "╱  ╱", 37}, {1, 0, "╲╲", "╱  ╱", "╱  ╱", 25},
	{0, 0, "╲╲", "│  │", "╱  ╱", 15}, {0, 0, "││", "│  │", "┃  ┃", 7}, {0, 0, "││", "│  │", "┃  ┃", 2},
	{0, 0, "││", "│  │", "┃  ┃", 0}, {0, 0, "││", "│  │", "╱  ╱", 2}, {0, -1, "││", "╱  ╱", "╱  ╱", 7},
	{0, -1, "╱╱", "╱  ╱", "┃  ┃", 15}, {-1, -1, "╱╱", "│  │", "┃  ┃", 25}, {-1, -1, "╱╱", "│  │", "┃  ┃", 37},
	{-1, -1, "╱╱", "│  │", "┃  ┃", 50}, {-1, -1, "╱╱", "│  │", "╲  ╲", 63}, {-1, 0, "╱╱", "╲  ╲", "╲  ╲", 75},
	{0, 0, "╱╱", "│  │", "╲  ╲", 85}, {0, 0, "││", "│  │", "┃  ┃", 93}, {0, 0, "││", "│  │", "┃  ┃", 98},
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

type splashFrame struct {
	host      *declarative.Host
	fields    []value.Field
	frameIdx  int
	pose      swayPose
	useImage  bool
	topY      int
	imageSlot render.Rect
}

func (sf *splashFrame) init() {
	sf.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList,
		Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Read: func(page.Snapshot) declarative.Reading {
			return declarative.Reading{Values: func() []value.Field { return sf.fields }}
		},
		Painters: map[string]declarative.Painter{"compact_lantern": sf.paintCompactLantern, "scene": sf.paintScene},
	})
}

var framePool = sync.Pool{New: func() any { sf := &splashFrame{}; sf.init(); return sf }}

func (sf *splashFrame) paintCompactLantern(at declarative.Place) {
	scr, area, pal, p := at.Canvas.Screen, at.Rect, at.Canvas.Palette, sf.pose
	cx, left, bgInner := area.X+area.W/2, area.X+area.W/2-5+p.bodyDx, render.BlendColor(pal.Bg, pal.Amber, 40+6*p.glowPct/100, pal.Bg)
	drawSegs(scr, area, cx-1, area.Y, pal.Bg, seg{p.cord, pal.Amber, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, left, area.Y+1, pal.Bg, seg{"╭────────╮", pal.Crimson, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, left, area.Y+2, pal.Bg,
		seg{"│", pal.Crimson, pal.Bg, vt.AttrBold}, seg{" ══", pal.Amber, bgInner, vt.AttrBold},
		seg{"灯", pal.Gold, bgInner, vt.AttrBold}, seg{"══ ", pal.Amber, bgInner, vt.AttrBold}, seg{"│", pal.Crimson, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, left, area.Y+3, pal.Bg, seg{"╰────────╯", pal.Crimson, pal.Bg, vt.AttrBold})
	drawSegs(scr, area, cx-2+p.tailDx, area.Y+4, pal.Bg, seg{p.tail1, pal.Rose, pal.Bg, vt.AttrBold})
}

func (sf *splashFrame) paintScene(at declarative.Place) {
	scr, area, pal, p := at.Canvas.Screen, at.Rect, at.Canvas.Palette, sf.pose
	cx := area.X + area.W/2
	if sf.useImage {
		drawLanternAura(scr, area, sf.imageSlot, pal, p.glowPct)
		drawEmbers(scr, area, cx, sf.imageSlot.Y+1, sf.imageSlot, pal, sf.frameIdx, p.glowPct)
		scr.FillRect(sf.imageSlot, ' ', pal.Text, pal.Bg, 0)
		return
	}
	lanternBox := render.Rect{X: cx - 10 + p.bodyDx, Y: sf.topY + 2, W: 20, H: 9}
	drawLanternAura(scr, area, lanternBox, pal, p.glowPct)
	drawEmbers(scr, area, cx, sf.topY, lanternBox, pal, sf.frameIdx, p.glowPct)
	drawHeroLantern(scr, area, cx, sf.topY, pal, p)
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
func Draw(scr *render.Screen, area render.Rect, pal render.Palette, frame int, progress float64) {
	DrawWith(scr, area, pal, frame, progress, Options{Style: StyleAuto})
}

// DrawWith paints one frame of the splash screen using opts. When opts.UseImage is true
// and the terminal is large enough, it reserves a clean blank rectangle for the Kitty PNG.
func DrawWith(scr *render.Screen, area render.Rect, pal render.Palette, frame int, progress float64, opts Options) (render.Rect, bool) {
	if scr == nil || area.W <= 0 || area.H <= 0 {
		return render.Rect{}, false
	}
	sf := framePool.Get().(*splashFrame)
	defer framePool.Put(sf)
	return sf.draw(scr, area, pal, frame, progress, opts)
}

func (sf *splashFrame) draw(scr *render.Screen, area render.Rect, pal render.Palette, frame int, progress float64, opts Options) (render.Rect, bool) {
	defer func() { sf.fields = nil }()
	f := ((frame % FrameCount) + FrameCount) % FrameCount
	p := poses[f]
	sf.frameIdx, sf.pose, sf.useImage, sf.imageSlot = f, p, false, render.Rect{}
	status, clamped := cmp.Or(strings.TrimSpace(opts.Status), "press any key or click to continue"), max(0.0, min(1.0, progress))
	switch {
	case area.W < 22 || area.H < 10:
		sf.fields = []value.Field{declarative.Text("mode", "minimal")}
	case area.H < 20 || area.W < 42:
		barW := min(18, max(8, area.W-12))
		lit := int(clamped*float64(barW) + 0.5)
		sf.fields = []value.Field{
			declarative.Text("mode", "compact"), declarative.Text("status", status),
			declarative.Words("bar", declarative.Word{Text: strings.Repeat("━", lit), Tone: "amber", Bold: true, Cut: true}, declarative.Word{Text: strings.Repeat("─", barW-lit), Tone: "border", Cut: true}),
		}
	default:
		cx, footerY := area.X+area.W/2, 0
		if opts.UseImage && ParseStyle(string(opts.Style)) == StyleAuto {
			imgH := 12
			if area.H >= 24 && area.W >= 64 {
				imgH = 13
			}
			imgW, imgTop := imgH*2, area.Y+max(0, (area.H-(imgH+4))/2)
			sf.useImage, sf.imageSlot = true, render.Rect{X: cx - imgW/2 + p.bodyDx, Y: imgTop, W: imgW, H: imgH}
			footerY = imgTop + imgH + 1 - area.Y
		} else {
			sf.topY = area.Y + max(0, (area.H-18)/2)
			footerY = sf.topY + 15 - area.Y
		}
		barW, barTone := min(26, max(10, area.W-18)), "amber"
		if clamped >= 1.0 {
			barTone = "gold"
		}
		lit := int(clamped*float64(barW) + 0.5)
		sf.fields = []value.Field{
			declarative.Text("mode", "full"), {Name: "footerY", Value: value.IntOf(max(0, footerY))}, declarative.Text("status", status),
			declarative.Words("bar",
				declarative.Word{Text: strings.Repeat("━", lit), Tone: barTone, Bold: true, Cut: true},
				declarative.Word{Text: strings.Repeat("─", barW-lit), Tone: "border", Cut: true},
				declarative.Word{Text: fmt.Sprintf(" %3d%%", int(clamped*100+0.5)), Tone: "dim", Cut: true},
			),
		}
	}
	sf.host.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, nil)
	return sf.imageSlot, sf.useImage
}

// drawHeroLantern paints the 20-cell wide, 14-row tall glowing chōchin lantern.
func drawHeroLantern(scr *render.Screen, area render.Rect, cx, topY int, pal render.Palette, p swayPose) {
	lacquer, rib := pal.Crimson, pal.Orange
	capFill := render.BlendColor(pal.Bg, pal.Crimson, 72, pal.Crimson)
	glow := render.BlendColor(pal.Amber, pal.Gold, p.glowPct, pal.Gold)
	core := render.BlendColor(pal.Gold, pal.Text, p.glowPct, pal.Gold)
	bgEdge, bgMid := render.BlendColor(pal.Bg, pal.Crimson, 24, pal.Bg), render.BlendColor(pal.Bg, pal.Orange, 36, pal.Bg)
	bgInner, bgHeart := render.BlendColor(pal.Bg, pal.Amber, 48+6*p.glowPct/100, pal.Bg), render.BlendColor(pal.Bg, pal.Gold, 56+10*p.glowPct/100, pal.Bg)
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

func drawEmbers(scr *render.Screen, area render.Rect, cx, topY int, avoid render.Rect, pal render.Palette, f, glowPct int) {
	warm := render.BlendColor(pal.Amber, pal.Gold, glowPct, pal.Gold)
	for _, pt := range windParticles[f*len(windParticles)/FrameCount] {
		px, py := cx+pt.dx, topY+pt.dy
		if px < area.X || px >= area.X+area.W || py < area.Y || py >= area.Y+area.H ||
			(px >= avoid.X && px < avoid.X+avoid.W && py >= avoid.Y && py < avoid.Y+avoid.H) {
			continue
		}
		fg := pal.TextDim
		if pt.warm {
			fg = warm
		}
		putRune(scr, px, py, pt.ch, fg, pal.Bg, 0)
	}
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
	w := max(1, runewidth.RuneWidth(r))
	scr.SetCell(x, y, vt.Cell{Rune: r, Width: uint8(w), FG: fg, BG: bg, Attrs: attrs})
	if w == 2 {
		scr.SetCell(x+1, y, vt.Cell{Rune: 0, Width: 0, FG: fg, BG: bg, Attrs: attrs})
	}
}
