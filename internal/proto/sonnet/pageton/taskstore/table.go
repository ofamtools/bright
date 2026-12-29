// Package taskstore is the sortable, filtered, paged task table.
package taskstore

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/shell"
	"ofam.dev/o-term/vt"
)

const storeRows = 240

var statuses = []string{"open", "queued", "in_progress", "review", "blocked", "done"}

type column struct {
	name  string
	width int // 0 takes what is left
	text  func(sample.Task) string
	order func(a, b sample.Task) int
}

func by(text func(sample.Task) string) func(a, b sample.Task) int {
	return func(a, b sample.Task) int { return strings.Compare(text(a), text(b)) }
}

var columns = func() []column {
	id := func(t sample.Task) string { return t.ID }
	title := func(t sample.Task) string { return t.Title }
	status := func(t sample.Task) string { return t.Status }
	project := func(t sample.Task) string { return t.Project }
	lanes := func(t sample.Task) string { return strconv.Itoa(t.Lanes) }
	return []column{
		{"id", 6, id, by(id)},
		{"title", 0, title, by(title)},
		{"status", 11, status, by(status)},
		{"project", 10, project, by(project)},
		{"lanes", 8, lanes, func(a, b sample.Task) int { return cmp.Compare(a.Lanes, b.Lanes) }},
	}
}()

type store struct {
	toast   *kit.Toast
	rows    []sample.Task
	marked  map[string]bool
	terms   []string
	history []string
	recall  int
	query   kit.Input
	typing  bool
	// sortBy is a column number from 1, or 0 for the stored order.
	sortBy, desc, at, size int
	undo                   []sample.Task
}

// New is the task table.
func New() proto.Component {
	var rows []sample.Task
	base := sample.Tasks()
	for i := range storeRows {
		t := base[i%len(base)]
		t.ID = "T-" + strconv.Itoa(100+i)
		t.Lanes = (t.Lanes + i/len(base)) % 5
		rows = append(rows, t)
	}
	toast := &kit.Toast{}
	s := &store{toast: toast, rows: rows, marked: map[string]bool{}, query: kit.NewInput(""), size: 10}
	return shell.New(proto.KindList, "Task store", "240 rows: sort by column number, stack filter words as chips, page, mark and set a status.", toast, s)
}

// shown is the filtered and then sorted result; paging slices it.
func (s *store) shown() []sample.Task {
	terms := append(slices.Clone(s.terms), strings.Fields(s.query.Text())...)
	var out []sample.Task
	for _, t := range s.rows {
		hay := strings.ToLower(t.ID + " " + t.Title + " " + t.Status + " " + t.Project)
		if !slices.ContainsFunc(terms, func(w string) bool { return !strings.Contains(hay, strings.ToLower(w)) }) {
			out = append(out, t)
		}
	}
	if s.sortBy > 0 {
		order := columns[s.sortBy-1].order
		slices.SortStableFunc(out, func(a, b sample.Task) int {
			if s.desc == 1 {
				return order(b, a)
			}
			return order(a, b)
		})
	}
	return out
}

func (s *store) Crumbs() []string    { return []string{"Bright", "Store", "Tasks"} }
func (s *store) Typing() bool        { return s.typing }
func (s *store) Tick(time.Time) bool { return false }
func (s *store) State(p kit.Pen) (string, vt.Color) {
	if len(s.marked) > 0 {
		return fmt.Sprintf("◆ %d marked", len(s.marked)), p.Pal().Text
	}
	return "● loaded", p.Pal().Emerald
}

func (s *store) Context() string {
	n := len(s.shown())
	s.at = kit.Clamp(s.at, 0, n-1)
	first := s.at/s.size*s.size + 1
	out := fmt.Sprintf("rows %d–%d of %d", min(first, n), min(first+s.size-1, n), n)
	if n < len(s.rows) {
		out += fmt.Sprintf(" (of %d stored)", len(s.rows))
	}
	if s.sortBy > 0 {
		out += " · by " + columns[s.sortBy-1].name + []string{" ▲", " ▼"}[s.desc]
	}
	return out
}

func (s *store) Keys() []proto.Hint {
	if s.typing {
		return kit.Hints("type", "word", "enter", "add chip", "up/down", "history", "esc", "clear all")
	}
	keys := kit.Hints("j/k", "move", "/", "filter", "1/2/3/4/5", "sort", "space", "mark", "s", "status")
	if s.undo != nil {
		keys = append(keys, proto.Hint{Key: "u", Label: "undo"})
	}
	keys = append(keys, kit.Hints("[/]", "page", "{/}", "first/last page")...)
	if len(s.terms) > 0 {
		keys = append(keys, proto.Hint{Key: "backspace", Label: "drop chip"})
	}
	if len(s.terms) > 0 || len(s.marked) > 0 {
		keys = append(keys, proto.Hint{Key: "esc", Label: "clear"})
	}
	return keys
}

func (s *store) typed(k keymap.Key) bool {
	switch k.Name {
	case "enter":
		if t := strings.TrimSpace(s.query.Text()); t != "" {
			s.terms = append(s.terms, strings.Fields(t)...)
			s.history = append(s.history, t)
		}
		s.query.Clear()
		s.typing = false
	case "esc":
		s.query.Clear()
		s.terms, s.typing, s.at = nil, false, 0
	case "up", "down":
		if len(s.history) == 0 {
			return true
		}
		step := 1
		if k.Name == "up" {
			step = -1
		}
		s.recall = kit.Clamp(s.recall+step, 0, len(s.history))
		if s.recall == len(s.history) {
			s.query.Clear()
		} else {
			s.query.Set(s.history[s.recall])
		}
	default:
		if !s.query.Key(k) {
			return false
		}
		s.at = 0
	}
	return true
}

// advance moves the marked rows, or the one under the cursor, to their next status.
func (s *store) advance(shown []sample.Task) {
	ids := s.marked
	if len(ids) == 0 {
		if len(shown) == 0 {
			return
		}
		ids = map[string]bool{shown[s.at].ID: true}
	}
	s.undo = slices.Clone(s.rows)
	n := 0
	for i, t := range s.rows {
		if ids[t.ID] {
			s.rows[i].Status = statuses[(slices.Index(statuses, t.Status)+1)%len(statuses)]
			n++
		}
	}
	s.toast.OK(fmt.Sprintf("status changed on %d · u undoes", n))
}

func (s *store) Handle(k keymap.Key) bool {
	if s.typing {
		return s.typed(k)
	}
	shown := s.shown()
	n := len(shown)
	s.at = kit.Clamp(s.at, 0, n-1)
	switch k.Name {
	case "up", "k":
		s.at--
	case "down", "j":
		s.at++
	case "[", "pgup":
		s.at -= s.size
	case "]", "pgdn":
		s.at += s.size
	case "{", "home", "g":
		s.at = 0
	case "}", "end", "G":
		s.at = n - 1
	case "1", "2", "3", "4", "5":
		col := int(k.Name[0] - '0')
		switch {
		case s.sortBy != col:
			s.sortBy, s.desc = col, 0
		case s.desc == 0:
			s.desc = 1
		default:
			s.sortBy = 0
		}
		s.at = 0
	case "/":
		s.typing, s.recall = true, len(s.history)
	case "space":
		if n > 0 {
			if id := shown[s.at].ID; s.marked[id] {
				delete(s.marked, id)
			} else {
				s.marked[id] = true
			}
			s.at++
		}
	case "s":
		s.advance(shown)
	case "u":
		if s.undo == nil {
			return false
		}
		s.rows, s.undo = s.undo, nil
		s.toast.OK("status change undone")
	case "backspace":
		if len(s.terms) == 0 {
			return false
		}
		s.terms = s.terms[:len(s.terms)-1]
	case "esc":
		switch {
		case len(s.marked) > 0:
			clear(s.marked)
		case len(s.terms) > 0:
			s.terms = nil
		default:
			return false
		}
	default:
		return false
	}
	s.at = kit.Clamp(s.at, 0, len(s.shown())-1)
	return true
}

// widths lays the columns out in w cells, dropping the last ones when narrow.
func widths(w int) []int {
	out := make([]int, len(columns))
	rest := w - 4
	for i, c := range columns {
		if c.width == 0 || (i == 3 && w < 70) || (i == 4 && w < 58) {
			continue
		}
		out[i] = c.width
		rest -= c.width + 2
	}
	out[1] = rest - 2
	return out
}

func (s *store) Body(p kit.Pen) {
	c := p.Pal()
	p.Put(0, 0, "filter", c.Muted)
	x := 8
	for _, t := range s.terms {
		chip := " " + t + " × "
		p.Block(x, 0, kit.Width(chip), 1, c.SurfaceHi).Put(0, 0, chip, c.Text)
		x += kit.Width(chip) + 1
	}
	switch {
	case s.typing:
		s.query.Draw(p, x, 0, p.W()-x, true, "type a word")
	case len(s.terms) == 0:
		p.Put(x, 0, "none · / adds a word", c.Muted)
	}

	wide := widths(p.W())
	x = 4
	for i, col := range columns {
		if wide[i] == 0 {
			continue
		}
		name := fmt.Sprintf("%d %s", i+1, col.name)
		fg := c.Muted
		if s.sortBy == i+1 {
			name, fg = name+[]string{"▲", "▼"}[s.desc], c.Text
		}
		x = p.Cell(x, 2, wide[i], name, fg) + 2
	}

	list := p.Sub(0, 3, p.W(), p.H()-3)
	s.size = max(list.H(), 1)
	shown := s.shown()
	if len(shown) == 0 {
		shell.Empty(list, "No row has all of these words", "esc clears · backspace drops the last chip")
		return
	}
	s.at = kit.Clamp(s.at, 0, len(shown)-1)
	from := s.at / s.size * s.size
	for y, t := range shown[from:min(from+s.size, len(shown))] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == s.at {
			row = list.Select(y, true)
			row.Put(0, 0, "▸", p.Focus())
		}
		if s.marked[t.ID] {
			row.Put(2, 0, "◆", c.Text)
		}
		x = 4
		for i, col := range columns {
			if wide[i] == 0 {
				continue
			}
			text, fg := col.text(t), c.Text
			switch col.name {
			case "status":
				text, fg = kit.Word(row, t.Status)
			case "id", "project", "lanes":
				fg = c.TextDim
			}
			x = row.Cell(x, 0, wide[i], text, fg) + 2
		}
	}
}
