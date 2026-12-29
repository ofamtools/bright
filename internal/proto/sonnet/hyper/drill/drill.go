// Package drill is sonnet's hyperskills record view: parent, current and preview
// columns, where a preview that answers late is dropped by its request number.
package drill

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	step = 100 * time.Millisecond
	fast = 3  // beats until a preview answers
	slow = 18 // and a slow one
)

type request struct {
	id, left int
	node     *node
}

type view struct {
	path    []*node
	at      map[*node]int // selected child of each node, kept for the way back
	pending []request
	shown   *node // the node whose preview has arrived
	last    int   // number of the newest request
	dropped int
	frame   int
	beat    kit.Beat
}

// New returns the drill-down.
func New() proto.Component {
	root := tree()
	v := &view{path: []*node{root}, at: map[*node]int{}}
	v.load()
	return kit.New(proto.KindRecord, "Task drill-down", "Move quickly past slow previews: late replies are dropped, not shown.", 44, 12, v)
}

func (v *view) current() *node  { return v.path[len(v.path)-1] }
func (v *view) selected() *node { return v.current().kids[v.at[v.current()]] }

// load shows the first preview at once: it is there before the screen is.
func (v *view) load() { v.shown = v.selected() }

// ask requests the preview of the selected node.
func (v *view) ask() {
	n := v.selected()
	if n == v.shown || slices.ContainsFunc(v.pending, func(r request) bool { return r.id == v.last && r.node == n }) {
		return
	}
	v.last++
	left := fast
	if n.slow {
		left = slow
	}
	v.pending = append(v.pending, request{v.last, left, n})
}

func (v *view) Tick(now time.Time) bool {
	if !v.beat.Step(now, step) || len(v.pending) == 0 {
		return false
	}
	v.frame++
	var wait []request
	for _, r := range v.pending {
		r.left--
		switch {
		case r.left > 0:
			wait = append(wait, r)
		case r.node == v.selected():
			v.shown = r.node
		default:
			v.dropped++
		}
	}
	v.pending = wait
	return true
}

func (v *view) Hints() []proto.Hint {
	h := kit.Hints("j/k", "move")
	if len(v.selected().kids) > 0 {
		h = append(h, kit.Hints("enter/right", "open")...)
	}
	if len(v.path) > 1 {
		h = append(h, kit.Hints("esc/left", "back")...)
	}
	return h
}

func (v *view) Handle(k keymap.Key) bool {
	cur := v.current()
	switch k.Name {
	case "up", "k":
		v.at[cur] = max(v.at[cur]-1, 0)
	case "down", "j":
		v.at[cur] = min(v.at[cur]+1, len(cur.kids)-1)
	case "enter", "right", "l":
		if len(v.selected().kids) == 0 {
			return true
		}
		v.path = append(v.path, v.selected())
	case "esc", "left", "h", "backspace":
		if len(v.path) == 1 {
			return false
		}
		v.path = v.path[:len(v.path)-1]
	default:
		return false
	}
	v.ask()
	return true
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	var names []string
	for _, n := range v.path {
		names = append(names, n.name)
	}
	p.Bold(1, 0, strings.Join(names, " › "), c.Text)
	body := p.Sub(0, 1, p.W(), p.H()-2)
	switch {
	case p.W() >= 70:
		pw, cw := 24, 28
		if len(v.path) > 1 {
			v.column(body.Sub(0, 0, pw, body.H()), v.path[len(v.path)-2], false)
		} else {
			body.Sub(0, 0, pw, body.H()).Panel("parent", "", false).Put(0, 0, "top level", c.Muted)
		}
		v.column(body.Sub(pw, 0, cw, body.H()), v.current(), true)
		v.preview(body.Sub(pw+cw, 0, p.W()-pw-cw, body.H()))
	case p.W() >= 56:
		v.column(body.Sub(0, 0, 28, body.H()), v.current(), true)
		v.preview(body.Sub(28, 0, p.W()-28, body.H()))
	default:
		top := (body.H() + 1) / 2
		v.column(body.Sub(0, 0, p.W(), top), v.current(), true)
		v.preview(body.Sub(0, top, p.W(), body.H()-top))
	}
	status, fg := "preview is current", c.Muted
	if v.shown != v.selected() {
		status, fg = kit.Spinner(v.frame)+" request #"+strconv.Itoa(v.last)+" loading", c.Cyan
	}
	x := p.Put(1, p.H()-1, status, fg)
	if v.dropped > 0 {
		p.Put(x+2, p.H()-1, "· late replies dropped: "+strconv.Itoa(v.dropped), c.Amber)
	}
}

func (v *view) column(p kit.Pen, of *node, focused bool) {
	c := p.Pal()
	in := p.Panel(of.name, "", focused)
	sel := v.at[of]
	top := max(sel-in.H()+1, 0)
	for y := 0; y < in.H() && top+y < len(of.kids); y++ {
		n, row, ry := of.kids[top+y], in, y
		if top+y == sel {
			row, ry = in.Select(y, focused), 0
		}
		mark := ""
		if len(n.kids) > 0 {
			mark = " ›"
		}
		nw := row.W() - 2
		if nw > 24 {
			row.Right(row.W()-9, ry, 9, n.note, c.TextDim)
			nw = row.W() - 12
		}
		row.Put(0, ry, kit.Cut(n.name, nw)+mark, c.Text)
	}
}

func (v *view) preview(p kit.Pen) {
	c := p.Pal()
	n := v.selected()
	in := p.Panel("preview", "", false)
	in.Put(0, 0, n.name, c.Text)
	in.Put(0, 1, n.note, c.TextDim)
	if v.shown != n {
		in.Put(0, 3, "loading; you can keep moving", c.Muted)
		return
	}
	for i, l := range n.body {
		fg := c.TextDim
		switch {
		case strings.HasPrefix(l, "+"):
			fg = c.Emerald
		case strings.HasPrefix(l, "-"):
			fg = c.Rose
		}
		in.Put(0, 3+i, l, fg)
	}
}
