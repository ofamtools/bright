// Package messages is the question about the messages that wait for a pane: send them, or let
// them wait. No key that is pressed by accident can send.
package messages

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"
)

// Options is what to ask. Unsent is the user's text in the pane's input box, and Unsure means
// that nobody knows if there is some.
type Options struct {
	Pane     string
	Messages []domain.Record
	Unsent   string
	Unsure   bool
	Accent   vt.Color
	Opened   time.Time
	// Held and Flagged are the user's reasons to look at a message, by its id. A flagged
	// message that was sent is only here to be read.
	Held, Flagged map[string]string
}

// The answers. All of them but Drop close the question.
type (
	// Send is the okay for these messages. Now means that the input box is empty.
	Send struct {
		Messages []domain.Record
		Now      bool
	}
	Wait struct{}
	Edit struct{ Message domain.Record }
	Drop struct{ Message domain.Record }
)

// settleTime is how long sending is off: a key can be on its way when the question opens.
const settleTime = 500 * time.Millisecond

type row struct {
	rec  domain.Record
	send bool
}

type Page struct {
	ask     Options
	rows    []row
	list    list.List
	reading bool
	top     int // first visible line of the text that is read
	early   bool
	none    bool // send was pressed without a check mark
}

func Spec(ask Options) page.Spec {
	return page.Spec{New: func() page.Page { return newPage(ask) }, Keys: keys()}
}

func newPage(ask Options) *Page {
	p := &Page{ask: ask}
	for _, rec := range ask.Messages {
		// What was held needs its own check mark, so it never goes along with the others.
		p.rows = append(p.rows, row{rec: rec, send: ask.Held[rec.ID] == "" && !gone(rec)})
	}
	return p
}

// gone is true for a message that was already sent.
func gone(rec domain.Record) bool { return rec.StringProp("state") == domain.MessageSent }

func (p *Page) waiting() int {
	n := 0
	for _, r := range p.rows {
		if !gone(r.rec) {
			n++
		}
	}
	return n
}

func keys() []page.Key {
	var rows []page.Key
	for _, k := range [][2]string{
		{"space", "check"}, {"s", "send"}, {"n", "now"}, {"w", "wait"}, {"esc", "wait"}, {"q", "wait"},
		{"enter", "read"}, {"e", "edit"}, {"x", "drop"},
	} {
		rows = append(rows, page.Key{Name: k[0], Mode: "normal", Intent: page.Command{Name: k[1]}})
	}
	return rows
}

func (p *Page) current() (row, bool) {
	if len(p.rows) == 0 {
		return row{}, false
	}
	return p.rows[p.list.At(len(p.rows))], true
}

func (p *Page) Facts(_ page.Snapshot) page.Facts {
	f := page.Facts{Cursor: page.Cursor{At: p.list.At(len(p.rows)), Size: len(p.rows), RowHeight: 1}}
	if r, ok := p.current(); ok {
		f.Focused, f.HasFocused = r.rec, true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
		p.list.Select(in.Index, len(p.rows))
		p.top = 0
	case page.Click:
		if in.Kind == "message" {
			p.list.Select(in.Index, len(p.rows))
			p.top = 0
			if in.Sub == 1 {
				p.check()
			}
		}
	case page.Wheel:
		if p.reading {
			p.top = max(0, p.top+in.Delta)
		}
	case page.Command:
		return p.command(in.Name, s)
	}
	return nil
}

func (p *Page) check() {
	if cur, ok := p.current(); ok && !gone(cur.rec) {
		at := p.list.At(len(p.rows))
		p.rows[at].send = !p.rows[at].send
	}
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	p.early, p.none = false, false
	cur, ok := p.current()
	switch name {
	case "wait":
		if p.reading {
			p.reading = false
			return nil
		}
		return answer(Wait{})
	case "check":
		p.check()
	case "read":
		p.reading, p.top = !p.reading, 0
	case "send", "now":
		if s.Now().Sub(p.ask.Opened) < settleTime {
			p.early = true
			return nil
		}
		send := Send{Now: name == "now"}
		for _, r := range p.rows {
			if r.send {
				send.Messages = append(send.Messages, r.rec)
			}
		}
		if len(send.Messages) > 0 {
			return answer(send)
		}
		p.none = p.waiting() > 0
	case "edit":
		if ok && !gone(cur.rec) {
			return answer(Edit{Message: cur.rec})
		}
	case "drop":
		if !ok {
			return nil
		}
		at := p.list.At(len(p.rows))
		p.rows = append(p.rows[:at:at], p.rows[at+1:]...)
		out := []page.Effect{page.Result{Value: Drop{Message: cur.rec}}}
		if len(p.rows) == 0 {
			// The answer to the drop comes first, then the question has nothing left to ask.
			out = append(out, answer(Wait{})...)
		}
		return out
	}
	return nil
}

func answer(v any) []page.Effect { return []page.Effect{page.Close{}, page.Result{Value: v}} }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	screen, box, pal := c.Screen, c.Area, c.Palette
	accent := p.ask.Accent
	screen.DrawBox(box, accent, pal.Surface, true)
	x, w := box.X+2, box.W-4
	y, footer := box.Y+1, box.Y+box.H-2

	title := p.title()
	tx := screen.DrawBadge(x, y, x+w, "✉ SEND OR WAIT", pal.Bg, accent, true) + 2
	screen.DrawTruncated(tx, y, max(0, x+w-tx), title, pal.Text, pal.Surface, vt.AttrBold)
	y += 2

	notes := p.notes(w)
	rowsH := min(len(p.rows), max(1, (footer-y-len(notes)-2)/2))
	p.list.Settle(len(p.rows), rowsH)
	p.drawRows(c, render.Rect{X: x, Y: y, W: w, H: rowsH}, s.Now())
	y += rowsH + 1

	bodyH := footer - 1 - len(notes) - y
	if cur, ok := p.current(); ok && bodyH > 0 {
		p.drawText(c, render.Rect{X: x, Y: y, W: w, H: bodyH}, cur.rec)
	}
	for i, line := range notes {
		screen.DrawTruncated(x, footer-len(notes)+i, w, line, pal.Amber, pal.Surface, 0)
	}
	hint := "s send · w wait · space check · enter read · e edit · x drop · n now"
	if cur, ok := p.current(); ok && gone(cur.rec) {
		hint = "already sent · x take it off this list · enter read · esc close"
	}
	if p.none {
		hint = "Nothing is checked. Press space on a message first."
	} else if p.early {
		hint = "The question had just opened. Press s again to send."
	} else if p.reading {
		hint = "wheel scroll · enter or esc back · s send · w wait"
	}
	screen.DrawTruncated(x, footer, w, hint, pal.Muted, pal.Surface, 0)
}

func (p *Page) title() string {
	n := p.waiting()
	title := fmt.Sprintf("%d messages are waiting for %s", n, p.ask.Pane)
	if n == 1 {
		title = "1 message is waiting for " + p.ask.Pane
	}
	if sent := len(p.rows) - n; n == 0 {
		title = fmt.Sprintf("%d flagged for %s", sent, p.ask.Pane)
	} else if sent > 0 {
		title += fmt.Sprintf(" · %d flagged", sent)
	}
	return title
}

// notes says why to look at this message, or else why one can still wait after the okay.
func (p *Page) notes(w int) []string {
	cur, _ := p.current()
	if why := p.ask.Held[cur.rec.ID]; why != "" {
		return []string{render.Truncate("Held: "+why, w)}
	}
	if why := p.ask.Flagged[cur.rec.ID]; why != "" {
		return []string{render.Truncate("Flagged: "+why, w)}
	}
	switch {
	case p.ask.Unsent != "":
		return []string{
			render.Truncate("Your unsent text stays: “"+domain.FirstLine(p.ask.Unsent)+"”", w),
			"The messages go after you send or clear it.",
		}
	case p.ask.Unsure:
		return []string{"Bright is not sure that the input box is empty.", "The messages go when it is, or press n to send now if you know it is."}
	}
	return nil
}

func (p *Page) drawRows(c page.Canvas, r render.Rect, now time.Time) {
	pal := c.Palette
	fromW := 0
	for _, row := range p.rows {
		fromW = max(fromW, render.StringWidth(row.rec.StringProp("from")))
	}
	fromW = min(fromW, max(8, r.W/4))
	const ageW = 4
	top, at := p.list.Top(), p.list.At(len(p.rows))
	for i := top; i < min(len(p.rows), top+r.H); i++ {
		rec, y, bg := p.rows[i].rec, r.Y+i-top, pal.Surface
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
		if gone(rec) {
			box, boxFG = " ! ", pal.Amber
		}
		c.Screen.DrawText(r.X+2, y, 3, box, boxFG, bg, vt.AttrBold)
		textX := r.X + 6 + fromW + 2
		ageX := r.X + r.W - ageW
		c.Screen.DrawTruncated(r.X+6, y, fromW, domain.FirstLine(rec.StringProp("from")), pal.Cyan, bg, 0)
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

// drawText shows the whole text of a message, or its start.
func (p *Page) drawText(c page.Canvas, r render.Rect, rec domain.Record) {
	pal := c.Palette
	lines := render.Wrap(strings.ReplaceAll(domain.ShowControls(p.text(rec)), "\t", "    "), r.W-2)
	if rec.StringProp("state") == domain.MessageApproved {
		lines = append([]string{"(It has your okay and goes by itself.)", ""}, lines...)
	}
	if !p.reading {
		p.top = 0
	}
	p.top = max(0, min(p.top, len(lines)-r.H))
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
