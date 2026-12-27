package pull

import (
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/commitlist"
	"bright/internal/page/filelist"
	"bright/internal/render"
	"bright/internal/vt"
)

const nameX = 5 // where the names of files and the hashes start: the bar, the sign, a gap

// settle scrolls the page so that the row of the cursor is in sight, with the title of its part
// when that fits. The first row shows the head of the page.
func (p *Page) settle(rows []row, cursor int) {
	if p.height <= 0 || cursor < 0 {
		p.top = 0
		return
	}
	first := cursor
	for first > 0 && !rows[first-1].pick && cursor-first < 3 {
		first--
	}
	if at := picks(rows); len(at) > 0 && cursor == at[0] {
		first = 0
	}
	if first < p.top {
		p.top = first
	}
	if cursor >= p.top+p.height {
		p.top = cursor - p.height + 1
	}
	p.top = max(0, min(p.top, len(rows)-1))
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	pal, a := c.Palette, c.Area
	c.Screen.FillRect(a, ' ', pal.Text, pal.Bg, 0)
	if a.H < 4 || a.W < 30 {
		return
	}
	rows := p.rows(s)
	at, cursor := picks(rows), -1
	if len(at) > 0 {
		cursor = at[min(p.at, len(at)-1)]
	}
	p.height, p.width = a.H, a.W
	p.settle(rows, cursor)
	now := s.Now()
	files := filelist.Columns(a.X+nameX, a.W-nameX-2, true)
	commits := commitlist.Columns(a.X+nameX, a.W-nameX-2)
	for i := p.top; i < len(rows) && i-p.top < a.H; i++ {
		r, y := rows[i], a.Y+i-p.top
		bg := pal.Bg
		if i == cursor && r.kind != "diff" {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: a.X, Y: y, W: a.W - 1, H: 1}, ' ', pal.Text, bg, 0)
		}
		text := func(x int, t string, fg vt.Color, bold bool) int {
			attr := vt.Attr(0)
			if bold {
				attr = vt.AttrBold
			}
			return c.Screen.DrawTruncated(x, y, a.X+a.W-1-x, t, fg, bg, attr)
		}
		switch r.kind {
		case "head", "text":
			if i == 0 && r.kind == "head" {
				if rec, ok := p.record(s); ok {
					endX := page.DrawRightDots(c.Screen, a.X+22, a.X+a.W-2, y, rec, bg, pal, s)
					attr := vt.Attr(0)
					if r.bold {
						attr = vt.AttrBold
					}
					c.Screen.DrawTruncated(a.X+2, y, max(6, endX-(a.X+2)), r.text, tone(pal, r.tone), bg, attr)
					break
				}
			}
			text(a.X+2, r.text, tone(pal, r.tone), r.bold)
		case "title":
			name, hint, _ := strings.Cut(r.text, "   ")
			if x := text(a.X+2, name, pal.Orange, true); hint != "" {
				text(x+3, hint, pal.Muted, false)
			}
		case "cols":
			if r.of == "files" {
				filelist.Heads(filelist.Pen{Screen: c.Screen, Palette: pal, BG: bg, Y: y}, files)
			} else {
				commitlist.Heads(commitlist.Pen{Screen: c.Screen, Palette: pal, BG: bg, Y: y}, commits)
			}
		case "file":
			filelist.Draw(filelist.Pen{Screen: c.Screen, Palette: pal, BG: bg, Y: y, Selected: i == cursor}, files, r.file, now)
		case "commit":
			commitlist.Draw(commitlist.Pen{Screen: c.Screen, Palette: pal, BG: bg, Y: y, Selected: i == cursor}, commits, r.commit, now)
		case "check":
			sign, fg := "✔", pal.Emerald
			switch r.check.State {
			case domain.CheckFailed:
				sign, fg = "✗", pal.Crimson
			case domain.CheckRunning:
				sign, fg = "…", pal.Cyan
			case domain.CheckSkipped:
				sign, fg = "–", pal.TextDim
			}
			x := text(a.X+3, sign, fg, true)
			x = text(max(x+1, a.X+nameX), domain.OthersText(r.check.Name), pal.Text, i == cursor)
			x = text(x+2, r.check.State, fg, false)
			if r.check.Note != "" {
				text(x+1, "("+r.check.Note+")", pal.TextDim, false)
			}
		case "comment":
			cm := r.comment
			sign, fg := "✎", pal.Gold
			if cm.Resolved {
				sign, fg = "✔", pal.TextDim
			}
			x := text(a.X+3, sign, fg, true)
			x = text(max(x+1, a.X+nameX), domain.OthersText(cm.Who), pal.Violet, i == cursor)
			x = text(x+2, domain.Since(cm.At, now), pal.TextDim, false)
			switch {
			case cm.Kind == "line":
				where := domain.OthersText(cm.Path)
				if cm.Line > 0 {
					where += ":" + strconv.Itoa(cm.Line)
				}
				x = text(x+2, where, pal.Cyan, false)
				if cm.Replies > 0 {
					x = text(x+2, strconv.Itoa(cm.Replies)+" more below it", pal.TextDim, false)
				}
				if cm.Resolved {
					text(x+2, "resolved", pal.TextDim, false)
				} else {
					text(x+2, "open", pal.Gold, false)
				}
			case cm.State != "":
				text(x+2, cm.State, map[bool]vt.Color{true: pal.Emerald, false: pal.Orange}[cm.State == "approved"], false)
			default:
				text(x+2, cm.Kind, pal.TextDim, false)
			}
		case "diffhead":
			x := text(a.X+2, filelist.EndOf(r.file.Path, max(10, a.W-24)), pal.Text, true)
			text(x+2, domain.LinesText(r.file.Added, r.file.Removed), pal.TextDim, false)
		case "diff":
			r.view.DrawLine(c, render.Rect{X: a.X + 2, Y: y, W: a.W - 4, H: 1}, r.line, y)
		}
		if i == cursor {
			c.Screen.DrawText(a.X, y, 1, "▌", pal.Focus, pal.Bg, 0)
		}
	}
	if len(rows) > a.H {
		c.Screen.DrawScrollBadge(a.X+a.W-1, a.Y, p.top, min(a.H, len(rows)-p.top), len(rows), pal, pal.Bg)
	}
}

func tone(pal render.Palette, name string) vt.Color {
	switch name {
	case "":
		return pal.Text
	case "dim":
		return pal.TextDim
	case "muted":
		return pal.Muted
	}
	return pal.SemanticColor(name)
}
