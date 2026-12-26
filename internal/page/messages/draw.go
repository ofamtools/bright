package messages

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	screen, box, pal := c.Screen, c.Area, c.Palette
	accent := p.ask.Accent
	screen.DrawBox(box, accent, pal.Surface, true)
	x, w := box.X+2, box.W-4
	y, footer := box.Y+1, box.Y+box.H-2

	tx := screen.DrawBadge(x, y, x+w, "✉ SEND OR WAIT", pal.Bg, accent, true) + 2
	screen.DrawTruncated(tx, y, max(0, x+w-tx), p.title(s), pal.Text, pal.Surface, vt.AttrBold)
	y++
	runsFG := pal.TextDim
	if p.ask.Shell || p.ask.Nowhere {
		runsFG = pal.Amber
	}
	screen.DrawTruncated(x, y, w, p.ask.Runs, runsFG, pal.Surface, 0)
	y += 2

	notes := p.notes(s, w)
	hints := p.hints(s, w)
	footer -= len(hints) - 1
	rowsH := min(len(p.rows), max(1, (footer-y-len(notes)-2)/2))
	p.list.Settle(len(p.rows), rowsH)
	p.drawRows(c, render.Rect{X: x, Y: y, W: w, H: rowsH}, s)
	y += rowsH + 1

	bodyH := footer - 1 - len(notes) - y
	if cur, ok := p.current(); ok && bodyH > 0 {
		p.drawText(c, render.Rect{X: x, Y: y, W: w, H: bodyH}, cur.rec)
	}
	for i, line := range notes {
		screen.DrawTruncated(x, footer-len(notes)+i, w, line.text, line.color(pal), pal.Surface, line.attr)
	}
	for i, hint := range hints {
		screen.DrawTruncated(x, footer+i, w, hint, pal.Muted, pal.Surface, 0)
	}
}

func (p *Page) title(s page.Snapshot) string {
	n := p.waiting(s)
	title := fmt.Sprintf("%d messages are waiting for %s", n, p.ask.Pane)
	if n == 1 {
		title = "1 message is waiting for " + p.ask.Pane
	}
	if sent := len(p.rows) - n; n == 0 {
		title = fmt.Sprintf("%d flagged for %s", sent, p.ask.Pane)
	} else if sent > 0 {
		title += fmt.Sprintf(" · %d sent", sent)
	}
	return title
}

// hints breaks between the keys, so that no key is cut off.
func (p *Page) hints(s page.Snapshot, w int) []string {
	keys := []string{"s send when free", "n type it in now", "t another pane", "w keep waiting", "x delete", "enter read", "space check", "e edit"}
	cur, _ := p.current()
	switch {
	case gone(live(s, cur.rec)):
		keys = []string{"already sent", "x take it off this list", "enter read", "esc close"}
	case p.reading:
		keys = []string{"j k scroll", "enter or esc back", "s send when free", "n type it in now", "t another pane"}
	case p.ask.Nowhere:
		keys = []string{"t choose a pane", "w keep waiting", "x delete", "enter read", "e edit"}
	}
	lines := []string{keys[0]}
	for _, key := range keys[1:] {
		at := len(lines) - 1
		if longer := lines[at] + " · " + key; render.StringWidth(longer) <= w {
			lines[at] = longer
		} else {
			lines = append(lines, key)
		}
	}
	return lines
}

type note struct {
	text  string
	color func(render.Palette) vt.Color
	attr  vt.Attr
}

func amber(pal render.Palette) vt.Color   { return pal.Amber }
func emerald(pal render.Palette) vt.Color { return pal.Emerald }

// notes says what became of the message, or why to look at it, and what the last key did.
func (p *Page) notes(s page.Snapshot, w int) []note {
	var out []note
	add := func(color func(render.Palette) vt.Color, text string) {
		for _, line := range render.Wrap(text, w) {
			out = append(out, note{text: line, color: color})
		}
	}
	cur, _ := p.current()
	rec := live(s, cur.rec)
	waitsFor := rec.StringProp("note")
	switch state := rec.StringProp("state"); {
	case p.ask.Flagged[rec.ID] != "":
		add(amber, "Flagged: "+p.ask.Flagged[rec.ID])
	case state == domain.MessageSent:
		add(emerald, "Sent to "+p.paneOf(s, rec)+".")
	case state == domain.MessageApproved:
		add(amber, "Not sent yet. It has your okay for "+p.paneOf(s, rec)+". "+waitsFor+".")
	case p.ask.Held[rec.ID] != "":
		add(amber, "Held: "+p.ask.Held[rec.ID])
	case waitsFor != "":
		add(amber, waitsFor+".")
	}
	if !gone(rec) && rec.StringProp("paneId") == p.ask.PaneID && !p.ask.Nowhere {
		switch {
		case p.ask.Unsent != "":
			out = append(out, note{text: render.Truncate("Your unsent text stays: “"+domain.FirstLine(p.ask.Unsent)+"”", w), color: amber})
			add(amber, "The messages go after you send or clear it.")
		case p.ask.Unsure:
			add(amber, "Look at the pane first: if nothing is typed there, press n.")
		}
		if p.ask.Shell {
			add(amber, "The shell would run this text as a command. Press t to choose an agent.")
		}
	}
	if p.said != "" {
		color := emerald
		if p.bad {
			color = amber
		}
		add(color, p.said)
		out[len(out)-1].attr = vt.AttrBold
	}
	return out
}

func (p *Page) paneOf(s page.Snapshot, rec domain.Record) string {
	if id := rec.StringProp("paneId"); id != p.ask.PaneID {
		return s.PaneTitle(id)
	}
	return p.ask.Pane
}

func (p *Page) drawRows(c page.Canvas, r render.Rect, s page.Snapshot) {
	pal, now := c.Palette, s.Now()
	fromW := 0
	for _, row := range p.rows {
		fromW = max(fromW, render.StringWidth(row.rec.StringProp("from")))
	}
	fromW = min(fromW, max(8, r.W/4))
	const ageW, stateW = 4, 8
	top, at := p.list.Top(), p.list.At(len(p.rows))
	for i := top; i < min(len(p.rows), top+r.H); i++ {
		rec, y, bg := live(s, p.rows[i].rec), r.Y+i-top, pal.Surface
		if i == at {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
		if i == at {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		box, boxFG := "[ ]", pal.Muted
		if p.rows[i].send {
			box, boxFG = "[x]", pal.Emerald
		}
		state, stateFG := "waits", pal.Muted
		switch {
		case gone(p.rows[i].rec):
			box, boxFG, state = " ! ", pal.Amber, "flagged"
		case gone(rec):
			box, boxFG, state, stateFG = " ✓ ", pal.Emerald, "sent", pal.Emerald
		case rec.StringProp("state") == domain.MessageApproved:
			state, stateFG = "okayed", pal.Amber
		}
		stateX := r.X + 6
		fromX := stateX + stateW
		textX := fromX + fromW + 2
		ageX := r.X + r.W - ageW
		c.Screen.DrawText(r.X+2, y, 3, box, boxFG, bg, vt.AttrBold)
		c.Screen.DrawTruncated(stateX, y, stateW, state, stateFG, bg, 0)
		c.Screen.DrawTruncated(fromX, y, fromW, domain.FirstLine(rec.StringProp("from")), pal.Cyan, bg, 0)
		c.Screen.DrawTruncated(textX, y, max(0, ageX-1-textX), domain.FirstLine(p.text(rec)), pal.Text, bg, 0)
		c.Screen.DrawTruncated(ageX, y, ageW, fmt.Sprintf("%*s", ageW, domain.ShortAge(now.Sub(rec.CreatedAt))), pal.Muted, bg, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: y, W: r.W, H: 1}, Scope: "modal", Kind: "message", ID: rec.ID, Index: i})
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X + 2, Y: y, W: 3, H: 1}, Scope: "modal", Kind: "message", ID: rec.ID, Index: i, Sub: 1})
	}
}

// text hides secrets. What is sent is the original.
func (p *Page) text(rec domain.Record) string {
	text := rec.StringProp("text")
	if p.ask.Held[rec.ID] != "" || p.ask.Flagged[rec.ID] != "" {
		return domain.HideSecrets(text)
	}
	return text
}

// drawText shows the whole text of a message, or its start. It is the text that was there when
// the window opened, because the okay is for what the user read.
func (p *Page) drawText(c page.Canvas, r render.Rect, rec domain.Record) {
	pal := c.Palette
	lines := render.Wrap(strings.ReplaceAll(domain.ShowControls(p.text(rec)), "\t", "    "), r.W-2)
	p.last = max(0, len(lines)-r.H)
	if !p.reading {
		p.top = 0
	}
	p.top = max(0, min(p.top, p.last))
	c.Screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	for i := range min(r.H, len(lines)-p.top) {
		text := lines[p.top+i]
		if i == r.H-1 && p.top+r.H < len(lines) {
			text = fmt.Sprintf("… %d more lines", len(lines)-p.top-r.H+1)
			if !p.reading {
				text += " · enter to read"
			}
		}
		c.Screen.DrawTruncated(r.X+1, r.Y+i, r.W-2, text, pal.TextDim, pal.Bg, 0)
	}
}
