package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type hyperTurnRow struct {
	id     string
	action string
	tokens string
	dur    string
	status string
	detail string
}

type hyperRecord struct {
	paneID     string
	harness    string
	taskRef    string
	ctxRatio   float64
	costRatio  float64
	gaugeStyle int // 0=block, 1=thin, 2=braille
	sel        int
	expanded   bool
	throughput []int
	turns      []hyperTurnRow
}

func newHyperRecord() proto.Component {
	return &hyperRecord{
		paneID:     "p-14",
		harness:    "claude-opus-4.7",
		taskRef:    "T-204 Fix terminal resize deadlock",
		ctxRatio:   0.76,
		costRatio:  0.24,
		throughput: []int{40, 62, 85, 110, 128, 140, 168, 152, 134, 148, 160, 142, 130, 145, 158, 164},
		turns: []hyperTurnRow{
			{id: "t-09", action: "shell go test -race ./internal/mux", tokens: "3.1k", dur: "1.4s", status: "● OK", detail: "PASS TestResizeConcurrentSnapshot (0.41s), 0 races"},
			{id: "t-08", action: "file_edit internal/mux/resize.go", tokens: "2.4k", dur: "0.2s", status: "● OK", detail: "Released m.mu before calling s.Resize(w, h)"},
			{id: "t-07", action: "grep Snapshot\\( internal/mux", tokens: "1.8k", dur: "0.2s", status: "● OK", detail: "Matched mux.go:118 and mux.go:204"},
			{id: "t-06", action: "file_read internal/mux/resize.go", tokens: "4.6k", dur: "0.1s", status: "● OK", detail: "Read 184 lines (offset 1, limit 200)"},
		},
	}
}

func (r *hyperRecord) Title() string { return "Zebra Metric & Gauge Dossier" }
func (r *hyperRecord) Blurb() string {
	return "Labeled rules, threshold gauges, accessible braille throughput, and zebra-striped turn table."
}
func (r *hyperRecord) Kind() proto.Kind { return proto.KindRecord }

func (r *hyperRecord) Hints() []proto.Hint {
	styles := []string{"block", "thin", "braille"}
	return []proto.Hint{
		{Key: "j/k", Label: "turn"},
		{Key: "enter/space", Label: "inspect"},
		{Key: "s", Label: "gauge:" + styles[r.gaugeStyle]},
		{Key: "r", Label: "refresh"},
	}
}

func (r *hyperRecord) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if r.expanded {
			r.expanded = false
			return true
		}
		return false
	case "j", "down":
		if r.sel < len(r.turns)-1 {
			r.sel++
		}
		return true
	case "k", "up":
		if r.sel > 0 {
			r.sel--
		}
		return true
	case "enter", "space":
		r.expanded = !r.expanded
		return true
	case "s":
		r.gaugeStyle = (r.gaugeStyle + 1) % 3
		return true
	case "r":
		r.ctxRatio += 0.05
		if r.ctxRatio > 0.96 {
			r.ctxRatio = 0.42
		}
		r.throughput = append(r.throughput[1:], 120+(int(r.ctxRatio*100)%50))
		return true
	}
	return false
}

func (r *hyperRecord) Tick(time.Time) bool { return false }

func (r *hyperRecord) Draw(s *render.Screen, rect render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, rect, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), r.paneID, pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Header
	x := c.badge(1, 0, 8, r.paneID, pal.Cyan, pal.SurfaceHi, true)
	c.trunc(x+1, 0, c.w()-x-18, r.taskRef, pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, r.harness, pal.TextDim, pal.Bg, 0)

	y := 2
	if c.h() >= 14 {
		c.drawLabeledRule(1, y, c.w()-2, "Context & Gauges", pal.Border, pal.TextDim, pal.Bg)
		y++
		barW := clamp(c.w()-36, 8, 28)

		ctxCol := pal.Cyan
		if r.ctxRatio >= 0.85 {
			ctxCol = pal.Rose
		} else if r.ctxRatio >= 0.70 {
			ctxCol = pal.Amber
		}
		c.trunc(2, y, 10, "Context", pal.TextDim, pal.Bg, 0)
		drawHyperGauge(c, 13, y, barW, r.ctxRatio, r.gaugeStyle, ctxCol, pal.Border, pal.Bg)
		c.trunc(14+barW, y, 22, fmt.Sprintf("%2.0f%%  %.1fk/64k", r.ctxRatio*100, r.ctxRatio*64), ctxCol, pal.Bg, vt.AttrBold)
		y++

		c.trunc(2, y, 10, "Cost", pal.TextDim, pal.Bg, 0)
		drawHyperGauge(c, 13, y, barW, r.costRatio, r.gaugeStyle, pal.Emerald, pal.Border, pal.Bg)
		c.trunc(14+barW, y, 22, fmt.Sprintf("%2.0f%%  $0.24/$1.00", r.costRatio*100), pal.Emerald, pal.Bg, 0)
		y++

		c.trunc(2, y, 10, "Stream", pal.TextDim, pal.Bg, 0)
		c.drawBrailleSpark(13, y, min(barW, 18), r.throughput, 180, pal.Violet, pal.Bg)
		c.trunc(14+min(barW, 18), y, c.w()-16-min(barW, 18), "peak 168 tok/s · avg 134", pal.TextDim, pal.Bg, 0)
		y += 2
	}

	if y < c.h()-2 {
		c.drawLabeledRule(1, y, c.w()-2, "Recent Turns (Zebra)", pal.Border, pal.TextDim, pal.Bg)
		y++
	}

	// Minimal underline table header
	wide := c.w() >= 64
	if y < c.h()-2 {
		c.trunc(3, y, 6, "TURN", pal.Muted, pal.Bg, vt.AttrBold)
		c.trunc(10, y, 8, "STATE", pal.Muted, pal.Bg, vt.AttrBold)
		if wide {
			c.trunc(19, y, c.w()-36, "OPERATION", pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(c.w()-16, y, 7, fmt.Sprintf("%7s", "TOK"), pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(c.w()-8, y, 6, fmt.Sprintf("%6s", "DUR"), pal.Muted, pal.Bg, vt.AttrBold)
		} else {
			c.trunc(19, y, max(4, c.w()-20), "OPERATION", pal.Muted, pal.Bg, vt.AttrBold)
		}
		y++
		if y < c.h()-2 {
			c.trunc(3, y, 6, "────", pal.Border, pal.Bg, 0)
			c.trunc(10, y, 8, "─────", pal.Border, pal.Bg, 0)
			c.trunc(19, y, min(24, max(4, c.w()-22)), "─────────", pal.Border, pal.Bg, 0)
			y++
		}
	}

	for i, tr := range r.turns {
		if y >= c.h()-1 {
			break
		}
		sel := i == r.sel
		bg := pal.Bg
		if i%2 == 1 {
			bg = pal.Surface // zebra stripe
		}
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(3, y, 6, tr.id, pal.Cyan, bg, vt.AttrBold)
		c.trunc(10, y, 8, tr.status, pal.Emerald, bg, 0)
		if wide {
			c.trunc(19, y, c.w()-36, tr.action, pal.Text, bg, 0)
			c.trunc(c.w()-16, y, 7, fmt.Sprintf("%7s", tr.tokens), pal.TextDim, bg, 0)
			c.trunc(c.w()-8, y, 6, fmt.Sprintf("%6s", tr.dur), pal.TextDim, bg, 0)
		} else {
			c.trunc(19, y, max(4, c.w()-20), tr.action, pal.Text, bg, 0)
		}
		y++
		if sel && r.expanded && y < c.h()-1 {
			c.trunc(5, y, c.w()-7, "└ "+tr.detail, pal.Accent, pal.Bg, vt.AttrItalic)
			y++
		}
	}

	c.drawHintRow(c.h()-1, r.Hints(), pal.Surface)
}

func drawHyperGauge(c canvas, x, y, w int, ratio float64, style int, fillFG, emptyFG, bg vt.Color) {
	if w <= 0 {
		return
	}
	ratio = max(0.0, min(1.0, ratio))
	switch style {
	case 1:
		drawThinRail(c, x, y, w, ratio, fillFG, emptyFG, bg)
	case 2:
		filled := int(ratio*float64(w) + 0.5)
		for i := range w {
			if i < filled {
				c.cell(x+i, y, '⣿', fillFG, bg, 0)
			} else {
				c.cell(x+i, y, '⠀', emptyFG, bg, 0)
			}
		}
	default:
		c.drawBar(x, y, w, ratio, fillFG, emptyFG, bg)
	}
}
