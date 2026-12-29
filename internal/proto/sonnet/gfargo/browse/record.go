package browse

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

type check struct {
	name, result string
	secs         int
	log          []string
}

type changed struct {
	path     string
	add, del int
	hunk     []string
}

var tabNames = []string{"Summary", "Checks", "Files"}

// pull is a record read by drilling down: tabs, then one check or file full
// screen, with a breadcrumb that says where that is.
type pull struct {
	checks  []check
	files   []changed
	tab     int
	cur     [3]kit.Cursor
	open    bool
	scroll  int
	view    int // lines of the opened text that the last drawing had room for
	running bool
	tenths  int
	clock   kit.Beat
	toast   kit.Toast
}

// Pull is the record.
func Pull() proto.Component {
	return kit.New(proto.KindRecord, "Pull request",
		"Open the red check, read its log, run it again, and cancel a run with esc.", 40, 10,
		&pull{
			tab: 1,
			checks: []check{
				{"lint", "failed", 72, []string{"$ golangci-lint run ./internal/daemon/...", "internal/daemon/server.go:88:8: shadow: declaration", "  of \"err\" shadows declaration at line 71 (govet)", "    conn, err := d.dial(handshakeTimeout)", "          ^", "1 issue", "exit status 1"}},
				{"test", "passed", 243, []string{"ok  bright/internal/daemon  41.2s", "ok  bright/internal/mux     12.0s", "ok  bright/internal/vt       8.4s"}},
				{"archtest", "passed", 41, []string{"ok  bright/internal/archtest  39.8s"}},
				{"build", "passed", 58, []string{"bright darwin/arm64 built"}},
			},
			files: []changed{
				{"internal/daemon/server.go", 212, 40, []string{"@@ -86,5 +86,5 @@ func (d *Daemon) connect", "   for try := range attempts {", "-      conn, err := d.dial(timeout)", "+      conn, err := d.dial(handshakeTimeout)", "       if err == nil {"}},
				{"internal/mux/socket.go", 1402, 150, []string{"@@ -1,3 +1,4 @@", "   package mux", "+  // One socket per session."}},
				{"internal/mux/socket_test.go", 226, 22, []string{"@@ -40,2 +40,3 @@", "+  t.Run(\"stale socket\", stale)"}},
			},
		})
}

func (r *pull) rows() int {
	switch r.tab {
	case 1:
		return len(r.checks)
	case 2:
		return len(r.files)
	}
	return 0
}

func (r *pull) at() int { return r.cur[r.tab].At(r.rows()) }

// hidden is how many lines of the opened text do not fit.
func (r *pull) hidden() int {
	_, lines := r.detail()
	return max(len(lines)-r.view, 0)
}

// detail is the text of the opened check or file.
func (r *pull) detail() (string, []string) {
	if r.tab == 1 {
		c := r.checks[r.at()]
		return c.name, c.log
	}
	f := r.files[r.at()]
	return f.path, f.hunk
}

func (r *pull) Hints() []proto.Hint {
	var h []proto.Hint
	switch {
	case r.open && r.hidden() > 0:
		h = kit.Hints("j/k", "scroll", "esc", "back")
	case r.open:
		h = kit.Hints("esc", "back")
	case r.rows() > 0:
		h = kit.Hints("j/k", "move", "enter", "open", "1/2/3", "tab")
	default:
		h = kit.Hints("1/2/3", "tab")
	}
	switch {
	case r.running:
		h = append(kit.Hints("esc", "cancel run"), h...)
	case r.tab == 1 && r.checks[r.at()].result == "failed":
		h = append(h, kit.Hints("r", "run again")...)
	}
	return append(h, kit.Hints("y", "copy link")...)
}

func (r *pull) Handle(k keymap.Key) bool {
	// Esc takes the innermost step: cancel, then back, then nothing.
	if k.Name == "esc" {
		switch {
		case r.running:
			r.running = false
			r.toast.Warn("run cancelled · the old result stays")
		case r.open:
			r.open = false
		default:
			return false
		}
		return true
	}
	switch k.Name {
	case "1", "2", "3":
		r.tab, r.open = int(k.Rune-'1'), false
	case "[", "]", "tab", "backtab":
		step := 1
		if k.Name == "[" || k.Name == "backtab" {
			step = len(tabNames) - 1
		}
		r.tab, r.open = (r.tab+step)%len(tabNames), false
	case "y":
		r.toast.OK("copied bright/pull/318")
	case "r":
		if r.running || r.tab != 1 || r.checks[r.at()].result != "failed" {
			return false
		}
		r.running, r.tenths = true, 0
		r.toast.Clear()
	case "enter":
		if r.rows() == 0 {
			return false
		}
		r.open, r.scroll = true, 0
	default:
		if r.open {
			var c kit.Cursor
			c.Set(r.scroll)
			if !c.Key(k, r.hidden()+1) {
				return false
			}
			r.scroll = c.At(r.hidden() + 1)
			return true
		}
		return r.rows() > 0 && r.cur[r.tab].Key(k, r.rows())
	}
	return true
}

func (r *pull) Tick(now time.Time) bool {
	changed := r.toast.Tick(now)
	if !r.running || !r.clock.Step(now, 100*time.Millisecond) {
		return changed
	}
	if r.tenths++; r.tenths >= 30 {
		r.running = false
		lint := &r.checks[0]
		lint.result, lint.secs = "passed", 69
		lint.log = []string{"$ golangci-lint run ./internal/daemon/...", "0 issues"}
		r.toast.OK("lint passed")
	}
	return true
}

func clockText(secs int) string {
	s := strconv.Itoa(secs % 60)
	if secs%60 < 10 {
		s = "0" + s
	}
	return strconv.Itoa(secs/60) + ":" + s
}

func (r *pull) Draw(p kit.Pen) {
	c := p.Pal()
	x := p.Put(1, 0, "bright / pulls / ", c.TextDim)
	x = p.Bold(x, 0, "#318", c.Text)
	if r.open {
		name, _ := r.detail()
		x = p.Put(x, 0, " / ", c.TextDim)
		p.Bold(x, 0, name, p.Focus())
	}
	p.Cell(1, 1, p.W()-2, "Detached daemon with Unix socket mux", c.Text)
	failing := 0
	for _, k := range r.checks {
		if k.result == "failed" {
			failing++
		}
	}
	x = p.Put(1, 2, "in review", c.Amber)
	if failing > 0 {
		x = p.Put(x+2, 2, strconv.Itoa(failing)+" check FAIL", c.Rose)
	} else {
		x = p.Put(x+2, 2, "checks pass", c.TextDim)
	}
	p.Cell(x+2, 2, p.W()-x-3, "+1,840 −212  lane/daemon-mux", c.TextDim)
	x = 1
	for i, name := range tabNames {
		label := strconv.Itoa(i+1) + " " + name
		if i == r.tab {
			x = p.Bold(x, 3, "["+label+"]", p.Focus()) + 1
		} else {
			x = p.Put(x, 3, " "+label+" ", c.TextDim) + 1
		}
	}
	p.Rule(4)
	body := p.Sub(1, 5, p.W()-2, p.H()-6)
	r.toast.Draw(p, 1, p.H()-1, p.W()-2)
	if r.running {
		p.Put(1, p.H()-1, kit.Spinner(r.tenths)+" running lint  "+strconv.Itoa(r.tenths/10)+"s · esc cancels", c.Cyan)
	}
	switch {
	case r.open:
		_, lines := r.detail()
		r.view = body.H()
		r.scroll = min(r.scroll, r.hidden())
		top := r.scroll
		for y := 0; y < body.H() && top+y < len(lines); y++ {
			l, fg := lines[top+y], c.Text
			if r.tab == 2 {
				switch l[0] {
				case '+':
					fg = c.Emerald
				case '-':
					fg = c.Rose
				case '@':
					fg = c.TextDim
				}
			}
			body.Put(0, y, l, fg)
		}
	case r.tab == 0:
		for y, l := range []string{
			"The daemon now lives past the TUI. A window attaches",
			"over a Unix socket, so g U keeps every pane.",
			"",
			"author    daemon-mux       opened  95 min ago",
			"task      T-212            files   3",
			"reviews   1 wanted         merge   blocked by lint",
		} {
			body.Put(0, y, l, c.Text)
		}
	default:
		from, to := r.cur[r.tab].Window(r.rows(), body.H())
		for y := range to - from {
			i := from + y
			line := body.Sub(0, y, body.W(), 1)
			if i == r.at() {
				line = body.Select(y, true)
			}
			if r.tab == 1 {
				k := r.checks[i]
				word, fg := kit.Word(p, k.result)
				if r.running && i == 0 {
					word, fg = kit.Spinner(r.tenths)+" running", c.Cyan
				}
				line.Cell(1, 0, 10, k.name, c.Text)
				line.Cell(13, 0, 10, word, fg)
				line.Right(24, 0, 6, clockText(k.secs), c.TextDim)
				continue
			}
			f := r.files[i]
			w := min(line.W(), 70)
			line.Cell(1, 0, w-16, f.path, c.Text)
			line.Right(w-14, 0, 6, "+"+strconv.Itoa(f.add), c.Emerald)
			line.Right(w-7, 0, 6, "−"+strconv.Itoa(f.del), c.Rose)
		}
	}
}
