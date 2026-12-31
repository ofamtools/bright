package tasks

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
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

func (b composerBox) left() int  { return b.x }
func (b composerBox) width() int { return b.w }

func (b composerBox) hasWidth() bool { return b.w >= 6 }

func (b composerBox) textW() int { return max(4, b.w-3) }

// above is the first line that the composer does not leave to the list.
func (b composerBox) above() int { return b.top }

// ruleRow is the line between the list and the composer, or -1.
func (b composerBox) ruleRow() int { return b.rule }

// drawn hands out what the composer shows, and at which y.
func (b composerBox) drawn(hints []declarative.Word, target string, s page.Snapshot, draw func(y int, ground string, line *bar)) {
	if b.text < 0 {
		return
	}
	if b.rule >= 0 {
		tone := "border"
		if b.composing {
			tone = "focus"
		}
		draw(b.rule, "", newBar(b.w).text(strings.Repeat("─", b.w), tone, ""))
	}
	if b.hints >= 0 {
		draw(b.hints, "", newBar(b.w).words(hints...))
	}
	tone := "cyan"
	if strings.Contains(target, "(exited)") {
		tone = "rose"
	} else if strings.HasPrefix(target, "New ") {
		tone = "amber"
	}
	if b.badge < 0 {
		draw(b.text, "surface", newBar(b.w).text("> ", "cyan", "bold").text("Message ", "muted", "").text(target, tone, "").text("…", "muted", ""))
		return
	}
	draw(b.badge, "surface", b.badgeLine(s))
	start := max(0, b.cursorRow-b.rows+1)
	for i := range b.rows {
		line := newBar(b.w)
		if b.draft != "" {
			prefix := "  "
			if start+i == 0 {
				prefix = "> "
			}
			line.text(prefix, "cyan", "bold").text(b.lines[start+i], "text", "")
		} else if i == 0 {
			placeholder := "> Type prompt for agent…"
			if b.classic {
				placeholder += " (m compose, shift+enter / alt+enter newline)"
			}
			line.text(placeholder, "muted", "italic")
		}
		draw(b.text+i, "surface", line)
	}
	draw(b.targetRow, "surface", newBar(b.w).cut("Target: ", "muted", "").text(target, tone, "bold"))
}

// caret is where the draft is written.
func (b composerBox) caret() (x, y int, on bool) {
	if b.text < 0 || b.badge < 0 || !b.composing {
		return 0, 0, false
	}
	if b.draft == "" {
		return b.x + 2, b.text, true
	}
	return b.x + 2 + min(b.cursorCol, max(0, b.textW()-1)), b.text + b.cursorRow - max(0, b.cursorRow-b.rows+1), true
}

func (b composerBox) badgeLine(s page.Snapshot) *bar {
	label, tone, fill, count := "NORMAL", "cyan", "surfaceHi", "draft (%d chars)"
	hint := page.JoinHints(
		page.Hint("compose", page.ActionKeyIn(s, "task.hub_compose", "minor.page.tasks", "m")),
		page.Hint("target", page.ActionKeyIn(s, "task.hub_pick_target", "minor.page.tasks", "W")),
	)
	if b.hints >= 0 {
		hint = ""
	}
	if b.composing {
		label, tone, fill, count = "INSERT · FOCUSED", "bg", "focus", "%d chars"
		hint = page.JoinHints(
			page.Hint("send", "enter"),
			page.HintWith(" / ", "newline", "shift+enter", "alt+enter"),
			page.Hint("save draft", "esc"),
		)
	}
	if n := len([]rune(b.draft)); n > 0 {
		hint = joinParts(fmt.Sprintf(count, n), hint)
	}
	return newBar(b.w).chip(label, tone, fill).skip(1).text(hint, "muted", "")
}

func (p *Page) drawComposer(c page.Canvas, b composerBox, hints []declarative.Word, target string, s page.Snapshot) {
	b.drawn(hints, target, s, func(y int, ground string, line *bar) { p.drawBar(c, b.left(), y, b.width(), ground, line, s) })
	if x, y, on := b.caret(); on {
		c.Screen.SetCursor(x, y, true)
	}
}
