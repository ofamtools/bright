// Package messages is the question about the messages that wait for a pane: send them, or let
// them wait. No key that is pressed by accident can send, and the window stays open until
// what was okayed is really sent. How it looks is in view.json.
package messages

import (
	_ "embed"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// Options is what to ask. Unsent is the user's text in the pane's input box, and Unsure means
// that nobody knows if there is some.
type Options struct {
	PaneID, Pane, Runs string
	Shell, Nowhere     bool
	Messages           []domain.Record
	Unsent             string
	Unsure             bool
	Accent             vt.Color
	Opened             time.Time
	Held, Flagged      map[string]string
}

// The answers. Only Wait, Edit and Done close the question.
type (
	Send struct {
		Messages []domain.Record
		Now      bool
	}
	Wait       struct{}
	Move       struct{ Message domain.Record }
	Done       struct{ Sent int }
	Edit       struct{ Message domain.Record }
	Drop       struct{ Message domain.Record }
	ResolveBox struct{ Message domain.Record }
)

const settleTime = 500 * time.Millisecond

type row struct {
	rec  domain.Record
	send bool
}

type Page struct {
	host           *declarative.Host
	ask            Options
	rows           []row
	reading, bad   bool
	top, last      int
	said           string
	innerW, innerH int
}

var (
	text  = declarative.Text
	toned = declarative.Toned
	flag  = declarative.Flag
)

func Spec(ask Options) page.Spec {
	return page.Spec{New: func() page.Page { return newPage(ask) }, Keys: keys()}
}

func newPage(ask Options) *Page {
	p := &Page{ask: ask}
	for _, rec := range ask.Messages {
		p.rows = append(p.rows, row{rec: rec, send: ask.Held[rec.ID] == "" && !gone(rec)})
	}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, Stays: true, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{"hit": p.paintHit},
	})
	return p
}

func gone(rec domain.Record) bool { return rec.StringProp("state") == domain.MessageSent }

func live(s page.Snapshot, rec domain.Record) domain.Record {
	if s != nil {
		if now, ok := s.Record(rec.Ref()); ok {
			return now
		}
	}
	return rec
}

func keys() (out []page.Key) {
	for _, k := range [][2]string{
		{"space", "check"}, {"s", "send"}, {"n", "now"}, {"f", "resolve_box"}, {"t", "move"}, {"w", "wait"},
		{"esc", "wait"}, {"q", "wait"}, {"e", "edit"}, {"x", "drop"},
	} {
		out = append(out, page.Key{Name: k[0], Mode: "normal", Intent: page.Command{Name: k[1]}})
	}
	return out
}

func (p *Page) current() (int, row, bool) {
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.rows) {
		return i, p.rows[i], true
	}
	return 0, row{}, false
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Cursor.HasViewport, f.Cursor.InHistory = false, false
	f.Guards = map[string]string{"dialog": "messages"}
	if p.reading {
		f.Cursor = page.Cursor{At: p.top, Size: p.last + 1, RowHeight: 1}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.innerW, p.innerH = max(0, c.Area.W-4), max(0, c.Area.H-2)
	p.host.Draw(c, s)
	if accent := p.ask.Accent; accent != 0 && accent != c.Palette.Amber {
		c.Screen.DrawBox(c.Area, accent, c.Palette.Surface, false)
		c.Screen.DrawBadge(c.Area.X+2, c.Area.Y+1, c.Area.X+c.Area.W-2, "✉ SEND OR WAIT", c.Palette.Bg, accent, true)
	}
}

func (p *Page) paintHit(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.rows) {
		return
	}
	id := p.rows[at.Line].rec.ID
	at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "modal", Kind: "message", ID: id, Index: at.Line})
	at.Canvas.Screen.AddHit(render.HitZone{Rect: render.Rect{X: at.Rect.X + 2, Y: at.Rect.Y, W: 3, H: 1}, Scope: "modal", Kind: "message", ID: id, Index: at.Line, Sub: 1})
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.innerW, p.innerH = max(0, in.W-4), max(0, in.H-2)
	case page.Select:
		if p.reading {
			p.top = max(0, min(in.Index, p.last))
			return nil, true
		}
		p.top = 0
	case page.Click:
		if in.Kind == "message" && in.Index >= 0 && in.Index < len(p.rows) {
			p.host.Focus(p.rows[in.Index].rec.ID)
			p.top = 0
			if in.Sub == 1 {
				p.check()
			}
		}
		return nil, true
	case page.Wheel:
		if p.reading {
			p.top = max(0, p.top+in.Delta)
		}
		return nil, true
	case page.Command:
		switch in.Name {
		case "said", "failed":
			p.said, p.bad = in.Arg, in.Name == "failed"
			if p.bad {
				for i, r := range p.rows {
					if !gone(r.rec) {
						p.rows[i].rec = live(s, r.rec)
					}
				}
			}
			return nil, true
		case "settle":
			return p.settle(s), true
		}
		return p.command(in.Name, s), true
	}
	return nil, false
}

func (p *Page) check() {
	if at, cur, ok := p.current(); ok && !gone(cur.rec) {
		p.rows[at].send = !p.rows[at].send
	}
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	p.said, p.bad = "", false
	at, cur, ok := p.current()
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
		if p.ask.Nowhere {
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
	case "resolve_box":
		if ok && !gone(live(s, cur.rec)) && !p.ask.Nowhere {
			return answer(ResolveBox{Message: cur.rec})
		}
	case "drop":
		if !ok {
			return nil
		}
		p.rows, p.reading = append(p.rows[:at:at], p.rows[at+1:]...), false
		out := []page.Effect{page.Result{Value: Drop{Message: live(s, cur.rec)}}}
		if len(p.rows) == 0 {
			out = append(out, answer(Wait{})...)
		}
		return out
	}
	return nil
}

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

func (p *Page) read(s page.Snapshot) declarative.Reading {
	now, fromW := time.Time{}, 0
	if s != nil {
		now = s.Now()
	}
	for _, r := range p.rows {
		fromW = max(fromW, render.StringWidth(r.rec.StringProp("from")))
	}
	fromW = min(fromW, max(8, p.innerW/4))
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(s) }}
	for _, r := range p.rows {
		out.Lines = append(out.Lines, declarative.Line{
			Key: r.rec.ID, Record: r.rec,
			Values: func() []value.Field {
				rec := live(s, r.rec)
				box, boxTone, state, stateTone := "[ ]", "muted", "waits", "muted"
				if r.send {
					box, boxTone = "[x]", "emerald"
				}
				switch {
				case gone(r.rec):
					box, boxTone, state = " ! ", "amber", "flagged"
				case gone(rec):
					box, boxTone, state, stateTone = " ✓ ", "emerald", "sent", "emerald"
				case rec.StringProp("state") == domain.MessageApproved:
					state, stateTone = "okayed", "amber"
				}
				return []value.Field{
					toned("box", box, boxTone), toned("state", state, stateTone),
					text("from", render.Truncate(domain.FirstLine(rec.StringProp("from")), fromW)),
					{Name: "fromW", Value: value.IntOf(fromW)},
					text("text", domain.FirstLine(p.text(rec))),
					text("age", fmt.Sprintf("%4s", domain.ShortAge(now.Sub(rec.CreatedAt)))),
				}
			},
		})
	}
	return out
}

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	w := max(10, p.innerW)
	hints := p.hints(s, w)
	good, warn, said, noteLines := p.notes(s, w)
	rowsH := min(len(p.rows), max(1, (p.innerH-4-len(hints)-noteLines-1)/2))
	bodyH, body := p.innerH-4-len(hints)-noteLines-rowsH, ""
	if _, cur, ok := p.current(); ok && bodyH > 0 {
		body = p.bodyText(cur.rec, max(4, w-2), bodyH, s)
	}
	return []value.Field{
		text("title", p.title(s)), text("runs", p.ask.Runs), flag("warnRuns", p.ask.Shell || p.ask.Nowhere),
		flag("hasBody", body != ""), text("body", body),
		flag("hasNotes", noteLines > 0), text("noteGood", good), text("noteWarn", warn),
		text("said", said), flag("bad", p.bad), text("hints", strings.Join(hints, "\n")),
	}
}

func (p *Page) title(s page.Snapshot) string {
	n := 0
	for _, r := range p.rows {
		if !gone(live(s, r.rec)) {
			n++
		}
	}
	t := fmt.Sprintf("%d messages are waiting for %s", n, p.ask.Pane)
	if n == 1 {
		t = "1 message is waiting for " + p.ask.Pane
	}
	if sent := len(p.rows) - n; n == 0 {
		return fmt.Sprintf("%d flagged for %s", sent, p.ask.Pane)
	} else if sent > 0 {
		t += fmt.Sprintf(" · %d sent", sent)
	}
	return t
}

func (p *Page) hints(s page.Snapshot, w int) []string {
	keys := []string{"s send when free", "n type it in now", "t another pane", "w keep waiting", "x delete", "enter read", "space check", "e edit"}
	if !p.ask.Nowhere && (p.ask.Unsent != "" || p.ask.Unsure) {
		keys = append([]string{"f edit/clear box"}, keys...)
	}
	_, cur, _ := p.current()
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
		if longer := lines[len(lines)-1] + " · " + key; render.StringWidth(longer) <= w {
			lines[len(lines)-1] = longer
		} else {
			lines = append(lines, key)
		}
	}
	return lines
}

func (p *Page) notes(s page.Snapshot, w int) (good, warn, said string, count int) {
	var gl, wl, sl []string
	add := func(dst *[]string, s string) { *dst = append(*dst, render.Wrap(s, w)...) }
	_, cur, _ := p.current()
	rec := live(s, cur.rec)
	waitsFor := rec.StringProp("note")
	paneOf := func() string {
		if id := rec.StringProp("paneId"); id != p.ask.PaneID {
			return s.PaneTitle(id)
		}
		return p.ask.Pane
	}
	switch state := rec.StringProp("state"); {
	case p.ask.Flagged[rec.ID] != "":
		add(&wl, "Flagged: "+p.ask.Flagged[rec.ID])
	case state == domain.MessageSent:
		add(&gl, "Sent to "+paneOf()+".")
	case state == domain.MessageApproved:
		add(&wl, "Not sent yet. It has your okay for "+paneOf()+". "+waitsFor+".")
	case p.ask.Held[rec.ID] != "":
		add(&wl, "Held: "+p.ask.Held[rec.ID])
	case waitsFor != "":
		add(&wl, waitsFor+".")
	}
	if !gone(rec) && rec.StringProp("paneId") == p.ask.PaneID && !p.ask.Nowhere {
		if p.ask.Unsent != "" {
			wl = append(wl, render.Truncate("Your unsent text stays: “"+domain.FirstLine(p.ask.Unsent)+"”", w))
			add(&wl, "Press f or s to edit, delete, or combine it and send.")
		} else if p.ask.Unsure {
			add(&wl, "Unsent text may be in the input box. Press f or s to edit, clear, or combine and send.")
		}
		if p.ask.Shell {
			add(&wl, "The shell would run this text as a command. Press t to choose an agent.")
		}
	}
	if p.said != "" {
		add(&sl, p.said)
	}
	return strings.Join(gl, "\n"), strings.Join(wl, "\n"), strings.Join(sl, "\n"), len(gl) + len(wl) + len(sl)
}

func (p *Page) text(rec domain.Record) string {
	t := rec.StringProp("text")
	if p.ask.Held[rec.ID] != "" || p.ask.Flagged[rec.ID] != "" {
		return domain.HideSecrets(t)
	}
	return t
}

func (p *Page) bodyText(rec domain.Record, w, h int, s page.Snapshot) string {
	lines := render.Wrap(strings.ReplaceAll(domain.ShowControls(p.text(rec)), "\t", "    "), w)
	p.last = max(0, len(lines)-h)
	if !p.reading {
		p.top = 0
	}
	p.top = max(0, min(p.top, p.last))
	vis := make([]string, min(h, max(0, len(lines)-p.top)))
	readKey := page.CommandKey(s, "messages", "read", 0, "enter")
	for i := range vis {
		vis[i] = lines[p.top+i]
		if i == h-1 && p.top+h < len(lines) {
			more := fmt.Sprintf("… %d more lines", len(lines)-p.top-h+1)
			if !p.reading {
				more = page.JoinHints(more, page.Hint("to read", readKey))
			}
			vis[i] = more
		}
	}
	if len(vis) == 0 {
		vis = []string{" "} // no text is still one line high
	}
	return strings.Join(vis, "\n") + strings.Repeat("\n", h-len(vis))
}
