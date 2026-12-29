package browse

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/o-term/vt"
)

func (v *view) status(shown int) ui.Status {
	parts := []string{strconv.Itoa(shown) + " of " + ui.Plural(len(v.tasks), "task")}
	if n := len(v.terms); n > 0 {
		parts = append(parts, ui.Plural(n, "filter"))
	}
	if v.sorted >= 0 {
		parts = append(parts, "sorted by "+columns[v.sorted].col.Title+" "+v.mark())
	}
	n := 0
	for _, on := range v.marks {
		if on {
			n++
		}
	}
	if n > 0 {
		parts = append(parts, strconv.Itoa(n)+" marked")
	}
	st := ui.Status{State: "Connected", Context: strings.Join(parts, " · ")}
	if v.typing {
		st.State = "Filtering"
	}
	return st
}

func (v *view) mark() string {
	if v.desc {
		return "▼"
	}
	return "▲"
}

func (v *view) Draw(p kit.Pen) {
	rows := v.rows()
	where := "no rows"
	if len(rows) > 0 {
		where = "row " + strconv.Itoa(v.cur.At(len(rows))+1) + " of " + strconv.Itoa(len(rows))
	}
	body := ui.Shell(p, "Tasks", where, v.status(len(rows)), &v.toast)
	top := 0
	if v.typing || len(v.terms) > 0 {
		v.filterLine(body)
		top = 2
	}
	area := body.Sub(0, top, body.W(), body.H()-top)
	if area.W() >= 112 && len(rows) > 0 {
		side := 34
		v.detail(area.Sub(area.W()-side, 0, side, area.H()), rows[v.cur.At(len(rows))])
		area = area.Sub(0, 0, area.W()-side-4, area.H())
	}
	v.table(area, rows)
	if v.confirm {
		v.confirmBox(p)
	}
	v.help.Draw(p, "Tasks", v.keys())
}

// filterLine shows the kept terms as chips and the term being typed.
func (v *view) filterLine(p kit.Pen) {
	c := p.Pal()
	x := p.Put(0, 0, "Filter  ", c.TextDim)
	for _, t := range v.terms {
		w := kit.Width(t) + 4
		p.Block(x, 0, w, 1, c.SurfaceHi).Put(1, 0, t+" ×", c.Text)
		x += w + 1
	}
	if v.typing {
		v.input.Draw(p, x, 0, p.W()-x, !v.help.Open(), "type a term")
	}
}

func (v *view) table(p kit.Pen, rows []sample.Task) {
	c := p.Pal()
	cols := make([]ui.Col, len(columns))
	for i, col := range columns {
		cols[i] = col.col
	}
	const mark = 2 // the gutter that holds the mark of a row
	grid := p.Sub(mark, 0, p.W()-mark, p.H())
	slots := ui.Fit(cols, grid.W())
	ui.Head(grid, 0, cols, slots, v.sorted, v.mark(), true)
	area := p.Sub(0, 1, p.W(), p.H()-1)
	if len(rows) == 0 {
		v.empty(area)
		return
	}
	from, to := v.cur.Window(len(rows), area.H())
	at := v.cur.At(len(rows))
	for i := from; i < to; i++ {
		t := rows[i]
		line, y := area, i-from
		if i == at {
			line, y = area.Select(y, !v.typing && !v.confirm), 0
		}
		if v.marks[t.ID] {
			line.Put(0, y, "●", c.Cyan)
		}
		cells := line.Sub(mark, 0, line.W()-mark, line.H())
		for _, s := range slots {
			text, fg := columns[s.Col].text(t), c.Text
			switch cols[s.Col].Title {
			case "Status":
				_, fg = kit.Word(p, t.Status)
				if t.Status == "blocked" {
					text = "BLOCKED"
				}
			case "Owner":
				if fg = c.TextDim; text == "" {
					text, fg = "nobody", c.Muted
				}
			case "ID", "Project", "Lanes":
				fg = c.TextDim
			case "Prio":
				if fg = c.TextDim; t.Prio == "p0" {
					fg = c.Amber
				}
			}
			ui.Field(cells, y, cols, s, text, fg)
		}
	}
}

func (v *view) empty(p kit.Pen) {
	switch {
	case len(v.tasks) == 0 && v.undo != nil:
		ui.Empty(p, "No tasks left", "You deleted the last one.", "Press u to bring them back.")
	case len(v.tasks) == 0:
		ui.Empty(p, "No tasks yet", "Tasks that agents work on show up here.")
	default:
		terms := v.terms
		if live := strings.TrimSpace(v.input.Text()); v.typing && live != "" {
			terms = append(terms[:len(terms):len(terms)], live)
		}
		ui.Empty(p, "No task matches "+strings.Join(terms, " + "),
			"Every term has to match one row.", "Press esc to clear the filter.")
	}
}

// detail is the side panel of wide windows: the row under the cursor, untruncated.
func (v *view) detail(p kit.Pen, t sample.Task) {
	c := p.Pal()
	p.Bold(0, 0, t.ID, c.Text)
	y := 1
	for _, l := range wrap(t.Title, p.W()) {
		p.Put(0, y, l, c.Text)
		y++
	}
	y++
	for _, col := range columns[2:] {
		text := col.text(t)
		if text == "" {
			text = "nobody"
		}
		p.Put(0, y, col.col.Title, c.Muted)
		p.Cell(9, y, p.W()-9, text, c.TextDim)
		y++
	}
}

func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && kit.Width(line)+1+kit.Width(word) > w {
			out, line = append(out, line), ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	return append(out, line)
}

// confirmBox names exactly what a delete removes. Any key but y keeps the rows.
func (v *view) confirmBox(p kit.Pen) {
	c := p.Pal()
	targets := v.targets()
	title := "Delete " + targets[0].ID + "?"
	if len(targets) > 1 {
		title = "Delete " + ui.Plural(len(targets), "task") + "?"
	}
	shown := min(len(targets), 5)
	m := p.Modal(min(58, p.W()-2), shown+7, "Confirm")
	m.Bold(0, 1, title, c.Text)
	// Two rows of title above, a blank one and the buttons below: what does not
	// fit between them is counted in "and N more".
	if room := m.H() - 4; shown+min(len(targets)-shown, 1) > room {
		shown = max(room-1, 0)
	}
	for i := range shown {
		x := m.Put(2, 3+i, targets[i].ID+"  ", c.TextDim)
		m.Cell(x, 3+i, m.W()-x, targets[i].Title, c.Text)
	}
	if rest := len(targets) - shown; rest > 0 {
		m.Put(2, 3+shown, "and "+strconv.Itoa(rest)+" more", c.TextDim)
	}
	y := m.H() - 1
	x := m.Attr(0, y, "y", c.Rose, vt.AttrBold)
	x = m.Put(x, y, " delete     ", c.TextDim)
	x = m.Bold(x, y, "n / esc", c.Text)
	m.Put(x, y, " keep", c.TextDim)
}
