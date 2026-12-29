// Package daemonlink is a lane board behind a daemon link that can drop.
package daemonlink

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/shell"
	"ofam.dev/o-term/vt"
)

const (
	linkBeat = 100 * time.Millisecond
	tries    = 4
)

type phase int

const (
	linkUp       phase = iota // rows are current
	linkLoading               // no rows yet: skeleton
	linkReplay                // rows are back, events still replaying
	linkRetrying              // old rows, next try counting down
	linkGaveUp                // old rows, waiting for the reader
)

type link struct {
	toast  *kit.Toast
	beat   kit.Beat
	phase  phase
	agents []sample.Agent
	cursor kit.Cursor
	server bool // whether the daemon would answer
	try    int
	left   int // beats left in this phase
	frame  int
	// failures counts the same error repeating, so it is said once.
	failures int
	failure  string
	synced   int
}

// New is the lane board behind a daemon that can drop.
func New() proto.Component {
	toast := &kit.Toast{}
	l := &link{toast: toast, agents: sample.Agents(), server: true}
	return shell.New(proto.KindFeedback, "Daemon link", "Drop the link: old rows stay, retries count down and stop, repeated errors are counted once.", toast, l)
}

func (l *link) Crumbs() []string { return []string{"Bright", "Daemon", "Lanes"} }
func (l *link) Typing() bool     { return false }

func (l *link) State(p kit.Pen) (string, vt.Color) {
	c := p.Pal()
	switch l.phase {
	case linkLoading:
		return kit.Spinner(l.frame) + " loading", c.Cyan
	case linkReplay:
		return kit.Spinner(l.frame) + " catching up", c.Cyan
	case linkRetrying:
		return "✗ offline", c.Rose
	case linkGaveUp:
		return "✗ gave up", c.Rose
	}
	return "● connected", c.Emerald
}

func (l *link) Context() string {
	switch l.phase {
	case linkRetrying:
		return fmt.Sprintf("retry in %ds · try %d of %d", (l.left+9)/10, l.try, tries)
	case linkGaveUp:
		return fmt.Sprintf("%d tries failed · r tries again", tries)
	case linkLoading:
		return "asking the daemon for lanes"
	}
	return fmt.Sprintf("%d lanes · synced %d times", len(l.agents), l.synced)
}

func (l *link) Keys() []proto.Hint {
	keys := kit.Hints("j/k", "move", "enter", "ping lane")
	switch l.phase {
	case linkRetrying, linkGaveUp:
		keys = append(keys, kit.Hints("r", "retry now", "s", "daemon back")...)
		if l.server {
			keys = keys[:len(keys)-1]
		}
	case linkUp:
		keys = append(keys, kit.Hints("d", "drop link", "r", "reload")...)
	}
	if l.failure != "" {
		keys = append(keys, proto.Hint{Key: "x", Label: "dismiss"})
	}
	return keys
}

func (l *link) start(ph phase, beats int) { l.phase, l.left = ph, beats }

func (l *link) attempt() {
	if l.server {
		l.try = 0
		l.start(linkReplay, 24)
		return
	}
	if l.try >= tries {
		l.start(linkGaveUp, 0)
		return
	}
	l.try++
	l.start(linkRetrying, 10<<(l.try-1)) // 1s, 2s, 4s, 8s
}

func (l *link) fail(msg string) {
	if l.failure != msg {
		l.failures = 0
	}
	l.failure = msg
	l.failures++
}

func (l *link) Handle(k keymap.Key) bool {
	n := len(l.agents)
	down := l.phase == linkRetrying || l.phase == linkGaveUp
	switch {
	case l.cursor.Key(k, n):
	case k.Name == "enter":
		name := l.agents[l.cursor.At(n)].Name
		switch {
		case down:
			l.fail("ping failed: the daemon does not answer")
		case l.phase == linkLoading:
			l.toast.Warn("still loading " + name)
		default:
			l.toast.OK(name + " answered in 2 ms")
		}
	case k.Name == "d" && l.phase == linkUp:
		l.server, l.try = false, 0
		l.attempt()
	case k.Name == "r" && l.phase == linkUp:
		l.start(linkLoading, 14)
	case k.Name == "r" && down:
		if l.phase == linkGaveUp {
			l.try = 0
		}
		l.attempt()
	case k.Name == "s" && down && !l.server:
		l.server = true
		l.toast.OK("daemon is up · the next try reaches it")
	case k.Name == "x" && l.failure != "":
		l.failure, l.failures = "", 0
	default:
		return false
	}
	return true
}

func (l *link) Tick(now time.Time) bool {
	if l.phase == linkUp || l.phase == linkGaveUp || !l.beat.Step(now, linkBeat) {
		return false
	}
	l.frame++
	if l.left--; l.left > 0 {
		return true
	}
	switch l.phase {
	case linkRetrying:
		l.attempt()
	default:
		l.phase = linkUp
		l.synced++
		l.failure, l.failures = "", 0
		l.toast.OK("lanes are current")
	}
	return true
}

func (l *link) Body(p kit.Pen) {
	c := p.Pal()
	stale := l.phase == linkRetrying || l.phase == linkGaveUp
	switch {
	case stale:
		p.Block(0, 0, p.W(), 1, c.SurfaceHi).Bold(1, 0, "! old rows: the daemon link is down", c.Amber)
	case l.phase == linkReplay:
		w := max(p.W()-24, 8)
		fill := w * (24 - l.left) / 24
		x := p.Put(0, 0, "replaying events ", c.TextDim)
		x = p.Put(x, 0, strings.Repeat("█", fill), c.Text)
		x = p.Put(x, 0, strings.Repeat("░", w-fill), c.Muted)
		p.Put(x+1, 0, fmt.Sprintf("%d%%", 100*fill/w), c.TextDim)
	}

	wide := p.W() >= 68
	p.Put(2, 1, "lane", c.Muted)
	p.Put(20, 1, "state", c.Muted)
	if wide {
		p.Put(33, 1, "note", c.Muted)
	}
	h := p.H() - 2
	if l.failure != "" {
		h--
	}
	list := p.Sub(0, 2, p.W(), h)
	n := len(l.agents)
	from, to := l.cursor.Window(n, list.H())
	for y, a := range l.agents[from:to] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == l.cursor.At(n) {
			row = list.Select(y, true)
			row.Put(0, 0, "▸", p.Focus())
		}
		if l.phase == linkLoading {
			// The shape of the rows to come, so nothing jumps when they arrive.
			row.Put(2, 0, strings.Repeat("░", 8+(from+y)*3%7), c.Muted)
			row.Put(20, 0, strings.Repeat("░", 7), c.Muted)
			if wide {
				row.Put(33, 0, strings.Repeat("░", 16+(from+y)*7%19), c.Muted)
			}
			continue
		}
		word, fg := kit.Word(row, a.State)
		if a.State == "needs_input" {
			word, fg = "needs you", c.Amber
		}
		name := c.Text
		if stale {
			name, fg = c.TextDim, c.Muted
		}
		row.Cell(2, 0, 16, a.Name, name)
		row.Cell(20, 0, 11, word, fg)
		if wide {
			row.Cell(33, 0, row.W()-33, a.Note, c.TextDim)
		}
	}
	if l.failure != "" {
		msg := "✗ " + l.failure
		if l.failures > 1 {
			msg += fmt.Sprintf("  ×%d", l.failures)
		}
		p.Put(0, p.H()-1, msg, c.Rose)
	}
}
