package sheet

import (
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	gaugeHeight = 5
	gaugeWidth  = 27 // the least that a tile gets
)

// gaugeColumns is how many tiles stand side by side: all six, or rows of three or two.
func (v View) gaugeColumns() int {
	n := max(2, min(v.sheetArea().W/gaugeWidth, 6))
	if n > 3 && n < 6 {
		n = 3
	}
	return n
}

func (v View) gaugeRows() int {
	if v.Board == nil {
		return 0
	}
	n := v.gaugeColumns()
	return (len(v.Board.Gauges) + n - 1) / n * gaugeHeight
}

func (d painter) drawGauges(v View) {
	n := v.gaugeColumns()
	w := (d.view.W - (n - 1)) / n
	for i, g := range v.Board.Gauges {
		d.gauge(g, i, v.OnGauges && i == v.Gauge, render.Rect{X: d.view.X + i%n*(w+1), Y: i / n * gaugeHeight, W: w, H: gaugeHeight})
	}
}

// gauge draws a tile: a big figure, what it counts, and a bar when it is a part of something.
func (d painter) gauge(g board.Gauge, i int, focused bool, r render.Rect) {
	d.bg = d.pal.Surface
	border, tone := d.pal.Surface, d.color(g.Tone)
	if focused && d.live {
		border = d.pal.Focus
	}
	d.box(r, border, ZoneGauge, g.Section, i)
	x, right := r.X+2, r.X+r.W-2
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		d.text(x, y, 1, "▎", tone, 0)
	}
	x += 2
	bigW := render.BigDigitsWidth(g.Figure)
	if d.bigDigitsOn && bigW > 0 && r.W >= bigW+10 {
		end := d.bigDigits(x, r.Y+1, right-x, g.Figure, tone)
		gap := 2
		if right-end < 12 {
			gap = 1
		}
		at := end + gap
		d.text(at, r.Y+1, right-at, g.Label, d.pal.Text, vt.AttrBold)
		d.text(at, r.Y+2, right-at, g.Detail, d.pal.Muted, 0)
		if g.Share >= 0 {
			d.bar(at, r.Y+3, right-at, g.Share, tone)
		}
		return
	}
	end := d.text(x, r.Y+1, right-x, g.Figure, tone, vt.AttrBold)
	d.text(end+2, r.Y+1, right-end-2, g.Label, d.pal.Text, vt.AttrBold)
	d.text(x, r.Y+2, right-x, g.Detail, d.pal.Muted, 0)
	if g.Share >= 0 {
		d.bar(x, r.Y+3, right-x, g.Share, tone)
	}
}

// bigDigits draws 3-row half-block figures clipped strictly to the scrollable sheet viewport.
func (d painter) bigDigits(x, y, maxW int, text string, fg vt.Color) int {
	if maxW <= 0 || text == "" {
		return x
	}
	top := y + d.view.Y - d.shift
	if top+render.BigDigitsHeight <= d.view.Y || top >= d.view.Y+d.view.H {
		return x
	}
	if top >= d.view.Y && top+render.BigDigitsHeight <= d.view.Y+d.view.H && x >= d.view.X && x+maxW <= d.view.X+d.view.W {
		return d.scr.DrawBigDigits(x, top, maxW, text, fg, d.bg)
	}
	w := min(maxW, render.BigDigitsWidth(text))
	if w <= 0 {
		return x
	}
	tmp := render.NewScreen(w, render.BigDigitsHeight)
	tmp.BeginFrame(d.bg)
	end := tmp.DrawBigDigits(0, 0, w, text, fg, d.bg)
	for row := range render.BigDigitsHeight {
		if sy, ok := d.at(y + row); ok {
			for col := range end {
				if x+col >= d.view.X && x+col < d.view.X+d.view.W {
					d.scr.SetCell(x+col, sy, tmp.CellAt(col, row))
				}
			}
		}
	}
	return x + end
}
