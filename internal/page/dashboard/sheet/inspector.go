package sheet

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	sideWidth  = 150 // from this width the inspector stands at the right
	belowRows  = 38  // from this height it stands below the lists
	linkLines  = 12
	sideMost   = 60
	belowMost  = 14
	inspectGap = 2
)

// Small pages have no room beside the lists: the inspector lies over them, when it is asked for.
func (v View) Small() bool { return v.W < sideWidth && v.H < belowRows }

// Inspector is where it stands, relative to the page, or nothing while it is turned off.
func (v View) Inspector(hidden bool) render.Rect {
	switch {
	case v.Small():
		w := min(v.W, max(40, v.W*2/3))
		return render.Rect{X: v.W - w, Y: HeaderRows, W: w, H: v.H - HeaderRows}
	case hidden:
		return render.Rect{}
	case v.W >= sideWidth:
		w := min(sideMost, v.W/3)
		return render.Rect{X: v.W - w, W: w, Y: HeaderRows, H: v.H - HeaderRows}
	}
	h := min(belowMost, v.H/3)
	return render.Rect{Y: v.H - h, W: v.W, H: h}
}

// drawInspector shows all of the row with the cursor: what it is, what can be done with it, its
// dots, and its texts.
func (d painter) drawInspector(v View) {
	d.scr.DrawCardBoxHitClipped(d.view, d.view, d.pal.Surface, d.pal.Surface, "page", ZoneInspector, "", 0)
	row, ok := v.Row()
	x, w, y := d.view.X+inspectGap, d.view.W-2*inspectGap, 1
	if !ok {
		d.text(x, y, w, "Move to a row to see all of it", d.pal.Muted, vt.AttrItalic)
		return
	}
	for _, line := range board.Title(row.Title, w) {
		d.text(x, y, w, line, d.pal.Text, vt.AttrBold)
		y++
	}
	at := x
	for _, pill := range append([]board.Pill{{Text: row.Glyph + " " + strings.ReplaceAll(row.Status, "_", " "), Tone: row.Tone}}, row.Pills...) {
		at = d.pill(at, y, x+w, pill)
	}
	if age := domain.Since(row.Since, d.now); age != "" {
		d.text(at, y, x+w-at, age, d.pal.Muted, 0)
	}
	y++
	if row.Share >= 0 {
		d.bar(x, y, w-8, row.Share, d.color(row.Tone))
		d.text(x+w-7, y, 7, row.Count, d.pal.TextDim, 0)
		y++
	}
	y = d.drawButtons(v, row, x, y+1, w) + 1
	y = d.drawLinks(v, row, x, y, w)
	lines := board.Lines(row, w)
	first := max(0, min(v.Inspect, len(lines)-(d.view.H-y-1)))
	for _, line := range lines[first:] {
		if y >= d.view.H-1 {
			break
		}
		fg, attrs := d.pal.TextDim, vt.Attr(0)
		if line.Tone != "" {
			fg = d.color(line.Tone)
		}
		if line.Head {
			attrs = vt.AttrBold
		}
		d.text(x, y, w, line.Text, fg, attrs)
		y++
	}
}

func (d painter) drawButtons(v View, row board.Row, x, y, w int) int {
	button := func(at int, command, action, label string) int {
		text := v.labelled(d.snap, action, label)
		line, ok := d.at(y)
		if !ok {
			return at
		}
		if at+textWidth(text)+2 > x+w && at > x {
			at, y, line = x, y+1, line+1
		}
		return max(at, d.scr.DrawBadgeHitZone(at, line, x+w, text, d.pal.Text, d.pal.SurfaceHi, false, "page", ZoneDo, command, 0)+1)
	}
	at := button(x, "open", "", "Open")
	if row.Pane != "" {
		at = button(at, "prompt", "ui.dashboard.prompt_pane", "Prompt")
	}
	switch row.Record.Kind {
	case "turn", "question", "link", "pr", "document", "page":
		label := map[bool]string{true: "Mark read", false: "Mark unread"}[row.Unread]
		at = button(at, "read", "ui.dashboard.toggle_read", label)
	}
	if row.Prompt != "" || row.Record.Kind == "run" || row.Record.Kind == "lane" {
		at = button(at, "retry", "ui.dashboard.retry", "Retry")
	}
	if row.Call != 0 || row.Pane != "" || row.Record.Kind == "run" {
		button(at, "cancel", "ui.dashboard.cancel", "Cancel")
	}
	return y + 1
}

// drawLinks has the dots of the row, and the names of what they stand for.
func (d painter) drawLinks(v View, row board.Row, x, y, w int) int {
	if len(row.Dots) == 0 {
		return y
	}
	dots, style := d.strip(row)
	style.RowBG = d.bg
	if line, ok := d.at(y); ok {
		y += dotstrip.Draw(d.scr, x, line, w, max(1, min(4, d.view.H-y-2)), dots, d.pal, style) + 1
	}
	room := min(linkLines, (d.view.H-y)/3)
	focused, has := d.snap.FocusedDot()
	for i, dot := range dots {
		if i >= room {
			d.text(x, y, w, "and "+fmt.Sprint(len(dots)-i)+" more", d.pal.Muted, 0)
			y++
			break
		}
		fg := d.pal.TextDim
		if has && focused.Ref == dot.Ref && d.live {
			fg = d.pal.Focus
		}
		d.text(x, y, 2, string(render.DotGlyphRune(dot.Glyph)), d.pal.DotBlockBg(dot.Status, dot.Color), 0)
		d.text(x+2, y, w-2, dot.Label, fg, 0)
		y++
	}
	return y + 1
}
