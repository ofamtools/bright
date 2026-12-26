// Package messages is the question about the messages that wait for a pane: send them, or let
// them wait. No key that is pressed by accident can send, and the window stays open until
// what was okayed is really sent.
package messages

import (
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/vt"
)

// Options is what to ask. Unsent is the user's text in the pane's input box, and Unsure means
// that nobody knows if there is some.
type Options struct {
	PaneID   string
	Pane     string
	Runs     string // what runs in the pane, in words
	Shell    bool   // only a shell runs there, which would run a text as a command
	Nowhere  bool   // the pane has ended or is not chosen yet
	Messages []domain.Record
	Unsent   string
	Unsure   bool
	Accent   vt.Color
	Opened   time.Time
	// Held and Flagged are the user's reasons to look at a message, by its id. A flagged
	// message that was sent is only here to be read.
	Held, Flagged map[string]string
}

// The answers. Only Wait, Edit and Done close the question.
type (
	// Send is the okay for these messages. Now means that the input box is empty.
	Send struct {
		Messages []domain.Record
		Now      bool
	}
	Wait struct{}
	// Move asks for another pane.
	Move struct{ Message domain.Record }
	// Done comes when all that was okayed is sent.
	Done struct{ Sent int }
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
	last    int // the highest top, as last drawn
	said    string
	bad     bool // what was said is a problem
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

// live is a message as it is now: it can be sent while the window is open.
func live(s page.Snapshot, rec domain.Record) domain.Record {
	if now, ok := s.Record(rec.Ref()); ok {
		return now
	}
	return rec
}

func (p *Page) waiting(s page.Snapshot) int {
	n := 0
	for _, r := range p.rows {
		if !gone(live(s, r.rec)) {
			n++
		}
	}
	return n
}

func keys() []page.Key {
	var rows []page.Key
	for _, k := range [][2]string{
		{"space", "check"}, {"s", "send"}, {"n", "now"}, {"t", "move"}, {"w", "wait"}, {"esc", "wait"}, {"q", "wait"},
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
	if p.reading { // j, k and the other motions scroll the text
		f.Cursor = page.Cursor{At: p.top, Size: p.last + 1, RowHeight: 1}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
		if p.reading {
			p.top = max(0, min(in.Index, p.last))
			break
		}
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
		switch in.Name {
		case "said", "failed":
			p.said, p.bad = in.Arg, in.Name == "failed"
			if p.bad { // the text can have changed: show it, so that the user can read it again
				for i, r := range p.rows {
					if !gone(r.rec) {
						p.rows[i].rec = live(s, r.rec)
					}
				}
			}
			return nil
		case "settle":
			return p.settle(s)
		}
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
	p.said, p.bad = "", false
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
			p.said, p.bad = "The window had just opened. Press the key again to send.", true
			return nil
		}
		if p.ask.Nowhere { // there is nowhere to send it yet
			return p.command("move", s)
		}
		send := Send{Now: name == "now"}
		for _, r := range p.rows {
			if r.send && !gone(live(s, r.rec)) {
				send.Messages = append(send.Messages, r.rec)
			}
		}
		if len(send.Messages) > 0 {
			return []page.Effect{page.Result{Value: send}}
		}
		p.said, p.bad = "Nothing is checked. Press space on a message first.", true
	case "move":
		if ok && !gone(live(s, cur.rec)) {
			return []page.Effect{page.Result{Value: Move{Message: cur.rec}}}
		}
	case "edit":
		if ok && !gone(live(s, cur.rec)) {
			return answer(Edit{Message: cur.rec})
		}
	case "drop":
		if !ok {
			return nil
		}
		at := p.list.At(len(p.rows))
		p.rows = append(p.rows[:at:at], p.rows[at+1:]...)
		p.reading = false
		out := []page.Effect{page.Result{Value: Drop{Message: live(s, cur.rec)}}}
		if len(p.rows) == 0 {
			// The answer to the drop comes first, then the question has nothing left to ask.
			out = append(out, answer(Wait{})...)
		}
		return out
	}
	return nil
}

// settle closes the window once every message in it is sent. Until then it stays, so that the
// user sees what a message waits for.
func (p *Page) settle(s page.Snapshot) []page.Effect {
	sent := 0
	for _, r := range p.rows {
		if !gone(r.rec) && gone(live(s, r.rec)) {
			sent++
		}
	}
	if sent == 0 || sent < len(p.rows) {
		return nil
	}
	return answer(Done{Sent: sent})
}

func answer(v any) []page.Effect { return []page.Effect{page.Close{}, page.Result{Value: v}} }
