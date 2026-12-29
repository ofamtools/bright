package columns

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
)

// walker is a position in the tree: the open columns from the root down, and
// for every column ever opened the row that was left there.
type walker struct {
	root  *node
	trail []*node // the open columns; the last one has the keys
	rows  map[*node]*kit.Cursor
	// The preview is slow work. It is asked for by node, so an answer for a row
	// that was already left is dropped and never shown.
	shown   *node
	asked   *node
	left    int
	dropped int
	spin    int
	beat    kit.Beat
}

// New returns the task record. It opens inside T-212.
func New() proto.Component {
	root := tree()
	w := &walker{root: root, trail: []*node{root, root.kids[0]}, rows: map[*node]*kit.Cursor{}}
	w.cursor(root)
	w.preview()
	return look.New(proto.KindRecord, "Task in columns",
		"One task and all that hangs on it: go in and out, and every column keeps the row you left.",
		34, 9, w)
}

// preview shows the selected node at once: the first one is there from the start.
func (w *walker) preview() { w.shown = w.selected() }

func (w *walker) dir() *node { return w.trail[len(w.trail)-1] }

func (w *walker) cursor(n *node) *kit.Cursor {
	if w.rows[n] == nil {
		w.rows[n] = &kit.Cursor{}
	}
	return w.rows[n]
}

// selected is the node under the cursor of the last column, or nil in an empty one.
func (w *walker) selected() *node {
	d := w.dir()
	if len(d.kids) == 0 {
		return nil
	}
	return d.kids[w.cursor(d).At(len(d.kids))]
}

func (w *walker) Typing() bool { return false }

func (w *walker) Hints() []proto.Hint {
	h := kit.Hints("j/k", "move")
	if sel := w.selected(); sel != nil && len(sel.kids) > 0 {
		h = append(h, kit.Hints("l/enter", "open "+sel.name)...)
	}
	if len(w.trail) > 1 {
		h = append(h, kit.Hints("h/esc", "back to "+w.trail[len(w.trail)-2].name)...)
	}
	return append(h, kit.Hints("g/G", "first and last")...)
}

func (w *walker) Handle(k keymap.Key) bool {
	d := w.dir()
	switch k.Name {
	case "l", "right", "enter":
		if sel := w.selected(); sel != nil && len(sel.kids) > 0 {
			w.trail = append(w.trail, sel)
		}
	case "h", "left", "esc", "backspace":
		if len(w.trail) == 1 {
			return k.Name != "esc"
		}
		w.trail = w.trail[:len(w.trail)-1]
	default:
		if !w.cursor(d).Key(k, len(d.kids)) {
			return false
		}
	}
	if sel := w.selected(); sel != w.shown && sel != w.asked {
		if w.asked != nil {
			w.dropped++
		}
		w.asked, w.left = sel, 2
	} else if sel == w.shown && w.asked != nil {
		w.asked = nil
		w.dropped++
	}
	return true
}

func (w *walker) Tick(now time.Time) bool {
	if w.asked == nil || !w.beat.Step(now, 120*time.Millisecond) {
		return false
	}
	w.spin++
	if w.left--; w.left <= 0 {
		w.shown, w.asked = w.asked, nil
	}
	return true
}

func (w *walker) Draw(p kit.Pen) {
	c := look.Of(p)
	var crumbs []string
	for _, n := range w.trail {
		crumbs = append(crumbs, n.name)
	}
	p.Bold(1, 0, strings.Join(crumbs, " › "), c.Text)
	body := p.Sub(0, 1, p.W(), p.H()-2)
	d := w.dir()
	switch {
	case body.W() >= 76 && len(w.trail) > 1:
		parent := w.trail[len(w.trail)-2]
		pw, cw := max(18, body.W()*22/100), max(26, body.W()*32/100)
		w.drawColumn(body.Sub(0, 0, pw, body.H()), parent, false)
		w.drawColumn(body.Sub(pw+1, 0, cw, body.H()), d, true)
		w.drawPreview(body.Sub(pw+cw+2, 0, body.W()-pw-cw-2, body.H()))
	case body.W() >= 56:
		cw := max(28, body.W()*40/100)
		w.drawColumn(body.Sub(0, 0, cw, body.H()), d, true)
		w.drawPreview(body.Sub(cw+1, 0, body.W()-cw-1, body.H()))
	case body.H() >= 13:
		top := body.H() - 6
		w.drawColumn(body.Sub(0, 0, body.W(), top), d, true)
		w.drawPreview(body.Sub(0, top, body.W(), 6))
	default:
		w.drawColumn(body, d, true)
	}
	note := strconv.Itoa(len(w.rows)) + " columns remember their row"
	if w.dropped > 0 {
		note += "; " + strconv.Itoa(w.dropped) + " late previews dropped"
	}
	p.Put(1, p.H()-1, note, c.Faint)
}

// drawColumn lists the kids of n. Only the column with the keys is active.
func (w *walker) drawColumn(p kit.Pen, n *node, active bool) {
	c := look.Of(p)
	if active {
		p.Bold(2, 0, kit.Cut(n.name, p.W()-2), c.Text)
		p.Put(0, 1, strings.Repeat("━", p.W()), p.Focus())
	} else {
		p.Put(2, 0, kit.Cut(n.name, p.W()-2), c.Muted)
		p.Put(0, 1, strings.Repeat("─", p.W()), c.Line)
	}
	rows := p.Sub(0, 2, p.W(), p.H()-2)
	if len(n.kids) == 0 {
		rows.Put(2, 0, "nothing here yet", c.Muted)
		return
	}
	// Read only: drawing must not make a column one that was opened.
	cur := w.rows[n]
	if cur == nil {
		cur = &kit.Cursor{}
	}
	at := cur.At(len(n.kids))
	from, to := cur.Window(len(n.kids), rows.H())
	for i := from; i < to; i++ {
		kid, y := n.kids[i], i-from
		row := rows.Sub(0, y, rows.W(), 1)
		if i == at {
			row = rows.Select(y, active)
		}
		look.Mark(row, 0, 0, i == at, active) // in the parent column: the way that was taken
		tail, tailCol := "", c.Muted
		switch {
		case kid.group:
			tail = strconv.Itoa(len(kid.kids))
			if len(kid.kids) > 0 {
				tail += " ›"
			}
		case kid.state != "":
			tail, tailCol = look.State(row, kid.state)
			if len(kid.kids) > 0 {
				tail += " ›"
			}
		}
		nameCol := c.Text
		if kid.group && len(kid.kids) == 0 {
			nameCol = c.Muted
		}
		tailW := 4
		end := row.W() - tailW - 1
		x := row.Cell(2, 0, min(kit.Width(kid.name), end-2), kid.name, nameCol)
		if kid.note != "" && end-x > 6 {
			row.Cell(x+2, 0, end-x-3, kid.note, c.Muted)
		}
		row.Right(end, 0, tailW, tail, tailCol)
	}
}

// drawPreview shows what the answered preview holds, or that one is on its way.
func (w *walker) drawPreview(p kit.Pen) {
	c := look.Of(p)
	sel := w.selected()
	for y := range p.H() {
		p.Put(0, y, "│", c.Line)
	}
	in := p.Sub(2, 0, p.W()-3, p.H())
	switch {
	case sel == nil:
		in.Put(0, 0, "nothing to preview", c.Muted)
		return
	case sel != w.shown:
		in.Put(0, 0, kit.Spinner(w.spin)+" loading "+sel.name, c.Info)
		in.Put(0, 1, "the cursor does not wait for it", c.Faint)
		return
	}
	title := sel.name
	if sel.note != "" {
		title += "  " + sel.note
	}
	y := 0
	for _, l := range look.Wrap(title, in.W()) {
		in.Bold(0, y, l, c.Text)
		y++
	}
	y++
	if sel.group && len(sel.kids) == 0 {
		in.Put(0, y, "nothing here yet", c.Muted)
		return
	}
	for _, kid := range sel.kids {
		mark, col := "·", c.Muted
		if kid.state != "" {
			mark, col = look.State(in, kid.state)
		}
		label := kid.name + "  " + kid.note
		if kid.group {
			label = kit.Pad(kid.name, 15) + strconv.Itoa(len(kid.kids))
		}
		in.Put(0, y, mark, col)
		in.Put(2, y, label, c.Muted)
		y++
	}
	// Labels share one edge and long values wrap behind it.
	for _, l := range sel.body {
		indent := 0
		if l.label != "" {
			in.Put(0, y, l.label, c.Muted)
			indent = 10
		}
		parts := look.Wrap(l.text, in.W()-indent)
		for _, part := range parts {
			in.Put(indent, y, part, c.Text)
			y++
		}
		if len(parts) == 0 {
			y++
		}
	}
}
