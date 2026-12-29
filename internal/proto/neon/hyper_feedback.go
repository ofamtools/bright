package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type hyperFeedback struct {
	barRecipe  int // 0=simple, 1=gradient, 2=thin, 3=braille, 4=minimal
	paused     bool
	sensorDown bool
	staleSec   int
	tokSeries  []int
	latSeries  []int
	stages     [3]float64
	lastTick   time.Time
}

func newHyperFeedback() proto.Component {
	return &hyperFeedback{
		barRecipe: 1,
		tokSeries: []int{52, 64, 78, 86, 94, 112, 128, 144, 136, 152, 148, 160, 155, 168, 162, 170, 166, 158},
		latSeries: []int{280, 260, 270, 240, 235, 250, 225, 220, 215, 230, 210, 205, 200, 195, 208, 190, 188, 185},
		stages:    [3]float64{0.92, 0.57, 0.34},
	}
}

func (f *hyperFeedback) Title() string { return "Braille & Block Telemetry" }
func (f *hyperFeedback) Blurb() string {
	return "Accessible braille/block sparklines, five progress-bar recipes, freshness clock, and n/a vs zero."
}
func (f *hyperFeedback) Kind() proto.Kind { return proto.KindFeedback }

func (f *hyperFeedback) recipeName() string {
	names := []string{"simple", "gradient", "thin", "braille", "minimal"}
	return names[f.barRecipe%len(names)]
}

func (f *hyperFeedback) Hints() []proto.Hint {
	state := "pause"
	if f.paused {
		state = "resume"
	}
	return []proto.Hint{
		{Key: "b", Label: "bar:" + f.recipeName()},
		{Key: "space", Label: state},
		{Key: "d", Label: "toggle n/a sensor"},
	}
}

func (f *hyperFeedback) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if f.sensorDown {
			f.sensorDown = false
			return true
		}
		return false
	case "b", "enter":
		f.barRecipe = (f.barRecipe + 1) % 5
		return true
	case "space":
		f.paused = !f.paused
		if !f.paused {
			f.staleSec = 0
		}
		return true
	case "d":
		f.sensorDown = !f.sensorDown
		return true
	}
	return false
}

func (f *hyperFeedback) Tick(now time.Time) bool {
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 280*time.Millisecond {
		return false
	}
	f.lastTick = now
	if f.paused {
		f.staleSec++
		return true
	}
	last := f.tokSeries[len(f.tokSeries)-1]
	next := last + 7
	if next > 178 {
		next = 96
	}
	f.tokSeries = append(f.tokSeries[1:], next)
	lastL := f.latSeries[len(f.latSeries)-1]
	nextL := lastL - 6
	if nextL < 160 {
		nextL = 275
	}
	f.latSeries = append(f.latSeries[1:], nextL)
	for i := range f.stages {
		f.stages[i] += 0.025
		if f.stages[i] > 1.0 {
			f.stages[i] = 0.12
		}
	}
	return true
}

func (f *hyperFeedback) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Telemetry", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	if live {
		c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	c.trunc(2, 0, c.w()-24, "Live Telemetry · "+f.recipeName()+" bars", pal.Text, pal.Bg, vt.AttrBold)
	if f.paused {
		c.rightText(0, 2, fmt.Sprintf("STALE %ds", f.staleSec), pal.Amber, pal.Bg, vt.AttrBold)
	} else {
		c.rightText(0, 2, "fresh: 0.3s ago", pal.Emerald, pal.Bg, vt.AttrBold)
	}

	y := 2
	c.drawLabeledRule(1, y, c.w()-2, "Sparklines (with numeric summaries)", pal.Border, pal.TextDim, pal.Bg)
	y++

	sparkW := clamp(c.w()-36, 8, 28)
	if y < c.h()-2 {
		c.trunc(2, y, 12, "Token Rate", pal.TextDim, pal.Bg, 0)
		c.drawSparkline(15, y, sparkW, f.tokSeries, 180, pal.Cyan, pal.Bg)
		cur := f.tokSeries[len(f.tokSeries)-1]
		c.trunc(16+sparkW, y, c.w()-17-sparkW, fmt.Sprintf("%3d tok/s  (peak 178)", cur), pal.Text, pal.Bg, vt.AttrBold)
		y++
	}
	if y < c.h()-2 {
		c.trunc(2, y, 12, "RPC Latency", pal.TextDim, pal.Bg, 0)
		c.drawBrailleSpark(15, y, sparkW, f.latSeries, 300, pal.Violet, pal.Bg)
		curL := f.latSeries[len(f.latSeries)-1]
		c.trunc(16+sparkW, y, c.w()-17-sparkW, fmt.Sprintf("%3d ms     (p95 275)", curL), pal.Text, pal.Bg, 0)
		y++
	}
	if y < c.h()-2 {
		c.trunc(2, y, 12, "GPU Queue", pal.TextDim, pal.Bg, 0)
		if f.sensorDown {
			c.trunc(15, y, c.w()-17, "n/a (telemetry socket disconnected — unavailable ≠ 0)", pal.Amber, pal.Bg, vt.AttrItalic)
		} else {
			c.trunc(15, y, c.w()-17, "0 queued  (healthy idle — confirmed zero)", pal.Emerald, pal.Bg, 0)
		}
		y += 2
	}

	if y < c.h()-2 {
		c.drawLabeledRule(1, y, c.w()-2, "Pipeline Progress · recipe: "+f.recipeName(), pal.Border, pal.TextDim, pal.Bg)
		y++
	}

	names := []string{"compile+vet", "prototest", "archtest"}
	barW := clamp(c.w()-28, 8, 34)
	for i, nm := range names {
		if y >= c.h()-1 {
			break
		}
		c.trunc(2, y, 12, nm, pal.Text, pal.Bg, 0)
		col := pal.Cyan
		if f.stages[i] >= 0.85 {
			col = pal.Emerald
		}
		drawRecipeBar(c, 15, y, barW, f.stages[i], f.barRecipe, col, pal.Border, pal.Bg)
		c.trunc(16+barW, y, 10, fmt.Sprintf("%3.0f%%", f.stages[i]*100), col, pal.Bg, vt.AttrBold)
		y++
	}

	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}

func drawRecipeBar(c canvas, x, y, w int, ratio float64, recipe int, fillFG, emptyFG, bg vt.Color) {
	if w <= 0 {
		return
	}
	ratio = max(0.0, min(1.0, ratio))
	filled := clamp(int(ratio*float64(w)+0.5), 0, w)
	switch recipe {
	case 0: // simple
		c.drawBar(x, y, w, ratio, fillFG, emptyFG, bg)
	case 1: // gradient ▓▒░
		for i := range w {
			switch {
			case i < filled-2:
				c.cell(x+i, y, '█', fillFG, bg, 0)
			case i == filled-2 && filled >= 2:
				c.cell(x+i, y, '▓', fillFG, bg, 0)
			case i == filled-1 && filled >= 1:
				c.cell(x+i, y, '▒', fillFG, bg, 0)
			default:
				c.cell(x+i, y, '░', emptyFG, bg, 0)
			}
		}
	case 2: // thin ━━╸─
		drawThinRail(c, x, y, w, ratio, fillFG, emptyFG, bg)
	case 3: // braille ⣿⣿⡇
		for i := range w {
			if i < filled {
				c.cell(x+i, y, '⣿', fillFG, bg, 0)
			} else if i == filled && filled < w {
				c.cell(x+i, y, '⡇', fillFG, bg, 0)
			} else {
				c.cell(x+i, y, '⠀', emptyFG, bg, 0)
			}
		}
	default: // minimal ■■□□
		for i := range w {
			if i < filled {
				c.cell(x+i, y, '■', fillFG, bg, 0)
			} else {
				c.cell(x+i, y, '□', emptyFG, bg, 0)
			}
		}
	}
}
