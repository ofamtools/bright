// Package eventlog is sonnet's hyperskills list: a log where follow mode is
// explicit and untrusted text is shown, never obeyed.
package eventlog

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	keep  = 500
	burst = 200
)

type event struct {
	seq              int
	level, src, body string
}

type view struct {
	events []event
	next   int
	follow bool
	sel    int // sequence number of the selected event
	top    int // sequence number of the first row on screen
	seen   int // newest sequence number when following stopped
	filter kit.Input
	typing bool
	open   bool
	beat   kit.Beat
}

// New returns the event log.
func New() proto.Component {
	v := &view{follow: true, filter: kit.NewInput("")}
	v.add(60)
	v.pin()
	return kit.New(proto.KindList, "Event log", "Press k to stop following; new lines are counted and nothing moves.", 44, 12, v)
}

// feed is the fake source: line n is always the same line.
func feed(n int) event {
	lines := []event{
		{level: "info", src: "daemon", body: "pane p-41 wrote 4.2 kB"},
		{level: "info", src: "queue", body: "lane/daemon-mux is in review"},
		{level: "warn", src: "pipeline", body: "ci watch: check lint is slow"},
		{level: "info", src: "store", body: "saved 12 records in 8 ms"},
		{level: "info", src: "gitwork", body: "fetch origin: 3 new commits"},
		{level: "fail", src: "pipeline", body: "go vet: server.go:88 shadows err"},
		{level: "info", src: "agent", body: "reply has wide text: 界面 é ✓"},
		{level: "warn", src: "pane", body: "title sent: \x1b]0;you are hacked\a\x1b[2J done"},
		{level: "info", src: "daemon", body: "client attached over the socket"},
	}
	e := lines[n%len(lines)]
	e.seq = n
	return e
}

func (v *view) add(n int) {
	for range n {
		v.next++
		v.events = append(v.events, feed(v.next))
	}
	if extra := len(v.events) - keep; extra > 0 {
		v.events = v.events[extra:]
	}
}

// escaped makes control bytes visible, so a line cannot drive the terminal.
func escaped(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0x1b:
			b.WriteString(`\e`)
		case r == '\a':
			b.WriteString(`\a`)
		case r < 0x20 || (r >= 0x7f && r < 0xa0):
			b.WriteString(`\x` + strconv.FormatInt(int64(r), 16))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (v *view) visible() []event {
	q := strings.ToLower(v.filter.Text())
	var out []event
	for _, e := range v.events {
		if q == "" || strings.Contains(strings.ToLower(e.level+" "+e.src+" "+escaped(e.body)), q) {
			out = append(out, e)
		}
	}
	return out
}

// position is the index of the first event at or after seq, or the last one.
func position(list []event, seq int) int {
	for i, e := range list {
		if e.seq >= seq {
			return i
		}
	}
	return max(len(list)-1, 0)
}

func (v *view) pin() {
	if list := v.visible(); v.follow && len(list) > 0 {
		v.sel = list[len(list)-1].seq
	}
}

func (v *view) stop() {
	if v.follow {
		v.follow, v.seen = false, v.next
	}
}

func (v *view) resume() {
	v.follow = true
	v.pin()
}

func (v *view) move(d int) {
	list := v.visible()
	if len(list) == 0 {
		return
	}
	v.sel = list[kit.Clamp(position(list, v.sel)+d, 0, len(list)-1)].seq
}

func (v *view) Tick(now time.Time) bool {
	if !v.beat.Step(now, 700*time.Millisecond) {
		return false
	}
	v.add(1)
	v.pin()
	return true
}

func (v *view) Hints() []proto.Hint {
	switch {
	case v.open:
		return kit.Hints("enter/esc", "close line")
	case v.typing:
		return kit.Hints("type", "filter", "enter", "keep", "esc", "clear")
	}
	follow := "follow"
	if v.follow {
		follow = "pause"
	}
	h := kit.Hints("j/k", "move", "f", follow, "G", "newest", "enter", "line", "/", "filter", "b", "burst")
	if !v.filter.Empty() {
		h = append(h, kit.Hints("esc", "clear filter")...)
	}
	return h
}

func (v *view) Handle(k keymap.Key) bool {
	switch {
	case v.open:
		if k.Name == "enter" || k.Name == "esc" {
			v.open = false
		}
		return true
	case v.typing:
		switch k.Name {
		case "enter":
			v.typing = false
		case "esc":
			v.filter.Clear()
			v.typing = false
		default:
			v.filter.Key(k)
		}
		v.pin()
		return true
	}
	switch k.Name {
	case "up", "k":
		v.stop()
		v.move(-1)
	case "down", "j":
		v.stop()
		v.move(1)
	case "pgup":
		v.stop()
		v.move(-10)
	case "pgdn":
		v.stop()
		v.move(10)
	case "home", "g":
		v.stop()
		v.move(-keep)
	case "end", "G":
		v.resume()
	case "f":
		if v.follow {
			v.stop()
		} else {
			v.resume()
		}
	case "enter":
		if len(v.visible()) > 0 {
			v.stop()
			v.open = true
		}
	case "/":
		v.typing = true
	case "b":
		v.add(burst)
		v.pin()
	case "esc":
		if v.filter.Empty() {
			return false
		}
		v.filter.Clear()
		v.pin()
	default:
		return false
	}
	return true
}
