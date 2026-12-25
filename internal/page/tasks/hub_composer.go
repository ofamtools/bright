package tasks

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// composerBox is the composer at the bottom of the hub: where its lines are, and its text. A
// line that is left out is at -1.
type composerBox struct {
	x, w, top                           int
	rule, hints, badge, text, targetRow int
	rows                                int // of the text
	classic, composing                  bool
	draft                               string
	lines                               []string
	cursorRow, cursorCol                int
}

func (p *Page) composer(r render.Rect, t domain.Record, s page.Snapshot) composerBox {
	if p.composing != "" {
		b := newComposerBox(r, p.hubBuf.String(), p.hubBuf.Cursor(), true, classicHub(s))
		p.syncHubComposerWrap(b, s)
		return b
	}
	draft := p.hubDrafts[t.ID]
	b := newComposerBox(r, draft, len([]rune(draft)), false, classicHub(s))
	p.syncHubComposerWrap(b, s)
	return b
}

func (p *Page) syncHubComposerWrap(b composerBox, s page.Snapshot) {
	p.hubBuf.SetWrapMode(textedit.WrapInput)
	p.hubBuf.SetVisualLines(readlineVisualLines(s))
	if b.hasWidth() {
		p.hubBuf.SetWrapWidth(b.textW())
	}
}

// newComposerBox lays out the composer at the bottom of r. It is one line with the key hints
// above it, and grows for a draft. The classic style always has room for one.
func newComposerBox(r render.Rect, draft string, cursor int, composing, classic bool) composerBox {
	bottom := r.Y + r.H
	b := composerBox{
		x: r.X + 3, w: r.W - 4, top: bottom, rule: -1, hints: -1, badge: -1, text: -1, targetRow: -1,
		classic: classic, composing: composing, draft: draft,
	}
	if b.w < 6 || r.H < 3 {
		return b
	}
	b.lines, b.cursorRow, b.cursorCol = render.WrapInput(draft, cursor, b.textW())
	grown := classic || composing || draft != ""
	rule := r.H >= 6
	hints := !classic && !composing && (r.H >= 12 || !grown && r.H >= 8)
	fixed := 0
	for _, on := range []bool{rule, hints, grown, grown} {
		if on {
			fixed++
		}
	}
	b.rows = 1
	if grown {
		most := 4
		if r.H >= 24 {
			most = 5
		}
		b.rows = min(most, len(b.lines), max(1, r.H-fixed))
	}
	b.top = bottom - b.rows - fixed
	y := b.top
	take := func(on bool, at *int, n int) {
		if on {
			*at = y
			y += n
		}
	}
	take(rule, &b.rule, 1)
	take(hints, &b.hints, 1)
	take(grown, &b.badge, 1)
	take(true, &b.text, b.rows)
	take(grown, &b.targetRow, 1)
	return b
}

func (b composerBox) hasWidth() bool { return b.w >= 6 }

func (b composerBox) textW() int { return max(4, b.w-3) }

// above is the first line that the composer does not leave to the list.
func (b composerBox) above() int { return b.top }

// ruleRow is the line between the list and the composer, or -1.
func (b composerBox) ruleRow() int { return b.rule }

func (b composerBox) draw(c page.Canvas, hints []hubSpan, target string) {
	if b.text < 0 {
		return
	}
	pal, x, w, maxX := c.Palette, b.x, b.w, b.x+b.w
	if b.rule >= 0 {
		col := pal.Border
		if b.composing {
			col = pal.Focus
		}
		c.Screen.DrawHLine(x, b.rule, w, col, pal.Bg)
	}
	if b.hints >= 0 {
		drawSpans(c.Screen, x, b.hints, maxX, hints, pal.Bg)
	}
	from := b.text
	if b.badge >= 0 {
		from = b.badge
	}
	c.Screen.FillRect(render.Rect{X: x, Y: from, W: w, H: max(b.text+b.rows, b.targetRow+1) - from}, ' ', pal.Text, pal.Surface, 0)
	targetCol := pal.Cyan
	if strings.Contains(target, "(exited)") {
		targetCol = pal.Rose
	} else if strings.HasPrefix(target, "New ") {
		targetCol = pal.Amber
	}
	if b.badge < 0 {
		tx := c.Screen.DrawText(x, b.text, w, "> ", pal.Cyan, pal.Surface, vt.AttrBold)
		drawSpans(c.Screen, tx, b.text, maxX, []hubSpan{{"Message ", pal.Muted, 0}, {target, targetCol, 0}, {"…", pal.Muted, 0}}, pal.Surface)
		return
	}
	b.drawBadge(c)
	start := max(0, b.cursorRow-b.rows+1)
	if b.draft == "" {
		placeholder := "> Type prompt for agent… (m compose, shift+enter / alt+enter newline)"
		if !b.classic {
			placeholder = "> Type prompt for agent…"
		}
		c.Screen.DrawTruncated(x, b.text, w, placeholder, pal.Muted, pal.Surface, vt.AttrItalic)
		if b.composing {
			c.Screen.SetCursor(x+2, b.text, true)
		}
	} else {
		for i := range b.rows {
			pref := "  "
			if start+i == 0 {
				pref = "> "
			}
			c.Screen.DrawText(x, b.text+i, 2, pref, pal.Cyan, pal.Surface, vt.AttrBold)
			c.Screen.DrawTruncated(x+2, b.text+i, max(0, w-2), b.lines[start+i], pal.Text, pal.Surface, 0)
		}
		if b.composing {
			c.Screen.SetCursor(x+2+min(b.cursorCol, max(0, b.textW()-1)), b.text+b.cursorRow-start, true)
		}
	}
	tx := c.Screen.DrawText(x, b.targetRow, min(8, w), "Target: ", pal.Muted, pal.Surface, 0)
	c.Screen.DrawTruncated(tx, b.targetRow, max(0, maxX-tx), target, targetCol, pal.Surface, vt.AttrBold)
}

func (b composerBox) drawBadge(c page.Canvas) {
	pal, maxX := c.Palette, b.x+b.w
	label, fg, bg, hint, count := "NORMAL", pal.Cyan, pal.SurfaceHi, "m compose · W target", "draft (%d chars)"
	if b.hints >= 0 {
		hint = ""
	}
	if b.composing {
		label, fg, bg, hint, count = "INSERT · FOCUSED", pal.Bg, pal.Focus, "enter send · shift+enter / alt+enter newline · esc save draft", "%d chars"
	}
	if n := len([]rune(b.draft)); n > 0 {
		hint = joinParts(fmt.Sprintf(count, n), hint)
	}
	x := c.Screen.DrawBadge(b.x, b.badge, maxX, label, fg, bg, true) + 1
	c.Screen.DrawTruncated(x, b.badge, max(0, maxX-x), hint, pal.Muted, pal.Surface, 0)
}
