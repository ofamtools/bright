// Package tasklist is the list of the set: filter, mark several rows, act on
// them, and take the action back.
package tasklist

import (
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/keys"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/render"
)

const (
	sortListed = iota
	sortPrio
	sortStatus
	sortCount
)

// placed is an archived task and the row it came from.
type placed struct {
	at   int
	task sample.Task
}

type view struct {
	rows    []sample.Task
	total   int
	marks   map[string]bool
	cur     kit.Cursor
	selID   string
	filter  kit.Input
	typing  bool
	sort    int
	open    bool
	confirm bool
	undo    [][]placed
	toast   kit.Toast
	board   *keys.Board
}

// New returns the list with fresh state.
func New() proto.Component {
	return kit.New(proto.KindList, "Task list",
		"Filter with /, mark rows with space, archive them with d and take it back with u.",
		44, 12, newView())
}

func newView() *view {
	v := &view{rows: sample.Tasks(), marks: map[string]bool{}, filter: kit.NewInput("")}
	v.total = len(v.rows)
	v.board = keys.New(v.prompts(), keys.Move("Move", "move", v.browsing, v.move), v.actions(), v.entry())
	v.board.HelpWhen(func() bool { return !v.confirm })
	v.settle()
	return v
}

// browsing is the plain list: no prompt and no text field has the keyboard.
func (v *view) browsing() bool { return !v.confirm && !v.typing }

// prompts are the layers esc takes off, one at a time: the prompt, the open
// task, the filter, the marks. Only the top one shows its hint.
func (v *view) prompts() []keys.Bind {
	filtered := func() bool { return v.browsing() && !v.open && !v.filter.Empty() }
	marked := func() bool { return v.browsing() && !v.open && v.filter.Empty() && len(v.marks) > 0 }
	return []keys.Bind{
		{Keys: "y", Label: "archive", Desc: "Archive them", Group: "Prompt", When: func() bool { return v.confirm }, Do: v.archive},
		{Keys: "n/enter/esc", Label: "keep", Desc: "Keep them", Group: "Prompt", When: func() bool { return v.confirm }, Do: func() { v.confirm = false }},
		{Keys: "esc/q/h/left", Hint: "esc/q", Label: "back", Desc: "Back to the list", Group: "Task", When: func() bool { return v.open && v.browsing() }, Do: func() { v.open = false }},
		{Keys: "esc", Label: "clear filter", Group: "Filter", When: filtered, Do: v.filter.Clear},
		{Keys: "esc", Label: "unmark all", Group: "Marks", When: marked, Do: func() { clear(v.marks) }},
	}
}

func (v *view) actions() []keys.Bind {
	list := func() bool { return v.browsing() && !v.open }
	rows := func() bool { return list() && len(v.visible()) > 0 }
	return []keys.Bind{
		{Keys: "space", Label: "mark", Desc: "Mark the row and go down", Group: "Marks", When: rows, Do: v.mark},
		{Keys: "enter/l/right", Hint: "enter", Label: "open", Desc: "Open the task", Group: "Task", When: rows, Do: func() { v.open = true }},
		{Keys: "/", Label: "filter", Desc: "Filter the list", Group: "Filter", When: list, Do: func() { v.typing = true }},
		{Keys: "d", Label: "archive", Desc: "Archive the marked rows, or this one (asks first)", Group: "Task", When: func() bool { return v.browsing() && len(v.visible()) > 0 }, Do: func() { v.confirm = true }},
		{Keys: "u", Label: "undo", Desc: "Bring back the last archive", Group: "Task", When: func() bool { return v.browsing() && len(v.undo) > 0 }, Do: v.restore},
		{Keys: "s", Label: "sort", Desc: "Sort as listed, by priority or by status", Group: "Task", When: list, Do: v.resort},
		{Keys: "*", Label: "invert", Desc: "Swap marked and unmarked rows", Group: "Marks", Quiet: true, When: rows, Do: v.invert},
	}
}

// entry is the filter field. While it has the keyboard, letters are text.
func (v *view) entry() []keys.Bind {
	typing := func() bool { return v.typing }
	return []keys.Bind{
		{Keys: "type", Label: "filter", Group: "Filter", When: typing, Text: func(k keymap.Key) { v.filter.Key(k) }},
		{Keys: "esc", Label: "clear", Desc: "Clear the filter", Group: "Filter", When: typing, Do: func() { v.filter.Clear(); v.typing = false }},
		{Keys: "enter", Label: "keep", Desc: "Keep the filter and go to the rows", Group: "Filter", When: typing, Do: func() { v.typing = false }},
		{Keys: "down", Hint: "up/down", Label: "move", Desc: "Next row", Group: "Filter", When: typing, Do: func() { v.move(1) }},
		{Keys: "up", Desc: "Previous row", Group: "Filter", Quiet: true, When: typing, Do: func() { v.move(-1) }},
	}
}

func (v *view) Hints() []proto.Hint { return v.board.Hints() }

func (v *view) Handle(k keymap.Key) bool {
	used := v.board.Handle(k)
	v.settle()
	return used
}

func (v *view) Tick(now time.Time) bool { return v.toast.Tick(now) }

// ownerWord is how the list writes the owner of a task.
func ownerWord(t sample.Task) string {
	if t.Owner == "" {
		return "nobody"
	}
	return t.Owner
}

// match looks at the words the list shows, not at the values behind them.
func match(q string, t sample.Task) bool {
	status, _ := sheet.State(render.Palette{}, t.Status)
	for _, s := range []string{t.ID, t.Title, status, t.Project, ownerWord(t)} {
		if _, _, ok := sheet.Match(q, s); ok {
			return true
		}
	}
	return false
}

var prioRank = map[string]int{"p0": 0, "p1": 1, "p2": 2, "p3": 3}

// visible returns the rows that match the filter, in the chosen sort.
func (v *view) visible() []sample.Task {
	var out []sample.Task
	for _, t := range v.rows {
		if match(v.filter.Text(), t) {
			out = append(out, t)
		}
	}
	switch v.sort {
	case sortPrio:
		slices.SortStableFunc(out, func(a, b sample.Task) int { return prioRank[a.Prio] - prioRank[b.Prio] })
	case sortStatus:
		slices.SortStableFunc(out, func(a, b sample.Task) int { return cmpString(a.Status, b.Status) })
	}
	return out
}

func cmpString(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// settle keeps the selection on the same task. When that task is gone, the
// row at the same place takes over: its nearest neighbour.
func (v *view) settle() {
	vis := v.visible()
	if len(vis) == 0 {
		v.open = false
		return
	}
	if i := slices.IndexFunc(vis, func(t sample.Task) bool { return t.ID == v.selID }); i >= 0 {
		v.cur.Set(i)
		return
	}
	v.selID = vis[v.cur.At(len(vis))].ID
}

func (v *view) move(d int) {
	if vis := v.visible(); len(vis) > 0 {
		v.cur.Set(kit.Clamp(v.cur.At(len(vis))+d, 0, len(vis)-1))
		v.selID = vis[v.cur.At(len(vis))].ID
	}
}

func (v *view) mark() {
	if v.marks[v.selID] {
		delete(v.marks, v.selID)
	} else {
		v.marks[v.selID] = true
	}
	v.move(1)
}

func (v *view) invert() {
	for _, t := range v.visible() {
		if v.marks[t.ID] {
			delete(v.marks, t.ID)
		} else {
			v.marks[t.ID] = true
		}
	}
}

func (v *view) resort() {
	v.sort = (v.sort + 1) % sortCount
	v.toast.OK("sorted " + [sortCount]string{"as listed", "by priority", "by status"}[v.sort])
}

// targets are the tasks an action applies to: the marked ones, else this one.
func (v *view) targets() []string {
	var out []string
	for _, t := range v.rows {
		if v.marks[t.ID] {
			out = append(out, t.ID)
		}
	}
	if len(out) == 0 {
		out = append(out, v.selID)
	}
	return out
}

func count(n int) string {
	if n == 1 {
		return "1 task"
	}
	return strconv.Itoa(n) + " tasks"
}

func (v *view) archive() {
	ids := v.targets()
	var gone []placed
	var kept []sample.Task
	for i, t := range v.rows {
		if slices.Contains(ids, t.ID) {
			gone = append(gone, placed{i, t})
		} else {
			kept = append(kept, t)
		}
	}
	v.rows, v.undo = kept, append(v.undo, gone)
	clear(v.marks)
	v.confirm, v.open = false, false
	v.toast.OK("archived " + count(len(gone)) + "; u brings them back")
}

func (v *view) restore() {
	last := v.undo[len(v.undo)-1]
	v.undo = v.undo[:len(v.undo)-1]
	for _, g := range last {
		v.rows = slices.Insert(v.rows, min(g.at, len(v.rows)), g.task)
	}
	v.selID = last[0].task.ID
	v.toast.OK("restored " + count(len(last)))
}
