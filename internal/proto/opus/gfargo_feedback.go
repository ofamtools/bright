package opus

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type logLine struct {
	at    int // seconds after 14:30:00
	level string
	from  string
	text  string
}

var logScript = []logLine{
	{level: "INFO", from: "pane 1", text: "agent.tool go test ./internal/signals/..."},
	{level: "INFO", from: "scheduler", text: "2 schedules due in the next hour"},
	{level: "DEBUG", from: "mux", text: "pane 1 wrote 4.1 kB"},
	{level: "INFO", from: "pane 4", text: "agent.needs_input Which branch should I rebase onto?"},
	{level: "WARN", from: "budget", text: "nightly-triage has used 80% of its $0.75 limit"},
	{level: "DEBUG", from: "store", text: "wrote 3 turns in 2 ms"},
	{level: "INFO", from: "pane 1", text: "agent.tool git push -u origin fix/needs-input"},
	{level: "ERROR", from: "github", text: "502 from api.github.com while reading the checks of #221; next try in 4 seconds"},
	{level: "INFO", from: "github", text: "checks of #222: 4 passed"},
	{level: "DEBUG", from: "mux", text: "pane 7 is idle"},
	{level: "INFO", from: "pipeline", text: "nightly-triage run 413: label issues, 26 of 50"},
	{level: "WARN", from: "worktrees", text: "pr-214 merged 3 days ago but still has 2 uncommitted files"},
}

const (
	logKeep  = 200
	linkUp   = 0
	linkDown = 1
)

// follow is a live log with the two states of less +F: following and paused.
type follow struct {
	lines   []logLine
	total   int
	paused  bool
	missed  int
	first   int // top visible line while paused
	shown   int
	level   int // hides lines below this level
	search  input
	typing  bool
	wrapped bool
	link    int
	stale   int
	tries   int
	clock   clock
	beat    int
}

var logLevels = []string{"DEBUG", "INFO", "WARN", "ERROR"}

func newFollow() proto.Component {
	f := &follow{search: newInput(""), level: 1}
	for range 46 {
		f.emit()
	}
	return newComponent(proto.KindFeedback, "Live event log",
		"A log you can trust: it follows, holds still when you scroll up, and says so when the connection drops (x drops it).", f)
}

func (f *follow) emit() {
	l := logScript[(f.total*7+f.total/12)%len(logScript)]
	l.at = f.total * 3
	f.total++
	f.lines = append(f.lines, l)
	drop := max(len(f.lines)-logKeep, 0)
	f.lines = f.lines[drop:]
	if f.paused && f.visible(l) {
		f.missed++
	}
}

func (f *follow) visible(l logLine) bool {
	for i, name := range logLevels {
		if name == l.level && i < f.level {
			return false
		}
	}
	return contains(f.search.value(), l.from, l.text, l.level)
}

func (f *follow) kept() []logLine {
	var out []logLine
	for _, l := range f.lines {
		if f.visible(l) {
			out = append(out, l)
		}
	}
	return out
}

func (f *follow) hints() []proto.Hint {
	if f.typing {
		return keys("type", "filter", "enter", "keep", "esc", "clear")
	}
	if f.link == linkDown {
		return keys("r", "reconnect now", "j/k", "scroll", "/", "filter")
	}
	out := keys("k", "scroll back")
	if f.paused {
		out = keys("j/k", "scroll", "G", "follow again")
	}
	return append(out, keys("v", "level", "/", "filter", "w", "wrap", "x", "drop connection")...)
}

func (f *follow) resume() { f.paused, f.missed = false, 0 }

func (f *follow) hold() {
	if !f.paused {
		f.paused = true
		f.first = max(len(f.kept())-f.shown, 0)
	}
}

func (f *follow) handle(k keymap.Key) bool {
	if f.typing {
		switch k.Name {
		case "esc":
			f.search.set("")
			f.typing = false
		case "enter":
			f.typing = false
		default:
			return f.search.handle(k)
		}
		f.resume()
		return true
	}
	switch k.Name {
	case "up", "k":
		f.scrollBy(-1)
	case "down", "j":
		f.scrollBy(1)
	case "pgup", "ctrl+u":
		f.scrollBy(-10)
	case "pgdn", "ctrl+d":
		f.scrollBy(10)
	case "g", "home":
		f.scrollBy(-logKeep)
	case "G", "end", "F":
		f.resume()
	case "v":
		f.level = (f.level + 1) % len(logLevels)
		f.resume()
	case "w":
		f.wrapped = !f.wrapped
	case "/":
		f.typing = true
	case "x":
		f.link, f.stale, f.tries = linkDown, 0, 1
	case "r":
		if f.link == linkUp {
			return false
		}
		f.link = linkUp
	case "esc":
		switch {
		case f.search.value() != "":
			f.search.set("")
		case f.paused:
			f.resume()
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (f *follow) scrollBy(n int) {
	if n > 0 && !f.paused {
		return
	}
	f.hold()
	end := max(len(f.kept())-f.shown, 0)
	f.first = min(max(f.first+n, 0), end)
	if n > 0 && f.first == end {
		f.resume()
	}
}

func (f *follow) tick(now time.Time) bool {
	n := f.clock.steps(now, 500*time.Millisecond)
	for range n {
		f.beat++
		if f.link == linkDown {
			if f.beat%2 == 0 {
				f.stale++
			}
			if f.stale > 0 && f.stale%4 == 0 && f.beat%2 == 0 {
				f.tries++
			}
			if f.tries > 4 {
				f.link = linkUp
			}
			continue
		}
		f.emit()
	}
	return n > 0
}

func levelColor(level string, p render.Palette) vt.Color {
	switch level {
	case "ERROR":
		return p.Rose
	case "WARN":
		return p.Amber
	}
	return p.Muted
}

func (f *follow) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 8, p) {
		return
	}
	lines := f.kept()
	body := c.sub(1, 2, c.w()-2, c.h()-4)
	if f.typing || f.search.value() != "" {
		body = c.sub(1, 2, c.w()-2, c.h()-5)
	}
	f.shown = body.h()
	f.drawState(c, len(lines), p)

	if len(lines) == 0 {
		body.text(0, 0, "No "+logLevels[f.level]+" line contains “"+cut(f.search.value(), 20)+"”.", p.TextDim)
		body.text(0, 1, "New lines that match will appear here. Esc clears the filter.", p.Muted)
	}
	type row struct {
		l    logLine
		text string
		cont bool
	}
	var rows []row
	from := 0
	if f.paused {
		f.first = min(f.first, max(len(lines)-1, 0))
		from = f.first
	} else {
		from = max(len(lines)-body.h(), 0)
	}
	for _, l := range lines[from:] {
		if !f.wrapped {
			rows = append(rows, row{l, l.text, false})
			continue
		}
		for i, part := range wrap(l.text, body.w()-28) {
			rows = append(rows, row{l, part, i > 0})
		}
	}
	if !f.paused {
		rows = rows[max(len(rows)-body.h(), 0):]
	}
	for y, r := range rows[:min(len(rows), body.h())] {
		fg := p.Text
		if r.l.level == "DEBUG" {
			fg = p.Muted
		} else if r.l.level == "ERROR" {
			fg = p.Rose
		}
		if !r.cont {
			body.text(0, y, fmt.Sprintf("%02d:%02d:%02d", 14+(1800+r.l.at)/3600, (1800+r.l.at)/60%60, r.l.at%60), p.Muted)
			body.text(10, y, r.l.level, levelColor(r.l.level, p))
			body.put(16, y, 10, r.l.from, p.TextDim, 0)
		}
		body.put(27, y, body.w()-27, r.text, fg, 0)
	}
	if f.link == linkDown {
		body.dim(p.Bg, 40)
	}
	if f.paused && f.missed > 0 {
		label := fmt.Sprintf("▾ %d new ⋅ G", f.missed)
		c.pill(c.w()-width(label)-3, c.h()-3, label, p.Bg, p.Amber, bold)
	}
	if f.typing || f.search.value() != "" {
		c.bold(1, c.h()-2, "/", p.Accent)
		if f.typing {
			f.search.draw(c, 3, c.h()-2, c.w()-4, "text or source", p)
		} else {
			c.text(3, c.h()-2, f.search.value(), p.TextDim)
		}
	}
	footer(c, c.h()-1, f.hints(), p)
}

// drawState is the one line that always says whether what you see is live.
func (f *follow) drawState(c canvas, n int, p render.Palette) {
	state := []span{bo("▾ following", p.Emerald)}
	switch {
	case f.link == linkDown:
		state = []span{bo("! STALE", p.Rose), tx(fmt.Sprintf(" %ds ⋅ reconnecting, try %d", f.stale, f.tries), p.TextDim)}
	case f.paused:
		state = []span{bo("‖ PAUSED", p.Amber), tx(fmt.Sprintf(" at line %d", f.first+1), p.TextDim)}
	}
	x := c.spans(1, 0, c.w()-2, bo("Events", p.Text), tx("   ", p.Text))
	c.spans(x, 0, c.w()-x-30, state...)
	info := fmt.Sprintf("%s and up ⋅ %d lines", logLevels[f.level], n)
	if dropped := f.total - len(f.lines); dropped > 0 && c.w() > 96 {
		info += fmt.Sprintf(" ⋅ oldest %d dropped", dropped)
	}
	if c.w() > 70 {
		c.right(c.w()-1, 0, tx(info, p.Muted))
	}
}
