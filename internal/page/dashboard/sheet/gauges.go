package sheet

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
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
	end := d.text(x, r.Y+1, right-x, g.Figure, tone, vt.AttrBold)
	d.text(end+2, r.Y+1, right-end-2, g.Label, d.pal.Text, vt.AttrBold)
	d.text(x, r.Y+2, right-x, g.Detail, d.pal.Muted, 0)
	if g.Share >= 0 {
		d.bar(x, r.Y+3, right-x, g.Share, tone)
	}
}

// drawHeader is the line that stays: the name, the switches, and how far down the sheet is.
func (d painter) drawHeader(v View) {
	s := d.snap
	x, right := d.view.X+1, d.view.X+d.view.W-1
	if room := v.Height - v.ViewHeight(); room > 0 {
		share := min(100, v.Scroll*100/room)
		text := fmt.Sprintf(" %3d%%", share)
		right -= textWidth(text)
		d.text(right, 0, 5, text, d.pal.Muted, 0)
		right -= 10
		d.bar(right, 0, 10, share, d.pal.Accent)
		right -= 2
	}
	x = d.text(x, 0, right-x, "◈ Dashboard", d.pal.Accent, vt.AttrBold) + 2

	noise, tone := domain.NoiseTitle+" off", "slate"
	if s.Flag(domain.DashboardShowNoiseSetting, false) {
		noise, tone = domain.NoiseTitle+" on", "gold"
	}
	x = d.toggle(x, right, v.labelled(s, "ui.dashboard.toggle_noise", noise), tone, "noise")
	inspector, tone := "Inspector off", "slate"
	if v.Inspector(v.Hidden).W > 0 && (!v.Small() || v.Peek) {
		inspector, tone = "Inspector on", "sky"
	}
	x = d.toggle(x, right, v.labelled(s, "ui.dashboard.toggle_inspector", inspector), tone, "inspector")
	if v.Search != "" {
		x = d.pill(x, 0, right, board.Pill{Text: "/" + v.Search, Tone: "gold"})
	}
	for i, sec := range v.Sections() { // straight to a list, with what is unread in it
		label := sec.Title
		if sec.Unread > 0 {
			label += fmt.Sprintf(" (%d)", sec.Unread)
		}
		if x+textWidth(label)+2 > right {
			break
		}
		fg := d.pal.Muted
		if sec.ID == v.Section && !v.OnGauges {
			fg = d.color(sec.Tone)
		}
		x = d.link(x+1, 0, right-x-1, label, fg, 0, render.HitZone{Kind: ZoneCard, ID: sec.ID, Index: i}) + 1
	}
}

// labelled puts the key that an action has now before a label.
func (v View) labelled(s page.Snapshot, action, label string) string {
	return strings.TrimSpace(page.KeyForMode(s, action, Mode) + " " + label)
}

func (d painter) toggle(x, right int, label, tone, command string) int {
	at, ok := d.at(0)
	if !ok {
		return x
	}
	fg := d.color(tone)
	if end := d.scr.DrawBadgeHitZone(x, at, right, label, fg, render.BlendColor(d.bg, fg, 18, d.pal.SurfaceHi), false, "page", ZoneDo, command, 0); end > x {
		return end + 1
	}
	return x
}
