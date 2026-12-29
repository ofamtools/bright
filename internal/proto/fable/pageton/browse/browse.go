// Package browse is the list of the Pageton set: a task table with number-key
// sorting, a live filter of several terms, marks, and delete behind a confirm
// that names its target, with one level of undo.
package browse

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

// column is a table column with the typed value that sorts it.
type column struct {
	col  ui.Col
	text func(sample.Task) string
	less func(a, b sample.Task) int
}

var statusOrder = []string{"open", "queued", "in_progress", "review", "blocked", "done"}

var columns = []column{
	{ui.Col{Title: "ID", W: 5}, func(t sample.Task) string { return t.ID }, nil},
	{ui.Col{Title: "Title"}, func(t sample.Task) string { return t.Title }, nil},
	{ui.Col{Title: "Status", W: 11}, func(t sample.Task) string { return ui.Words(t.Status) },
		func(a, b sample.Task) int {
			return cmp.Compare(slices.Index(statusOrder, a.Status), slices.Index(statusOrder, b.Status))
		}},
	{ui.Col{Title: "Project", W: 9, Drop: 70}, func(t sample.Task) string { return t.Project }, nil},
	{ui.Col{Title: "Prio", W: 6}, func(t sample.Task) string { return t.Prio }, nil},
	{ui.Col{Title: "Owner", W: 15, Drop: 78}, func(t sample.Task) string { return t.Owner }, nil},
	{ui.Col{Title: "Lanes", W: 7, Right: true, Drop: 58}, func(t sample.Task) string { return ui.Count(t.Lanes) },
		func(a, b sample.Task) int { return cmp.Compare(a.Lanes, b.Lanes) }},
}

type view struct {
	tasks   []sample.Task
	undo    []sample.Task // the rows before the last delete, or nil
	marks   map[string]bool
	terms   []string // committed filter terms; all must match
	input   kit.Input
	typing  bool
	history []string
	back    int // steps back in history while typing
	sorted  int // column, or -1 for the natural order
	desc    bool
	cur     kit.Cursor
	confirm bool
	toast   kit.Toast
	help    ui.Help
}

// New returns the list component.
func New() proto.Component {
	v := &view{tasks: sample.Tasks(), marks: map[string]bool{}, input: kit.NewInput(""), sorted: -1}
	return kit.New(proto.KindList, "Tasks", "A data table: 1-7 sorts, / filters live with several terms, space marks, x deletes after a confirm, u undoes.", 44, 12, v)
}

// rows is the filtered and sorted view of the tasks. The tasks keep their own order.
func (v *view) rows() []sample.Task {
	terms := v.terms
	if live := strings.TrimSpace(v.input.Text()); v.typing && live != "" {
		terms = append(slices.Clone(terms), live)
	}
	var out []sample.Task
	for _, t := range v.tasks {
		if matches(t, terms) {
			out = append(out, t)
		}
	}
	if v.sorted >= 0 {
		col := columns[v.sorted]
		slices.SortStableFunc(out, func(a, b sample.Task) int {
			n := cmp.Compare(col.text(a), col.text(b))
			if col.less != nil {
				n = col.less(a, b)
			}
			if v.desc {
				return -n
			}
			return n
		})
	}
	return out
}

func matches(t sample.Task, terms []string) bool {
	var cells []string
	for _, c := range columns {
		cells = append(cells, c.text(t))
	}
	hay := strings.ToLower(strings.Join(cells, "\n"))
	for _, term := range terms {
		if !strings.Contains(hay, strings.ToLower(term)) {
			return false
		}
	}
	return true
}

// targets are the rows a delete would remove: the marked ones, or the one under the cursor.
func (v *view) targets() []sample.Task {
	rows := v.rows()
	var out []sample.Task
	for _, t := range rows {
		if v.marks[t.ID] {
			out = append(out, t)
		}
	}
	if len(out) == 0 && len(rows) > 0 {
		out = append(out, rows[v.cur.At(len(rows))])
	}
	return out
}

func (v *view) Hints() []proto.Hint {
	switch {
	case v.help.Open():
		return v.help.Hints()
	case v.confirm:
		return kit.Hints("y", "delete", "n/esc", "keep")
	case v.typing:
		hs := kit.Hints("type", "filter", "enter", "keep term")
		if v.input.Empty() && len(v.terms) > 0 {
			hs = append(hs, kit.Hints("backspace", "drop term")...)
		}
		if len(v.history) > 0 {
			hs = append(hs, kit.Hints("up/down", "history")...)
		}
		return append(hs, kit.Hints("esc", "clear filter")...)
	}
	hs := kit.Hints("j/k", "move", "/", "filter", "1", "sort 1-7")
	if len(v.rows()) > 0 {
		hs = append(hs, kit.Hints("space", "mark", "x", "delete")...)
	}
	if v.undo != nil {
		hs = append(hs, kit.Hints("u", "undo")...)
	}
	if len(v.terms) > 0 {
		hs = append(hs, kit.Hints("esc", "clear filter")...)
	}
	return append(hs, kit.Hints("?", "keys")...)
}

func (v *view) keys() []ui.Group {
	return []ui.Group{
		{Name: "Tasks", Keys: kit.Hints("j/k  up/down", "move", "g/G", "first, last row",
			"1 … 7", "sort by that column: up, down, off", "/", "filter; enter keeps a term, all terms must match",
			"space", "mark the row", "a/A", "mark all shown, clear marks",
			"x", "delete the marked rows, or this one", "u", "undo the last delete")},
		{Name: "Everywhere", Keys: kit.Hints("?", "this list", "esc", "clear the filter, then go back")},
	}
}

func (v *view) Handle(k keymap.Key) bool {
	// While a term is typed or a delete asks, ? is theirs.
	if (v.help.Open() || !v.confirm && !v.typing) && v.help.Key(k) {
		return true
	}
	v.toast.Clear()
	switch {
	case v.confirm:
		v.confirm = false
		if k.Name == "y" {
			v.remove()
		}
		return true
	case v.typing:
		return v.filterKey(k)
	}
	rows := v.rows()
	switch k.Name {
	case "/", "ctrl+f":
		v.typing, v.back = true, 0
	case "esc":
		if len(v.terms) == 0 {
			return false
		}
		v.terms = nil
	case "space":
		if len(rows) > 0 {
			at := v.cur.At(len(rows))
			v.marks[rows[at].ID] = !v.marks[rows[at].ID]
			v.cur.Set(at + 1)
		}
	case "a":
		for _, t := range rows {
			v.marks[t.ID] = true
		}
	case "A":
		clear(v.marks)
	case "x":
		v.confirm = len(rows) > 0
	case "u":
		if v.undo == nil {
			return false
		}
		n := len(v.undo) - len(v.tasks)
		v.tasks, v.undo = v.undo, nil
		v.toast.OK("Brought back " + ui.Plural(n, "task"))
	default:
		if k.Rune >= '1' && int(k.Rune-'1') < len(columns) {
			v.sortBy(int(k.Rune - '1'))
			return true
		}
		return v.cur.Key(k, len(rows))
	}
	return true
}

// sortBy turns one column through ascending, descending and the natural order.
func (v *view) sortBy(col int) {
	switch {
	case v.sorted != col:
		v.sorted, v.desc = col, false
	case !v.desc:
		v.desc = true
	default:
		v.sorted, v.desc = -1, false
	}
}

func (v *view) filterKey(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		v.typing, v.terms = false, nil
		v.input.Clear()
	case "enter":
		term := strings.TrimSpace(v.input.Text())
		if term == "" {
			v.typing = false
			break
		}
		v.terms = append(v.terms, term)
		if n := len(v.history); n == 0 || v.history[n-1] != term {
			v.history = append(v.history, term)
		}
		v.input.Clear()
		v.back = 0
	case "backspace":
		if v.input.Empty() && len(v.terms) > 0 {
			v.terms = v.terms[:len(v.terms)-1]
			break
		}
		v.input.Key(k)
	case "up", "down":
		if k.Name == "up" {
			v.back = min(v.back+1, len(v.history))
		} else {
			v.back = max(v.back-1, 0)
		}
		v.input.Clear()
		if v.back > 0 {
			v.input.Set(v.history[len(v.history)-v.back])
		}
	case "tab", "backtab", "pgup", "pgdn":
	default:
		v.input.Key(k)
	}
	v.cur.Set(0)
	return true
}

func (v *view) remove() {
	gone := map[string]bool{}
	for _, t := range v.targets() {
		gone[t.ID] = true
	}
	v.undo = v.tasks
	v.tasks = slices.DeleteFunc(slices.Clone(v.tasks), func(t sample.Task) bool { return gone[t.ID] })
	clear(v.marks)
	v.toast.OK("Deleted " + ui.Plural(len(gone), "task") + " · u undoes")
}

func (v *view) Tick(now time.Time) bool { return v.toast.Tick(now) }
