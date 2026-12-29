package opus

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type node struct {
	name string
	kind string
	info string
	text []string
	kids []node
}

// read is one preview request. It carries the path it was made for, so a slow
// answer can never be shown beside the wrong row.
type read struct {
	path string
	left int
}

// columns is a Yazi-shaped browser: parent, current, preview.
type columns struct {
	root   node
	path   []string
	picked map[string]int // selection per folder, restored on return
	marks  map[string]bool
	ready  map[string]bool
	reads  []read
	late   int
	filter input
	typing bool
	clock  clock
	frame  int
}

func newColumns() proto.Component {
	doc := func(name, info string, text ...string) node {
		return node{name: name, kind: "doc", info: info, text: text}
	}
	root := node{name: "bright", kind: "folder", kids: []node{
		{name: "Tasks", kind: "folder", kids: []node{
			{name: "Keep needs_input after a turn", kind: "task", info: "doing", kids: []node{
				doc("Brief", "14 lines", "A pane that asks a question while its turn", "ends must stay marked until it is answered."),
				{name: "1 claude", kind: "pane", info: "running", text: []string{"$ go test ./internal/signals/...", "ok   bright/internal/signals  1.840s", "", "Next: push the branch."}},
				{name: "#222 Keep a waiting question", kind: "pr", info: "in review", text: []string{"+31 −6 in 3 files", "", "✓ build", "✓ test", "✓ archtest"}},
			}},
			{name: "Clean up merged worktrees", kind: "task", info: "doing", kids: []node{
				doc("Brief", "9 lines", "Remove a worktree 24 hours after its pull", "request merges, unless it has local changes."),
				{name: "pr-214", kind: "worktree", info: "2 changes", text: []string{"M docs/hooks.md", "? notes/retry.txt"}},
			}},
			{name: "Rewrite the hooks guide", kind: "task", info: "todo"},
		}},
		{name: "Pipelines", kind: "folder", kids: []node{
			{name: "nightly-triage", kind: "pipeline", info: "5 steps", kids: []node{
				{name: "1 fetch issues", kind: "step", info: "shell", text: []string{"gh issue list --state open --json number,title"}},
				{name: "2 find duplicates", kind: "step", info: "claude", text: []string{"Compare each new issue with the last 200.", "Link the ones that describe the same bug."}},
				{name: "3 label issues", kind: "step", info: "claude", text: []string{"Pick one area label and one size label.", "", "limit   $0.75", "retry   2 times"}},
				{name: "4 write summary", kind: "step", info: "claude"},
				{name: "5 post to slack", kind: "step", info: "shell"},
			}},
			{name: "worktree-cleanup", kind: "pipeline", info: "3 steps", kids: []node{{name: "1 find merged", kind: "step", info: "shell"}, {name: "2 check changes", kind: "step", info: "shell"}, {name: "3 remove", kind: "step", info: "shell"}}},
		}},
		{name: "Documents", kind: "folder", kids: []node{
			doc("Hooks guide", "214 lines", "# Event order", "", "Events arrive in order for one pane.", "agent.done clears the state unless a question", "is waiting."),
			doc("Daemon and Unix sockets", "388 lines", "# Why a daemon", "", "The daemon owns every pane, so agents keep", "running when the window closes."),
			doc("Release checklist", "62 lines", "1. Tests pass on main", "2. Tag and sign", "3. Install, then upgrade the daemon"),
		}},
		{name: "Archive", kind: "folder"},
	}}
	return newComponent(proto.KindList, "Column browser",
		"Parent, current and preview side by side. Previews load slowly on purpose: move fast and none lands on the wrong row.",
		&columns{root: root, path: []string{"Tasks"}, picked: map[string]int{}, marks: map[string]bool{}, ready: map[string]bool{"/Tasks": true, "/Tasks/Keep needs_input after a turn": true}, filter: newInput("")})
}

func (l *columns) at(depth int) node {
	n := l.root
	for _, name := range l.path[:depth] {
		for _, k := range n.kids {
			if k.name == name {
				n = k
				break
			}
		}
	}
	return n
}

func (l *columns) here() string { return "/" + strings.Join(l.path, "/") }

func (l *columns) rows() []node {
	var out []node
	for _, k := range l.at(len(l.path)).kids {
		if contains(l.filter.value(), k.name, k.info) {
			out = append(out, k)
		}
	}
	return out
}

func (l *columns) current() (node, bool) {
	rows := l.rows()
	if len(rows) == 0 {
		return node{}, false
	}
	return rows[min(l.picked[l.here()], len(rows)-1)], true
}

func (l *columns) full(n node) string { return strings.TrimSuffix(l.here(), "/") + "/" + n.name }

func (l *columns) hints() []proto.Hint {
	if l.typing {
		return keys("type", "filter", "enter", "keep", "esc", "clear")
	}
	out := keys("j/k", "move")
	if n, ok := l.current(); ok && n.kids != nil {
		out = append(out, keys("l", "go in")...)
	}
	if len(l.path) > 0 {
		out = append(out, keys("h", "go up")...)
	}
	out = append(out, keys("space", "mark", "/", "filter", "r", "read again")...)
	if l.filter.value() != "" {
		out = append(out, keys("esc", "clear filter")...)
	} else if len(l.marks) > 0 {
		out = append(out, keys("esc", "clear marks")...)
	}
	return out
}

func (l *columns) handle(k keymap.Key) bool {
	rows := l.rows()
	u := cursor{sel: l.picked[l.here()]}
	u.clamp(len(rows))
	if l.typing {
		switch {
		case k.Name == "esc":
			l.filter.set("")
			l.typing = false
		case k.Name == "enter":
			l.typing = false
		case u.arrows(k, len(rows)):
			l.picked[l.here()] = u.at()
		default:
			return l.filter.handle(k)
		}
		l.request()
		return true
	}
	if u.move(k, len(rows)) {
		l.picked[l.here()] = u.at()
		l.request()
		return true
	}
	n, ok := l.current()
	switch k.Name {
	case "l", "right", "enter":
		if ok && n.kids != nil {
			l.picked[l.here()] = u.at()
			if l.filter.value() != "" {
				l.reveal(n.name)
			}
			l.path = append(l.path, n.name)
		}
	case "h", "left":
		if len(l.path) == 0 {
			return false
		}
		l.path = l.path[:len(l.path)-1]
		l.filter.set("")
	case "space":
		if ok {
			full := l.full(n)
			if l.marks[full] {
				delete(l.marks, full)
			} else {
				l.marks[full] = true
			}
			u.arrows(keymap.Key{Name: "down"}, len(rows))
			l.picked[l.here()] = u.at()
		}
	case "/":
		l.typing = true
	case "r":
		if ok {
			delete(l.ready, l.full(n))
		}
	case "esc":
		switch {
		case l.filter.value() != "":
			l.reveal(n.name)
		case len(l.marks) > 0:
			l.marks = map[string]bool{}
		default:
			return false
		}
	default:
		return false
	}
	l.request()
	return true
}

// reveal drops the filter and keeps the same row selected in the full folder.
func (l *columns) reveal(name string) {
	l.filter.set("")
	for i, k := range l.rows() {
		if k.name == name {
			l.picked[l.here()] = i
		}
	}
}

func (l *columns) request() {
	n, ok := l.current()
	if !ok {
		return
	}
	full := l.full(n)
	if l.ready[full] {
		return
	}
	for _, r := range l.reads {
		if r.path == full {
			return
		}
	}
	l.reads = append(l.reads, read{full, 8 + len(n.name)%5})
}

func (l *columns) tick(now time.Time) bool {
	n := l.clock.steps(now, 80*time.Millisecond)
	if n == 0 || len(l.reads) == 0 {
		return false
	}
	want := ""
	if cur, ok := l.current(); ok {
		want = l.full(cur)
	}
	l.frame += n
	var left []read
	for _, r := range l.reads {
		if r.left -= n; r.left > 0 {
			left = append(left, r)
			continue
		}
		l.ready[r.path] = true
		if r.path != want {
			l.late++
		}
	}
	l.reads = left
	return true
}

func (l *columns) draw(c canvas, p render.Palette) {
	if tooSmall(c, 32, 8, p) {
		return
	}
	var path []span
	for _, name := range append([]string{"bright"}, l.path...) {
		path = append(path, tx(name, p.TextDim), tx(" / ", p.Muted))
	}
	note := []span{}
	if n := len(l.marks); n > 0 {
		note = append(note, tx(fmt.Sprintf("◆ %d marked   ", n), p.Amber))
	}
	if n := len(l.reads); n > 0 {
		note = append(note, tx(spinner(l.frame)+fmt.Sprintf(" reading %d", n), p.Cyan))
	} else if l.late > 0 {
		note = append(note, tx(fmt.Sprintf("%d late reads kept off screen", l.late), p.Muted))
	}
	x := c.right(c.w()-1, 0, note...)
	if n, ok := l.current(); ok {
		path = append(path, bo(n.name, p.Text))
	}
	c.spans(1, 0, x-3, path...)

	body := c.sub(1, 2, c.w()-2, c.h()-4)
	if l.typing || l.filter.value() != "" {
		c.bold(1, c.h()-2, "/", p.Cyan)
		if l.typing {
			l.filter.draw(c, 3, c.h()-2, c.w()-4, "name or state", p)
		} else {
			c.text(3, c.h()-2, l.filter.value(), p.TextDim)
		}
		body = c.sub(1, 2, c.w()-2, c.h()-5)
	}
	switch {
	case c.w() >= 100:
		a := body.w() / 5
		b := body.w()*2/5 + 2
		l.drawParent(body.sub(0, 0, a, body.h()), p)
		body.vline(a+1, 0, body.h(), '│', p.Border)
		l.drawCurrent(body.sub(a+3, 0, b, body.h()), p)
		body.vline(a+b+4, 0, body.h(), '│', p.Border)
		l.drawPreview(body.sub(a+b+7, 0, body.w()-a-b-7, body.h()), p)
	case c.w() >= 64:
		b := body.w()/2 + 2
		l.drawCurrent(body.sub(0, 0, b, body.h()), p)
		body.vline(b+1, 0, body.h(), '│', p.Border)
		l.drawPreview(body.sub(b+4, 0, body.w()-b-4, body.h()), p)
	default:
		l.drawCurrent(body, p)
	}
	keyBar(c, l.hints(), p)
}

func nodeColor(n node, p render.Palette) vt.Color {
	switch n.kind {
	case "folder":
		return p.Blue
	case "worktree", "step":
		return p.TextDim
	}
	return kindColor(n.kind, p)
}

func (l *columns) drawParent(c canvas, p render.Palette) {
	if len(l.path) == 0 {
		return
	}
	for y, n := range l.at(len(l.path) - 1).kids {
		if n.name == l.path[len(l.path)-1] {
			c.wash(0, y, c.w(), 1, p.SurfaceHi)
			c.put(1, y, c.w()-2, n.name, p.Text, 0)
			continue
		}
		c.put(1, y, c.w()-2, n.name, p.Muted, 0)
	}
}

func (l *columns) drawCurrent(c canvas, p render.Palette) {
	rows := l.rows()
	if len(rows) == 0 {
		c.text(1, 0, "Nothing here.", p.TextDim)
		if l.filter.value() != "" {
			c.text(1, 1, "Esc clears the filter.", p.Muted)
		} else {
			c.text(1, 1, "h goes back up.", p.Muted)
		}
		return
	}
	u := cursor{sel: l.picked[l.here()]}
	from, to := u.window(len(rows), c.h())
	for y, n := range rows[from:to] {
		row := c.sub(0, y, c.w(), 1)
		fg := p.TextDim
		if from+y == u.at() {
			row.fill(p.FocusBg)
			row.cell(0, 0, '▌', p.Focus, 0)
			fg = p.Text
		}
		mark := " "
		if n.kids != nil {
			mark = "▸"
		}
		if l.marks[l.full(n)] {
			row.text(1, 0, "◆", p.Amber)
		} else {
			row.text(1, 0, mark, nodeColor(n, p))
		}
		info := n.info
		if n.kind == "folder" {
			info = fmt.Sprint(len(n.kids))
		}
		x := row.right(row.w()-1, 0, tx(info, p.Muted))
		row.put(3, 0, x-5, n.name, fg, 0)
	}
}

func (l *columns) drawPreview(c canvas, p render.Palette) {
	n, ok := l.current()
	if !ok {
		return
	}
	c.put(0, 0, c.w(), n.kind, nodeColor(n, p), 0)
	switch {
	case !l.ready[l.full(n)]:
		c.spans(0, 2, c.w(), tx(spinner(l.frame)+" ", p.Cyan), tx("reading "+n.name, p.TextDim))
	case len(n.kids) > 0:
		for y, k := range n.kids {
			branch := "├ "
			if y == len(n.kids)-1 {
				branch = "└ "
			}
			x := c.right(c.w(), 2+y, tx(k.info, p.Muted))
			c.spans(0, 2+y, x-2, tx(branch, p.Border), tx(k.name, p.TextDim))
		}
	case len(n.text) > 0:
		for y, t := range n.text {
			c.spans(0, 2+y, c.w(), rich(t, p)...)
		}
	default:
		c.text(0, 2, "Empty. Nothing is written here yet.", p.Muted)
	}
}
