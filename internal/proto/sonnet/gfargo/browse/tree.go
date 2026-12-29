// Package browse holds the list and the record templates of the set.
package browse

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

type task struct{ project, id, title, state, prio string }

// tree is a two-level list: projects and their tasks, filtered without losing
// the parents, with marks and undo.
type tree struct {
	tasks   []task
	closed  map[string]bool
	marked  map[string]bool
	cur     kit.Cursor
	filter  kit.Input
	typing  bool
	confirm bool
	undo    [][]task
	toast   kit.Toast
}

// treeRow is a project row (task < 0) or a task row.
type treeRow struct {
	project string
	task    int
}

// Tree is the list.
func Tree() proto.Component {
	var tasks []task
	for _, x := range sample.Tasks() {
		state := x.Status
		if state == "in_progress" {
			state = "running"
		}
		tasks = append(tasks, task{x.Project, x.ID, x.Title, state, x.Prio})
	}
	slices.SortStableFunc(tasks, func(a, b task) int { return strings.Compare(a.project, b.project) })
	return kit.New(proto.KindList, "Task tree",
		"Fold projects with h and l, filter with /, mark with space, delete and take it back.", 40, 9,
		&tree{
			tasks:  tasks,
			closed: map[string]bool{"docs": true},
			marked: map[string]bool{},
			filter: kit.NewInput(""),
		})
}

func (t *tree) hit(x task) bool {
	q := strings.ToLower(t.filter.Text())
	return strings.Contains(strings.ToLower(x.title+" "+x.id+" "+x.state), q)
}

// rows keeps every parent of a match visible and open while a filter is set.
func (t *tree) rows() []treeRow {
	var out []treeRow
	last := ""
	for i, x := range t.tasks {
		if !t.hit(x) {
			continue
		}
		if x.project != last {
			last = x.project
			out = append(out, treeRow{x.project, -1})
		}
		if !t.closed[x.project] || !t.filter.Empty() {
			out = append(out, treeRow{x.project, i})
		}
	}
	return out
}

func (t *tree) here() (treeRow, bool) {
	rows := t.rows()
	if len(rows) == 0 {
		return treeRow{task: -1}, false
	}
	return rows[t.cur.At(len(rows))], true
}

// targets are the marked tasks, or else the one under the cursor.
func (t *tree) targets() []string {
	var out []string
	for _, x := range t.tasks {
		if t.marked[x.id] {
			out = append(out, x.id)
		}
	}
	if r, ok := t.here(); ok && len(out) == 0 && r.task >= 0 {
		out = []string{t.tasks[r.task].id}
	}
	return out
}

func (t *tree) Hints() []proto.Hint {
	switch {
	case t.confirm:
		return kit.Hints("y", "delete", "n/esc", "keep")
	case t.typing:
		return kit.Hints("type", "filter", "enter", "keep", "esc", "clear")
	}
	var h []proto.Hint
	r, ok := t.here()
	if ok {
		h = kit.Hints("j/k", "move")
		if r.task < 0 {
			h = append(h, kit.Hints("h/l", "fold")...)
		} else {
			h = append(h, kit.Hints("space", "mark", "h", "parent")...)
		}
		if len(t.targets()) > 0 {
			h = append(h, kit.Hints("d", "delete")...)
		}
	}
	h = append(h, kit.Hints("/", "filter")...)
	if len(t.undo) > 0 {
		h = append(h, kit.Hints("u", "undo")...)
	}
	if !t.filter.Empty() || len(t.marked) > 0 {
		h = append(h, kit.Hints("esc", "clear")...)
	}
	return h
}

func (t *tree) Handle(k keymap.Key) bool {
	if t.confirm {
		if k.Name == "y" {
			gone := t.targets()
			t.undo = append(t.undo, slices.Clone(t.tasks))
			t.tasks = slices.DeleteFunc(t.tasks, func(x task) bool { return slices.Contains(gone, x.id) })
			clear(t.marked)
			t.toast.OK("deleted " + strconv.Itoa(len(gone)) + " · u undoes")
		}
		t.confirm = false
		return true
	}
	if t.typing {
		switch k.Name {
		case "esc":
			t.filter.Clear()
			t.typing = false
		case "enter":
			t.typing = false
		case "up", "down":
			t.cur.Key(k, len(t.rows()))
		default:
			if t.filter.Key(k) {
				t.cur.Set(1) // the first match, below its project
			}
		}
		return true
	}
	if t.cur.Key(k, len(t.rows())) {
		return true
	}
	r, ok := t.here()
	switch k.Name {
	case "/":
		t.typing = true
	case "u":
		if n := len(t.undo); n > 0 {
			t.tasks, t.undo = t.undo[n-1], t.undo[:n-1]
			t.toast.OK("restored")
		}
	case "d":
		t.confirm = len(t.targets()) > 0
	case "space":
		if ok && r.task >= 0 {
			id := t.tasks[r.task].id
			if t.marked[id] {
				delete(t.marked, id)
			} else {
				t.marked[id] = true
			}
		}
	case "h", "left":
		switch {
		case !ok:
		case r.task < 0:
			t.closed[r.project] = true
		default:
			t.cur.Set(slices.Index(t.rows(), treeRow{r.project, -1}))
		}
	case "l", "right", "enter":
		if ok && r.task < 0 {
			t.closed[r.project] = k.Name == "enter" && !t.closed[r.project]
		}
	case "esc":
		switch {
		case !t.filter.Empty():
			t.filter.Clear()
		case len(t.marked) > 0:
			clear(t.marked)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (t *tree) Tick(now time.Time) bool { return t.toast.Tick(now) }

func (t *tree) Draw(p kit.Pen) {
	c := p.Pal()
	rows := t.rows()
	at := t.cur.At(len(rows))
	matched := 0
	for _, x := range t.tasks {
		if t.hit(x) {
			matched++
		}
	}
	x := p.Bold(1, 0, "Tasks", c.Text)
	count := strconv.Itoa(matched) + "/" + strconv.Itoa(len(t.tasks))
	if n := len(t.marked); n > 0 {
		count = strconv.Itoa(n) + " marked · " + count
	}
	p.Right(p.W()-kit.Width(count)-1, 0, kit.Width(count), count, c.TextDim)
	if t.typing || !t.filter.Empty() {
		p.Bold(x+2, 0, "/", p.Focus())
		t.filter.Draw(p, x+4, 0, p.W()-x-kit.Width(count)-6, t.typing, "title, id or state")
	}
	tw := p.W() - 27
	p.Put(5, 1, "ID", c.TextDim)
	p.Put(12, 1, "Title", c.TextDim)
	p.Put(12+tw+1, 1, "Pri", c.TextDim)
	p.Put(12+tw+6, 1, "State", c.TextDim)
	list := p.Sub(0, 2, p.W(), p.H()-3)
	if len(rows) == 0 {
		msg := "No tasks left. u brings the last ones back."
		if !t.filter.Empty() {
			msg = "Nothing matches \"" + t.filter.Text() + "\". esc clears the filter."
		}
		list.Put(1, 1, msg, c.TextDim)
	}
	from, to := t.cur.Window(len(rows), list.H())
	for y, r := range rows[from:to] {
		line := list.Sub(0, y, list.W(), 1)
		if from+y == at {
			line = list.Select(y, true)
		}
		if r.task < 0 {
			mark, n := "▾", 0
			if t.closed[r.project] && t.filter.Empty() {
				mark = "▸"
			}
			for _, k := range t.tasks {
				if k.project == r.project && t.hit(k) {
					n++
				}
			}
			line.Put(1, 0, mark, c.TextDim)
			end := line.Bold(3, 0, r.project, c.Text)
			line.Put(end+1, 0, strconv.Itoa(n), c.TextDim)
			continue
		}
		x := t.tasks[r.task]
		join := "├─"
		if from+y+1 >= len(rows) || rows[from+y+1].task < 0 {
			join = "└─"
		}
		line.Put(1, 0, join, c.Border)
		if t.marked[x.id] {
			line.Bold(3, 0, "*", c.Accent)
		}
		word, fg := kit.Word(p, x.state)
		text := c.Text
		if x.state == "done" {
			text = c.Muted
		}
		line.Cell(5, 0, 5, x.id, c.TextDim)
		line.Cell(12, 0, tw, x.title, text)
		line.Cell(12+tw+1, 0, 3, x.prio, c.TextDim)
		line.Cell(12+tw+6, 0, 8, word, fg)
	}
	foot := p.Sub(0, p.H()-1, p.W(), 1)
	if t.confirm {
		ids := t.targets()
		x := foot.Bold(1, 0, "Delete "+strings.Join(ids, " ")+"? ", c.Amber)
		foot.Put(x, 0, "[y/N]", c.Text)
		return
	}
	t.toast.Draw(foot, 1, 0, foot.W()-2)
}
