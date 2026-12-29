package opus

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// job is one node of the pipeline → run → step hierarchy.
type job struct {
	id    string
	name  string
	state string
	done  int // steps finished
	total int
	secs  int
	cents int
	kids  []job
	lines []string
}

// level is one view on the drill-down stack.
type level struct {
	kind   string // pipelines, runs, steps
	parent string
	at     cursor
	picked string // id under the cursor, so refreshes cannot move it
	filter string
}

// drill is a k9s-shaped browser: one table at a time, enter goes in, esc comes back.
type drill struct {
	root    []job
	stack   []*level
	sortBy  string
	entry   input
	typing  string // "", filter or command
	problem string
	frozen  bool
	held    int
	clock   clock
	reader  bool
}

func newDrill() proto.Component {
	steps := func(states ...string) []job {
		names := []string{"fetch issues", "find duplicates", "label issues", "write summary", "post to slack"}
		var out []job
		for i, s := range states {
			j := job{id: names[i], name: names[i], state: s, secs: 20 + i*31, cents: 4 + i*9,
				lines: []string{"started by nightly-triage", "model claude-fable-5.2", names[i] + ": " + s}}
			if s == "queued" {
				j.secs, j.cents, j.lines = 0, 0, []string{"waiting for the step before it"}
			}
			if s == "failed" {
				j.lines = append(j.lines, "limit reached: $0.50 of $0.50 after 41 issues", "9 issues are not labelled")
			}
			out = append(out, j)
		}
		return out
	}
	run := func(id, state string, done, secs, cents int, kids []job) job {
		return job{id: id, name: id, state: state, done: done, total: 5, secs: secs, cents: cents, kids: kids}
	}
	pass := steps("passed", "passed", "passed", "passed", "passed")
	triage := []job{
		run("run 413", "running", 2, 128, 21, steps("passed", "passed", "running", "queued", "queued")),
		run("run 412", "failed", 2, 312, 50, steps("passed", "passed", "failed", "queued", "queued")),
		run("run 411", "passed", 5, 298, 44, pass),
		run("run 410", "passed", 5, 341, 47, pass),
	}
	flow := func(name, state string, done, total, secs, cents int, kids []job) job {
		return job{id: name, name: name, state: state, done: done, total: total, secs: secs, cents: cents, kids: kids}
	}
	d := &drill{stack: []*level{{kind: "pipelines"}}, entry: newInput(""), root: []job{
		flow("nightly-triage", "running", 2, 5, 128, 21, triage),
		flow("pr-review", "running", 3, 4, 412, 88, []job{run("run 96", "running", 3, 412, 88, steps("passed", "passed", "passed", "running")), run("run 95", "passed", 5, 530, 91, pass)}),
		flow("worktree-cleanup", "passed", 3, 3, 14, 2, []job{run("run 31", "passed", 5, 14, 2, pass)}),
		flow("release-notes", "passed", 4, 4, 203, 35, []job{run("run 12", "passed", 5, 203, 35, pass)}),
		flow("docs-refresh", "failed", 1, 4, 77, 12, []job{run("run 8", "failed", 1, 77, 12, steps("passed", "failed", "queued"))}),
		flow("slack-digest", "queued", 0, 3, 0, 0, nil),
		flow("dependency-audit", "passed", 6, 6, 655, 140, []job{run("run 4", "passed", 5, 655, 140, pass)}),
	}}
	return newComponent(proto.KindList, "Pipelines, runs, steps",
		"The k9s shape: one live table at a time. Enter goes in, esc comes back, : jumps, and the selection never slips.", d)
}

func (d *drill) top() *level { return d.stack[len(d.stack)-1] }

func (d *drill) find(id string) []job {
	if id == "" {
		return d.root
	}
	for _, p := range d.root {
		if p.id == id {
			return p.kids
		}
		for _, r := range p.kids {
			if p.id+"/"+r.id == id {
				return r.kids
			}
		}
	}
	return nil
}

func (d *drill) rows() []job {
	l := d.top()
	var out []job
	for _, j := range d.find(l.parent) {
		if contains(l.filter, j.name, j.state) {
			out = append(out, j)
		}
	}
	key := map[string]func(a, b job) int{
		"name":  func(a, b job) int { return cmp.Compare(a.name, b.name) },
		"state": func(a, b job) int { return cmp.Compare(a.state, b.state) },
		"time":  func(a, b job) int { return cmp.Compare(b.secs, a.secs) },
		"cost":  func(a, b job) int { return cmp.Compare(b.cents, a.cents) },
	}[d.sortBy]
	if key != nil {
		slices.SortStableFunc(out, key)
	}
	return out
}

// settle puts the cursor back on the row it was on before the rows changed.
func (d *drill) settle(rows []job) {
	l := d.top()
	if i := slices.IndexFunc(rows, func(j job) bool { return j.id == l.picked }); i >= 0 {
		l.at.set(i)
	}
	l.at.clamp(len(rows))
	if len(rows) > 0 {
		l.picked = rows[l.at.at()].id
	}
}

func (d *drill) hints() []proto.Hint {
	switch d.typing {
	case "filter":
		return keys("type", "filter", "enter", "keep", "esc", "clear")
	case "command":
		return keys("type", "command", "tab", "complete", "enter", "go", "esc", "cancel")
	}
	if d.reader {
		return keys("esc", "back")
	}
	out := keys("j/k", "move")
	if rows := d.rows(); len(rows) > 0 {
		out = append(out, keys("enter", "open")...)
	}
	if len(d.stack) > 1 || d.top().filter != "" {
		out = append(out, keys("esc", "back")...)
	}
	return append(out, keys("/", "filter", "N/S/T/C", "sort", "f", "freeze", ":", "go to")...)
}

var drillCommands = []string{"pipelines", "failed", "running", "nightly-triage", "pr-review", "docs-refresh"}

func (d *drill) complete() string {
	for _, c := range drillCommands {
		if v := d.entry.value(); v != "" && strings.HasPrefix(c, v) {
			return c
		}
	}
	return ""
}

func (d *drill) handle(k keymap.Key) bool {
	rows := d.rows()
	d.settle(rows)
	l := d.top()
	if d.typing != "" {
		return d.handleTyping(k, len(rows))
	}
	if d.reader {
		if k.Name == "esc" || k.Name == "h" || k.Name == "left" || k.Name == "enter" {
			d.reader = false
			return true
		}
		return false
	}
	if l.at.move(k, len(rows)) {
		if len(rows) > 0 {
			l.picked = rows[l.at.at()].id
		}
		return true
	}
	switch k.Name {
	case "enter", "l", "right":
		if len(rows) > 0 {
			d.open(rows[l.at.at()])
		}
	case "esc", "h", "left":
		switch {
		case l.filter != "":
			l.filter = ""
		case len(d.stack) > 1:
			d.stack = d.stack[:len(d.stack)-1]
		default:
			return false
		}
	case "/":
		d.typing = "filter"
		d.entry.set(l.filter)
	case ":":
		d.typing, d.problem = "command", ""
		d.entry.set("")
	case "N", "S", "T", "C":
		by := map[string]string{"N": "name", "S": "state", "T": "time", "C": "cost"}[k.Name]
		if d.sortBy == by {
			by = ""
		}
		d.sortBy = by
	case "f":
		d.frozen = !d.frozen
		if !d.frozen {
			d.advance(d.held)
			d.held = 0
		}
	default:
		return false
	}
	return true
}

func (d *drill) handleTyping(k keymap.Key, n int) bool {
	l := d.top()
	switch k.Name {
	case "esc":
		if d.typing == "filter" {
			l.filter = ""
		}
		d.typing = ""
	case "enter":
		if d.typing == "command" && !d.run() {
			return true
		}
		d.typing = ""
	case "tab":
		if c := d.complete(); d.typing == "command" && c != "" {
			d.entry.set(c)
		}
	default:
		if d.typing == "filter" && l.at.arrows(k, n) {
			if rows := d.rows(); len(rows) > 0 {
				l.picked = rows[l.at.at()].id
			}
			return true
		}
		d.problem = ""
		used := d.entry.handle(k)
		if d.typing == "filter" {
			l.filter = d.entry.value()
		}
		return used
	}
	return true
}

func (d *drill) run() bool {
	name := strings.TrimSpace(d.entry.value())
	if c := d.complete(); c != "" {
		name = c
	}
	switch name {
	case "":
		return true
	case "pipelines", "failed", "running":
		d.stack = []*level{{kind: "pipelines"}}
		if name != "pipelines" {
			d.top().filter = name
		}
		return true
	}
	for _, j := range d.root {
		if j.id == name {
			d.stack = []*level{{kind: "pipelines", picked: j.id}, {kind: "runs", parent: j.id}}
			return true
		}
	}
	d.problem = "no view called " + name
	return false
}

func (d *drill) open(j job) {
	l := d.top()
	switch l.kind {
	case "pipelines":
		d.stack = append(d.stack, &level{kind: "runs", parent: j.id})
	case "runs":
		d.stack = append(d.stack, &level{kind: "steps", parent: l.parent + "/" + j.id})
	default:
		d.reader = true
	}
}

func (d *drill) tick(now time.Time) bool {
	n := d.clock.steps(now, time.Second)
	if n == 0 {
		return false
	}
	if d.frozen {
		d.held += n
		return true
	}
	d.advance(n)
	return true
}

func (d *drill) advance(secs int) {
	var walk func(js []job)
	walk = func(js []job) {
		for i := range js {
			if js[i].state == "running" {
				js[i].secs += secs
				js[i].cents += secs * (1 + js[i].secs%2) / 3
			}
			walk(js[i].kids)
		}
	}
	walk(d.root)
}

func (d *drill) draw(c canvas, p render.Palette) {
	if tooSmall(c, 36, 8, p) {
		return
	}
	rows := d.rows()
	d.settle(rows)
	l := d.top()
	d.drawAddress(c, p)
	total := len(d.find(l.parent))
	state := []span{tx(fmt.Sprintf("%d/%d", min(l.at.at()+1, len(rows)), len(rows)), p.TextDim)}
	if l.filter != "" {
		state = []span{tx(fmt.Sprintf("%d of %d", len(rows), total), p.TextDim)}
	}
	if d.frozen {
		state = append([]span{bo("PAUSED", p.Amber), tx(fmt.Sprintf(" %ds behind   ", d.held), p.TextDim)}, state...)
	}
	c.right(c.w()-1, 0, state...)
	body := c.sub(0, 2, c.w(), c.h()-4)
	switch {
	case d.reader && len(rows) > 0:
		d.drawStep(body, rows[l.at.at()], p)
	case total == 0:
		body.text(1, 0, "slack-digest has never run.", p.TextDim)
		body.text(1, 1, "It starts for the first time at 18:00. Press esc to go back.", p.Muted)
	case len(rows) == 0:
		body.text(1, 0, "No "+l.kind+" match "+l.filter+".", p.TextDim)
		body.text(1, 1, "Press esc to clear the filter.", p.Muted)
	default:
		d.drawTable(body, rows, p)
	}
	y := c.h() - 2
	switch d.typing {
	case "filter":
		c.bold(1, y, "/", p.Accent)
		d.entry.draw(c, 3, y, c.w()-4, "name or state", p)
	case "command":
		c.bold(1, y, ":", p.Accent)
		if rest := strings.TrimPrefix(d.complete(), d.entry.value()); d.complete() != "" {
			c.text(3+width(d.entry.value()), y, rest, p.Muted)
		}
		d.entry.draw(c, 3, y, c.w()-4, "pipelines, failed, running, or a pipeline name", p)
		if d.problem != "" {
			c.right(c.w()-1, y, tx("✗ "+d.problem, p.Rose))
		}
	default:
		if l.filter != "" {
			c.spans(1, y, c.w()-2, bo("/ ", p.Accent), tx(l.filter, p.TextDim))
		}
	}
	footer(c, c.h()-1, d.hints(), p)
}

// drawAddress shows where you are on the stack; the last part is the current view.
func (d *drill) drawAddress(c canvas, p render.Palette) {
	path := []string{"pipelines"}
	if l := d.top(); l.parent != "" {
		path = append(path, strings.Split(l.parent, "/")...)
	}
	if d.reader {
		path = append(path, d.top().picked)
	}
	var out []span
	for i, part := range path {
		if i == len(path)-1 {
			out = append(out, bo(part, p.Text))
			break
		}
		out = append(out, tx(part, p.TextDim), tx(" › ", p.Muted))
	}
	c.spans(1, 0, c.w()-20, out...)
}

func (d *drill) drawTable(c canvas, rows []job, p render.Palette) {
	type col struct {
		key, title string
		x, w       int
		right      bool
	}
	costX, timeX := c.w()-8, c.w()-17
	stateX := max(c.w()*2/5, 20)
	cols := []col{{"name", "Name", 1, stateX - 3, false}, {"state", "State", stateX, 10, false}, {"time", "Time", timeX, 7, true}}
	progress := d.top().kind != "steps" && timeX-stateX > 34
	if c.w() >= 48 {
		cols = append(cols, col{"cost", "Cost", costX, 7, true})
	}
	for _, h := range cols {
		title, fg := h.title, p.Muted
		if h.key == d.sortBy {
			fg = p.Text
			title += map[bool]string{true: " ▾", false: " ▴"}[h.right]
		}
		if h.right {
			c.right(h.x+h.w, 0, tx(title, fg))
		} else {
			c.text(h.x, 0, title, fg)
		}
	}
	if progress {
		c.text(stateX+12, 0, "Steps", p.Muted)
	}
	list := c.sub(0, 1, c.w(), c.h()-1)
	from, to := d.top().at.window(len(rows), list.h())
	for y, j := range rows[from:to] {
		row := list.sub(0, y, list.w(), 1)
		fg := p.TextDim
		if from+y == d.top().at.at() {
			row.fill(p.FocusBg)
			fg = p.Text
		}
		hits, _, _ := fuzzy(d.top().filter, j.name)
		row.spans(1, 0, stateX-3, marked(j.name, hits, fg, p.Accent)...)
		row.put(stateX, 0, 10, j.state, stateColor(j.state, p), 0)
		if progress {
			x := stateX + 12
			row.right(x+5, 0, tx(fmt.Sprintf("%d/%d", j.done, j.total), p.TextDim))
			w := min(timeX-x-10, 24)
			row.rail(x+7, 0, w, float64(j.done)/float64(max(j.total, 1)), stateColor(j.state, p), p.SurfaceHi)
		}
		row.right(timeX+7, 0, tx(clockText(j.secs), p.TextDim))
		if c.w() >= 48 {
			row.right(costX+7, 0, tx(fmt.Sprintf("$%.2f", float64(j.cents)/100), p.TextDim))
		}
	}
}

func (d *drill) drawStep(c canvas, j job, p render.Palette) {
	c.spans(1, 0, c.w()-2, tx("State     ", p.Muted), tx(j.state, stateColor(j.state, p)))
	c.spans(1, 1, c.w()-2, tx("Time      ", p.Muted), tx(clockText(j.secs), p.Text))
	c.spans(1, 2, c.w()-2, tx("Cost      ", p.Muted), tx(fmt.Sprintf("$%.2f", float64(j.cents)/100), p.Text))
	c.bold(1, 4, "Log", p.Text)
	for i, l := range j.lines {
		fg := p.TextDim
		if j.state == "failed" && i >= 3 {
			fg = p.Rose
		}
		c.put(1, 5+i, c.w()-2, l, fg, 0)
	}
}

func clockText(secs int) string {
	if secs == 0 {
		return "–"
	}
	return fmt.Sprintf("%d:%02d", secs/60, secs%60)
}
