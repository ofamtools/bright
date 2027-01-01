package sheet

import (
	"cmp"

	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	gaugeHeight = 5
	gaugeWidth  = 27 // the least that a tile gets
)

// gaugeColumns chooses balanced columns for len(v.Board.Gauges) so wide terminals avoid orphan rows:
// 8 tiles -> 8, 4, or 2; 6 tiles -> 6, 3, or 2.
func (v View) gaugeColumns() int {
	total := 0
	if v.Board != nil {
		total = len(v.Board.Gauges)
	}
	fit := max(1, v.sheetArea().W/gaugeWidth)
	if total <= 0 {
		return max(2, min(fit, 4))
	}
	if total == 1 {
		return 1
	}
	fit = max(2, min(fit, total))
	switch total {
	case 8:
		if fit >= 8 {
			return 8
		}
		if fit >= 4 {
			return 4
		}
		return 2
	case 6:
		if fit >= 6 {
			return 6
		}
		if fit >= 3 {
			return 3
		}
		return 2
	default:
		for c := fit; c >= 2; c-- {
			if total%c == 0 {
				return c
			}
		}
		return fit
	}
}

func (v View) gaugeLinkGlyph(g board.Gauge) string {
	if g.Section != "" {
		if _, ok := v.SectionOf(g.Section); ok && (g.Page == "" || g.Section == board.Unread) {
			return "↓"
		}
	}
	if g.Page != "" {
		return "↗"
	}
	if g.Section != "" {
		return "↓"
	}
	return ""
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
		d.gauge(g, i, v.OnGauges && i == v.Gauge, v.gaugeLinkGlyph(g), render.Rect{X: d.view.X + i%n*(w+1), Y: i / n * gaugeHeight, W: w, H: gaugeHeight})
	}
}

// gauge draws a tile: a big figure, what it counts, a subtle link glyph, and an optional bar.
func (d painter) gauge(g board.Gauge, i int, focused bool, linkGlyph string, r render.Rect) {
	d.bg = d.pal.Surface
	border, tone := d.pal.Surface, d.color(g.Tone)
	if focused && d.live {
		border = d.pal.Focus
	}
	d.box(r, border, ZoneGauge, cmp.Or(g.Section, g.Page), i)
	x, right := r.X+2, r.X+r.W-2
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		d.text(x, y, 1, "▎", tone, 0)
	}
	labelRight := right
	if linkGlyph != "" && right-x > 4 {
		fg := d.pal.Muted
		if focused && d.live {
			fg = tone
		}
		d.text(right-1, r.Y+1, 1, linkGlyph, fg, 0)
		labelRight = right - 2
	}
	x += 2
	bigW := render.BigDigitsWidth(g.Figure)
	if d.bigDigitsOn && bigW > 0 && r.W >= bigW+10 {
		end := d.bigDigits(x, r.Y+1, right-x, g.Figure, tone)
		at := end + min(figureGap(g.Label, labelRight-end), figureGap(g.Detail, right-end))
		d.text(at, r.Y+1, labelRight-at, g.Label, d.pal.Text, vt.AttrBold)
		d.text(at, r.Y+2, right-at, g.Detail, d.pal.Muted, 0)
		if g.Share >= 0 {
			d.bar(at, r.Y+3, right-at, g.Share, tone)
		}
		return
	}
	end := d.text(x, r.Y+1, labelRight-x, g.Figure, tone, vt.AttrBold)
	at := end + figureGap(g.Label, labelRight-end)
	d.text(at, r.Y+1, labelRight-at, g.Label, d.pal.Text, vt.AttrBold)
	d.text(x, r.Y+2, right-x, g.Detail, d.pal.Muted, 0)
	if g.Share >= 0 {
		d.bar(x, r.Y+3, right-x, g.Share, tone)
	}
}

// figureGap is the space between a figure and the text beside it: two cells, or one where the text
// would be cut for the second.
func figureGap(text string, room int) int {
	if render.StringWidth(text) > room-2 {
		return 1
	}
	return 2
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
