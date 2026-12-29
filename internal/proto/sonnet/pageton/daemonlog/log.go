// Package daemonlog is the streaming log page.
package daemonlog

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/logfeed"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/shell"
	"ofam.dev/o-term/vt"
)

const (
	logKept  = 400
	logEvery = 500 * time.Millisecond
)

var levelWords = []string{"· debug", "  info", "! WARN", "✗ ERROR"}

var floors = []struct {
	name string
	from logfeed.Level
}{{"all", logfeed.Debug}, {"info+", logfeed.Info}, {"warn+", logfeed.Warn}, {"errors", logfeed.Error}}

type daemonLog struct {
	toast   *kit.Toast
	beat    kit.Beat
	entries []logfeed.Entry
	next    int
	floor   int
	query   kit.Input
	typing  bool
	follow  bool
	// at is the sequence number under the cursor while not following, so new
	// lines never move the reader.
	at     int
	fresh  int
	detail bool
	top    kit.Cursor
}

// New is the streaming log page.
func New() proto.Component {
	toast := &kit.Toast{}
	l := &daemonLog{toast: toast, query: kit.NewInput(""), follow: true}
	for range 60 {
		l.append()
	}
	return shell.New(proto.KindPage, "Daemon log", "Read a live log: move up to pause it, filter with several words, open a line for its detail.", toast, l)
}

func (l *daemonLog) append() {
	l.entries = append(l.entries, logfeed.At(l.next))
	l.next++
	if len(l.entries) > logKept {
		l.entries = l.entries[len(l.entries)-logKept:]
	}
}

func (l *daemonLog) visible() []logfeed.Entry {
	terms := strings.Fields(strings.ToLower(l.query.Text()))
	var out []logfeed.Entry
	for _, e := range l.entries {
		if e.Level < floors[l.floor].from {
			continue
		}
		hay := strings.ToLower(e.Source + " " + e.Text + " " + levelWords[e.Level])
		if !slices.ContainsFunc(terms, func(t string) bool { return !strings.Contains(hay, t) }) {
			out = append(out, e)
		}
	}
	return out
}

// index is the cursor's row in rows: the newest while following, else the first
// line at or after the one the reader stopped on.
func (l *daemonLog) index(rows []logfeed.Entry) int {
	if !l.follow {
		for i, e := range rows {
			if e.Seq >= l.at {
				return i
			}
		}
	}
	return len(rows) - 1
}

func (l *daemonLog) move(to int) {
	rows := l.visible()
	if len(rows) == 0 {
		return
	}
	to = kit.Clamp(to, 0, len(rows)-1)
	l.follow, l.at = false, rows[to].Seq
}

func (l *daemonLog) resume() { l.follow, l.fresh = true, 0 }

func (l *daemonLog) Crumbs() []string { return []string{"Bright", "Daemon", "Log"} }
func (l *daemonLog) Typing() bool     { return l.typing }

func (l *daemonLog) State(p kit.Pen) (string, vt.Color) {
	if l.follow {
		return "● following", p.Pal().Emerald
	}
	return fmt.Sprintf("‖ paused +%d", l.fresh), p.Pal().Amber
}

func (l *daemonLog) Context() string {
	rows := l.visible()
	s := fmt.Sprintf("line %d of %d · %s", l.index(rows)+1, len(rows), floors[l.floor].name)
	if !l.query.Empty() {
		s += " · filter “" + l.query.Text() + "”"
	}
	return s
}

func (l *daemonLog) Keys() []proto.Hint {
	if l.typing {
		return kit.Hints("type", "words", "enter", "keep", "esc", "clear")
	}
	var keys []proto.Hint
	if l.detail || !l.query.Empty() {
		keys = kit.Hints("esc", "back")
	}
	keys = append(keys, kit.Hints("j/k", "move", "/", "filter", "1/2/3/4", "level", "enter", "detail")...)
	if l.follow {
		keys = append(keys, proto.Hint{Key: "f", Label: "pause"})
	} else {
		keys = append(keys, proto.Hint{Key: "f", Label: "follow"})
	}
	return append(keys, kit.Hints("g/G", "oldest/newest")...)
}

func (l *daemonLog) Handle(k keymap.Key) bool {
	if l.typing {
		switch k.Name {
		case "enter":
			l.typing = false
		case "esc":
			l.typing = false
			l.query.Clear()
		default:
			return l.query.Key(k)
		}
		return true
	}
	rows := l.visible()
	at := l.index(rows)
	switch k.Name {
	case "up", "k":
		l.move(at - 1)
	case "down", "j":
		l.move(at + 1)
	case "pgup":
		l.move(at - 10)
	case "pgdn":
		l.move(at + 10)
	case "g", "home":
		l.move(0)
	case "G", "end":
		l.resume()
	case "f":
		if l.follow {
			l.move(at)
		} else {
			l.resume()
		}
	case "1", "2", "3", "4":
		l.floor = int(k.Name[0] - '1')
	case "/":
		l.typing = true
	case "enter":
		if len(rows) > 0 {
			l.detail = !l.detail
			if l.detail {
				l.move(at)
			}
		}
	case "esc":
		switch {
		case l.detail:
			l.detail = false
		case !l.query.Empty():
			l.query.Clear()
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (l *daemonLog) Tick(now time.Time) bool {
	if !l.beat.Step(now, logEvery) {
		return false
	}
	l.append()
	if !l.follow {
		l.fresh++
	}
	return true
}

func (l *daemonLog) Body(p kit.Pen) {
	c := p.Pal()
	x := 0
	for i, f := range floors {
		label := fmt.Sprintf(" %d %s ", i+1, f.name)
		if i == l.floor {
			p.Block(x, 0, kit.Width(label), 1, c.SurfaceHi).Bold(0, 0, label, c.Text)
		} else {
			p.Put(x, 0, label, c.TextDim)
		}
		x += kit.Width(label) + 1
	}
	if l.typing || !l.query.Empty() {
		p.Put(x+1, 0, "/", c.Muted)
		l.query.Draw(p, x+3, 0, p.W()-x-3, l.typing, "words that must all match")
	}

	sourceW := 0
	if p.W() >= 66 {
		sourceW = 15
	}
	head := p.Sub(0, 2, p.W(), 1)
	head.Put(2, 0, "time", c.Muted)
	head.Put(16, 0, "level", c.Muted)
	if sourceW > 0 {
		head.Put(25, 0, "source", c.Muted)
		head.Put(25+sourceW+2, 0, "message", c.Muted)
	} else {
		head.Put(25, 0, "message", c.Muted)
	}

	h := p.H() - 3
	var sheet []string
	rows := l.visible()
	at := l.index(rows)
	if l.detail && at >= 0 {
		e := rows[at]
		sheet = append([]string{e.Source + " · " + e.Clock(), e.Text}, e.Detail...)
		h -= len(sheet) + 1
	}
	list := p.Sub(0, 3, p.W(), h)
	if len(rows) == 0 {
		shell.Empty(list, "No lines match", "esc clears the filter · 1 shows every level")
		return
	}
	l.top.Set(at)
	from, to := l.top.Window(len(rows), list.H())
	for y, e := range rows[from:to] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == at {
			row = list.Select(y, true)
			row.Put(0, 0, "▸", p.Focus())
		}
		fg := []vt.Color{c.Muted, c.TextDim, c.Amber, c.Rose}[e.Level]
		row.Put(2, 0, e.Clock(), c.TextDim)
		row.Cell(16, 0, 7, levelWords[e.Level], fg)
		msg := 25
		if sourceW > 0 {
			row.Cell(25, 0, sourceW, e.Source, c.TextDim)
			msg += sourceW + 2
		}
		row.Cell(msg, 0, row.W()-msg, e.Text, c.Text)
	}
	if sheet != nil {
		d := p.Sub(0, 3+h, p.W(), len(sheet)+1)
		d.Rule(0)
		for i, s := range sheet {
			fg := c.TextDim
			if i == 1 {
				fg = c.Text
			}
			d.Put(2, i+1, s, fg)
		}
	}
}
