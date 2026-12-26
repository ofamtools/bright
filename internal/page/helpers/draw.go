package helpers

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	headLines = 3 // a blank line, the summary and a blank line
	left      = 4
	nameW     = 15
	modelW    = 8
	tookW     = 7
)

// listLines is the room for the list, above the line with the keys.
func (p *Page) listLines() int { return max(1, p.h-headLines-2) }

func (p *Page) rowHeight(i int, first bool) int {
	switch r := p.rows[i]; {
	case r.hidden && first:
		return 1
	case r.hidden || first:
		return 2
	case r.first:
		return 3
	}
	return 1
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	if r.W < 40 || r.H < 10 {
		c.Screen.DrawTruncated(r.X+1, r.Y+1, r.W-2, "This page needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	hints := "enter open · space hide · f show: " + p.show + " · / find · a what it is about"
	if p.open > 0 {
		p.drawCall(c, s.Now())
		hints = p.callHints()
	} else {
		p.drawHead(c)
		p.drawList(c, s.Now())
		if call, ok := p.focused(); ok && call.State == domain.AIRunning {
			hints = "x stop · " + hints
		}
	}
	c.Screen.DrawText(r.X+left-1, r.Y+r.H-1, r.W-6, fit(hints, r.W-6), pal.Muted, pal.Bg, 0)
}

// fit leaves out the last hints when there is no room for all.
func fit(hints string, w int) string {
	for len([]rune(hints)) > w {
		at := strings.LastIndex(hints, " · ")
		if at < 0 {
			break
		}
		hints = hints[:at]
	}
	return hints
}

func (p *Page) drawHead(c page.Canvas) {
	r, pal := c.Area, c.Palette
	x, y, w := r.X+left, r.Y+1, r.W-left-3
	if p.err != "" {
		c.Screen.DrawTruncated(x, y, w, "It could not be read: "+p.err, pal.Rose, pal.Bg, 0)
		return
	}
	if !p.loaded {
		c.Screen.DrawText(x, y, w, "Reading…", pal.Muted, pal.Bg, 0)
		return
	}
	col := pal.Muted
	if p.view.Running > 0 {
		col = pal.Amber
	}
	end := c.Screen.DrawText(x, y, w, fmt.Sprintf("%d at work", p.view.Running), col, pal.Bg, vt.AttrBold)
	more := fmt.Sprintf(" · %s today", plural(p.view.Today, "call"))
	if p.view.Tokens > 0 {
		more += " · " + domain.TokenCount(p.view.Tokens) + " tokens"
	}
	if p.search != "" {
		more += " · only “" + p.search + "”"
	}
	c.Screen.DrawTruncated(end, y, x+w-end, more, pal.Muted, pal.Bg, 0)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (p *Page) drawList(c page.Canvas, now time.Time) {
	r, pal := c.Area, c.Palette
	if p.loaded && len(p.rows) == 0 {
		c.Screen.DrawText(r.X+left, r.Y+headLines, r.W-6, "Nothing here. f shows other calls.", pal.Muted, pal.Bg, 0)
		return
	}
	y, end := r.Y+headLines, r.Y+headLines+p.listLines()
	top, last := p.cursor.ViewRange(len(p.rows))
	for i := top; i <= last && i < len(p.rows); i++ {
		if y += p.rowHeight(i, i == top); y > end {
			return
		}
		p.drawRow(c, p.rows[i], i, y-1, i == top, now)
	}
}

func (p *Page) drawRow(c page.Canvas, line row, i, y int, top bool, now time.Time) {
	r, pal := c.Area, c.Palette
	x, w := r.X+left, r.W-left-3
	bg := pal.Bg
	if i == p.cursor.At(len(p.rows)) {
		bg = pal.SurfaceHi
		if c.Live {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: x - 2, Y: y, W: w + 3, H: 1}, ' ', pal.Text, bg, 0)
		if c.Live {
			c.Screen.SetCell(x-2, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x - 2, Y: y, W: w + 3, H: 1}, Scope: "page", Kind: "row", ID: keyOf(line), Index: i})
	if line.hidden {
		p.drawHeading(c, line, x, y, w, bg)
		return
	}
	if line.first || top {
		p.drawHeading(c, line, x, y-1, w, pal.Bg)
	}
	call := line.call
	sign, col := signOf(call.State, pal)
	name, text := call.Title(), aboutOf(call)
	if line.kind != "" {
		sign, col, text = p.kindLine(line, now, pal)
		name = domain.AIKindName(line.kind)
	}
	end := x + w
	if took := call.Took(now); line.kind == "" && took > 0 {
		drawRight(c, end, y, short(took), pal.Muted, bg)
	}
	end -= tookW + 2
	if w >= 110 {
		if line.kind == "" && call.Tokens() > 0 {
			drawRight(c, end, y, domain.TokenCount(call.Tokens())+" tok", pal.Muted, bg)
		}
		end -= 10
		if line.kind == "" {
			drawRight(c, end, y, call.StartedAt.Local().Format("15:04"), pal.Muted, bg)
		}
		end -= 8
	}
	nameCol, textCol := pal.Text, pal.TextDim
	switch {
	case line.kind != "" && !p.view.Kind(line.kind).On:
		nameCol = pal.Muted
	case line.kind == "" && wrong(call):
		textCol = pal.Rose
	}
	c.Screen.DrawText(x, y, 1, sign, col, bg, 0)
	c.Screen.DrawTruncated(x+2, y, nameW, name, nameCol, bg, vt.AttrBold)
	at := x + 2 + nameW + 1
	if w >= 60 {
		c.Screen.DrawTruncated(at, y, modelW, modelOf(call), pal.Muted, bg, 0)
		at += modelW + 2
	}
	c.Screen.DrawTruncated(at, y, end-at, text, textCol, bg, 0)
}

func (p *Page) drawHeading(c page.Canvas, line row, x, y, w int, bg vt.Color) {
	pal := c.Palette
	end := c.Screen.DrawTruncated(x, y, w-12, line.title, pal.Cyan, bg, vt.AttrBold)
	if line.hidden {
		line.note += " · hidden"
	}
	c.Screen.DrawText(end+2, y, x+w-end-2, line.note, pal.Muted, bg, 0)
}

// kindLine is what a kind of call that does not run now did last.
func (p *Page) kindLine(line row, now time.Time, pal render.Palette) (sign string, col vt.Color, text string) {
	kind := p.view.Kind(line.kind)
	last := line.call
	switch {
	case !kind.On:
		return "○", pal.Muted, "is off"
	case kind.Blocked != "":
		return "⊘", pal.Rose, "does nothing · " + kind.Blocked
	case last.ID == 0:
		return "○", pal.Muted, kind.Note + " · none yet"
	}
	sign, col = signOf(last.State, pal)
	when := "just now"
	if age := domain.ShortAge(now.Sub(last.StartedAt)); age != "now" {
		when = age + " ago"
	}
	return sign, col, fmt.Sprintf("%d today · last %s · %s", kind.Today, when, kind.Note)
}

// aboutOf is a call in one line: what for, and what came out.
func aboutOf(c domain.AICall) string {
	out := cmp.Or(domain.FirstLine(c.Error), c.Result)
	switch {
	case c.State == domain.AIStopped:
		out = "you stopped it"
	case c.State == domain.AIRunning && c.StopAsked:
		out = "stopping…"
	}
	switch {
	case out == "":
		return c.About
	case wrong(c): // the reason must be readable first
		return out + " · " + c.About
	}
	return c.About + " · " + out
}

func signOf(state string, pal render.Palette) (string, vt.Color) {
	switch state {
	case domain.AIRunning:
		return "●", pal.Amber
	case domain.AIDone:
		return "✓", pal.Emerald
	case domain.AIFailed:
		return "✗", pal.Rose
	case domain.AIUnfinished:
		return "!", pal.Rose
	}
	return "■", pal.Muted
}

func modelOf(c domain.AICall) string { return cmp.Or(c.Model, c.Harness) }

func drawRight(c page.Canvas, end, y int, text string, col, bg vt.Color) {
	c.Screen.DrawText(end-len(text), y, len(text), text, col, bg, 0)
}

func short(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", max(1, int(d.Seconds())))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}
