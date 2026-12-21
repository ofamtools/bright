package app

import (
	"fmt"
	"strings"

	"bright/internal/proto"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	prototypeListW    = 28
	prototypeStageMin = 46
	prototypeMinW     = 20
	prototypeMinH     = 6
)

// draw paints the page. live: the component has the keyboard. browsing: the
// component list would get it otherwise (false while the Tasks drawer has it).
func (p *prototypesPage) draw(s *render.Screen, r render.Rect, pal render.Palette, live, browsing bool) {
	var models, skills []string
	for _, m := range proto.Models() {
		models = append(models, m.Label)
	}
	for _, k := range proto.Skills() {
		skills = append(skills, k.Label)
	}
	y := r.Y
	p.drawTabs(s, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, "H/L model", models, p.modelIdx, pal, live)
	y++
	p.drawTabs(s, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, "h/l skill", skills, p.skillIdx, pal, live)
	y++
	if sh := p.shelf(); sh != nil && r.H >= 16 {
		title, thesis := sh.heading()
		x := s.DrawTruncated(r.X+2, y, r.W-4, title, pal.TextDim, pal.Bg, 0)
		s.DrawTruncated(x+2, y, r.X+r.W-2-(x+2), thesis, pal.Muted, pal.Bg, vt.AttrItalic)
		y++
	}

	body := render.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}
	if !p.full && body.W >= prototypeListW+prototypeStageMin {
		p.drawList(s, render.Rect{X: body.X, Y: body.Y, W: prototypeListW, H: body.H}, pal, browsing && !live)
		body.X += prototypeListW
		body.W -= prototypeListW
	}
	p.drawStage(s, body, pal, live)
}

func (p *prototypesPage) drawTabs(s *render.Screen, r render.Rect, lead string, labels []string, active int, pal render.Palette, live bool) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	end := r.X + r.W
	x := r.X + 2
	need := len(lead) + 4
	for _, l := range labels {
		need += len(l) + 3
	}
	if need <= r.W {
		x = s.DrawText(x, r.Y, len(lead), lead, pal.Muted, pal.Surface, 0) + 2
	} else {
		// Keep the open tab in view when the row is too narrow for all of them.
		labels = []string{fmt.Sprintf("‹ %s › %d/%d", labels[active], active+1, len(labels))}
		active = 0
	}
	for i, l := range labels {
		fg, bg := pal.Muted, pal.Surface
		if i == active {
			fg, bg = pal.Bg, pal.Accent
			if live {
				fg, bg = pal.Text, pal.SurfaceHi
			}
		}
		x = s.DrawTruncated(x, r.Y, end-x, " "+l+" ", fg, bg, vt.AttrBold) + 1
	}
}

func (p *prototypesPage) drawList(s *render.Screen, r render.Rect, pal render.Palette, focused bool) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	rows := p.rows()
	if len(rows) == 0 {
		note := "Nothing here yet"
		if p.search.Len() > 0 {
			note = "No match for /" + p.search.String()
		}
		s.DrawTruncated(r.X+2, r.Y+1, r.W-4, note, pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	type line struct {
		text string
		row  int // -1 for a kind heading or a spacer
	}
	var lines []line
	last := ""
	spaced := r.H >= len(rows)*3+1
	picked := 0
	for i, slot := range rows {
		kind, title, _ := slot.describe()
		if string(kind) != last && r.H >= len(rows)*2+1 {
			if spaced && i > 0 {
				lines = append(lines, line{row: -1})
			}
			lines = append(lines, line{text: strings.ToUpper(string(kind)), row: -1})
		}
		last = string(kind)
		if i == p.position() {
			picked = len(lines)
		}
		lines = append(lines, line{text: title, row: i})
	}
	room := max(1, r.H-1)
	start := max(0, picked-room+1)
	for i := start; i < len(lines) && i < start+room; i++ {
		y, l := r.Y+1+i-start, lines[i]
		switch {
		case l.row < 0:
			s.DrawTruncated(r.X+2, y, r.W-4, l.text, pal.Muted, pal.Surface, 0)
		case i == picked:
			bg, mark := pal.SurfaceHi, pal.Accent
			if focused {
				bg, mark = pal.FocusBg, pal.Focus
			}
			s.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			s.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: mark, BG: bg, Width: 1})
			s.DrawTruncated(r.X+3, y, r.W-5, l.text, pal.Text, bg, vt.AttrBold)
		default:
			s.DrawTruncated(r.X+3, y, r.W-5, l.text, pal.TextDim, pal.Surface, 0)
		}
	}
}

func (p *prototypesPage) drawStage(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	slot := p.slot()
	if slot == nil {
		p.drawEmptyStage(s, r, pal)
		return
	}
	border, badge, badgeBG := pal.Border, "BROWSE", pal.Muted
	if live {
		border, badge, badgeBG = pal.Focus, "● LIVE", pal.Focus
	}
	inner := r
	if r.W >= prototypeMinW+4 && r.H >= prototypeMinH+4 {
		s.DrawBox(r, border, pal.Bg, true)
		inner = render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	}

	kind, title, blurb := slot.describe()
	end := r.X + r.W - 2
	x := s.DrawBadge(r.X+2, r.Y, end, badge, pal.Bg, badgeBG, true)
	x = s.DrawTruncated(x, r.Y, end-x, " "+title, pal.Text, pal.Bg, vt.AttrBold)
	s.DrawTruncated(x, r.Y, end-x, fmt.Sprintf(" · %s %d/%d ", kind, p.position()+1, len(p.rows())), pal.Muted, pal.Bg, 0)

	if inner == r {
		inner.Y++
		inner.H--
	}
	if inner.H >= prototypeMinH+3 {
		s.DrawTruncated(inner.X, inner.Y, inner.W, blurb, pal.TextDim, pal.Bg, vt.AttrItalic)
		inner.Y += 2
		inner.H -= 2
	}
	if inner.H > prototypeMinH {
		inner.H--
		p.drawHints(s, inner.X, inner.Y+inner.H, inner.W, slot.hints(), pal, live)
	}
	if inner.W < prototypeMinW || inner.H < prototypeMinH {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Make the terminal larger", pal.Muted, pal.Bg, 0)
		return
	}
	slot.draw(s, inner, pal, live)
}

func (p *prototypesPage) drawHints(s *render.Screen, x, y, w int, hints []proto.Hint, pal render.Palette, live bool) {
	end := x + w
	keyFG, labelFG := pal.Muted, pal.Muted
	if live {
		keyFG, labelFG = pal.Amber, pal.TextDim
		hints = append(append([]proto.Hint(nil), hints...), proto.Hint{Key: "ctrl+g", Label: "leave"})
	} else {
		x = s.DrawTruncated(x, y, end-x, "enter", pal.Accent, pal.Bg, vt.AttrBold)
		x = s.DrawTruncated(x, y, end-x, " play  ", pal.TextDim, pal.Bg, 0)
		hints = append([]proto.Hint{{Key: "r", Label: "reset"}, {Key: "f", Label: "full stage"}, {Key: "│", Label: "when live:"}}, hints...)
	}
	for _, h := range hints {
		x = s.DrawTruncated(x, y, end-x, h.Key, keyFG, pal.Bg, vt.AttrBold)
		x = s.DrawTruncated(x, y, end-x, " "+h.Label+"  ", labelFG, pal.Bg, 0)
	}
}

func (p *prototypesPage) drawEmptyStage(s *render.Screen, r render.Rect, pal render.Palette) {
	head, note := "Not built yet", p.label()+" has no components here yet. Try another tab with h/l or H/L."
	if p.search.Len() > 0 && p.shelf() != nil {
		head, note = "No match", "No component matches /"+p.search.String()+". Press esc to clear the filter."
	}
	w := max(1, min(r.W-4, 60))
	x, y := r.X+(r.W-w)/2, r.Y+max(0, r.H/2-2)
	s.DrawTruncated(x, y, w, head, pal.Accent, pal.Bg, vt.AttrBold)
	for i, l := range wrapText(note, w) {
		if y+2+i < r.Y+r.H {
			s.DrawTruncated(x, y+2+i, w, l, pal.TextDim, pal.Bg, 0)
		}
	}
}
