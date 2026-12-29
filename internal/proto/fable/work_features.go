package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

// A feature is a tag with a parent: Task page > Task row > Bindings. Its path is the
// names from the root down, joined with "/".
type wFeature struct {
	path string
}

func worldFeatures() []*wFeature {
	var out []*wFeature
	for _, p := range []string{
		"Task page", "Task page/Task row", "Task page/Task row/Bindings", "Task page/Task row/Styling",
		"Task page/Task row/Queueing", "Task page/Task row/Relations", "Task page/Task drawer",
		"Panes", "Panes/Styling", "Panes/Identity",
		"Worktrees", "Worktrees/Done and merged",
		"Keys", "Keys/Binding sandbox",
		"Prototypes", "Prototypes/Work pages",
	} {
		out = append(out, &wFeature{path: p})
	}
	return out
}

func featureName(path string) string { return shortPath(path) }

func featureDepth(path string) int { return strings.Count(path, "/") }

func featureUnder(path, root string) bool { return path == root || strings.HasPrefix(path, root+"/") }

// featureCounts is how many tasks and worktrees carry a feature or one under it, and
// the states of its review entries.
func featureCounts(w *world, path string) (tasks, trees int, reviews []string) {
	for _, t := range w.tasks {
		if featureUnder(t.feature, path) {
			tasks++
		}
	}
	for _, t := range w.trees {
		if featureUnder(t.feature, path) {
			trees++
		}
	}
	for _, r := range w.reviews {
		if featureUnder(r.feature, path) {
			reviews = append(reviews, r.state)
		}
	}
	return tasks, trees, reviews
}

// featureView is the Features page: the tag tree with what carries each tag.
type featureView struct {
	w      *world
	sel    sel
	g      bool
	folded map[string]bool
	drawer bool
	adding bool
	input  *line
	note   note
}

func newFeatures(w *world) *featureView {
	return &featureView{w: w, folded: map[string]bool{"Keys": true}, input: newLine("", 32)}
}

func (v *featureView) name() string { return "Features" }

func (v *featureView) hasKids(path string) bool {
	for _, f := range v.w.features {
		if f.path != path && featureUnder(f.path, path) {
			return true
		}
	}
	return false
}

// rows are the features that no folded parent hides.
func (v *featureView) rows() []*wFeature {
	var out []*wFeature
	for _, f := range v.w.features {
		hidden := false
		for path := f.path; strings.Contains(path, "/"); {
			path = path[:strings.LastIndex(path, "/")]
			hidden = hidden || v.folded[path]
		}
		if !hidden {
			out = append(out, f)
		}
	}
	return out
}

func (v *featureView) hints() []proto.Hint {
	if v.adding {
		return hints("type", "name of the new feature", "enter", "add it here", "esc", "cancel")
	}
	h := hints("j/k", "move", "h/l", "parent · child", "space", "fold", "enter", onOff(v.drawer, "open its page", "what carries it"), "a", "add a child", "g g/G", "ends")
	if v.drawer {
		h = append(h, hints("esc", "close drawer")...)
	}
	return h
}

func (v *featureView) handle(k keymap.Key) (bool, wref) {
	rows := v.rows()
	at := clamp(v.sel.at(), 0, len(rows)-1)
	cur := rows[at]
	if v.adding {
		switch k.Name {
		case "esc":
			v.adding = false
		case "enter":
			v.adding = false
			if name := strings.TrimSpace(strings.ReplaceAll(v.input.text(), "/", " ")); name != "" {
				v.add(cur.path, name)
			}
		default:
			v.input.handle(k)
		}
		return true, wref{}
	}
	if listKeys(k, &v.sel, len(rows), 10, &v.g) {
		return true, wref{}
	}
	switch k.Name {
	case "space":
		if v.hasKids(cur.path) {
			v.folded[cur.path] = !v.folded[cur.path]
		}
	case "h", "left":
		if v.hasKids(cur.path) && !v.folded[cur.path] {
			v.folded[cur.path] = true
		} else if i := strings.LastIndex(cur.path, "/"); i > 0 {
			for j, f := range rows {
				if f.path == cur.path[:i] {
					v.sel.set(j, len(rows))
				}
			}
		}
	case "l", "right":
		if v.folded[cur.path] {
			v.folded[cur.path] = false
		} else if v.hasKids(cur.path) {
			v.sel.move(1, len(rows))
		}
	case "enter":
		if v.drawer {
			v.drawer = false
			return true, wref{kind: "feature", id: cur.path}
		}
		v.drawer = true
	case "a":
		v.adding = true
		v.input.clear()
	case "esc":
		if !v.drawer {
			return false, wref{}
		}
		v.drawer = false
	default:
		return false, wref{}
	}
	return true, wref{}
}

// add puts a new feature under parent, after its last child, and moves the cursor to it.
func (v *featureView) add(parent, name string) {
	path := parent + "/" + name
	for _, f := range v.w.features {
		if f.path == path {
			v.note.say("amber", name+" is already under "+featureName(parent))
			return
		}
	}
	at := 0
	for i, f := range v.w.features {
		if featureUnder(f.path, parent) {
			at = i + 1
		}
	}
	v.w.features = append(v.w.features[:at], append([]*wFeature{{path: path}}, v.w.features[at:]...)...)
	v.folded[parent] = false
	for i, f := range v.rows() {
		if f.path == path {
			v.sel.set(i, i+1)
		}
	}
	v.note.say("violet", "Added "+strings.ReplaceAll(path, "/", " › "))
}

func (v *featureView) tick(now time.Time) bool { return v.note.tick(now) }

func (v *featureView) draw(p pen) {
	c := p.c()
	rows := v.rows()
	at := clamp(v.sel.at(), 0, len(rows)-1)
	cols := fitColumns(3, p.w()-1, []column{
		{id: "name", head: "FEATURE"},
		{id: "bar", head: "REVIEWS", w: 19, need: 86},
		{id: "reviews", head: onOff(p.w() >= 86, "", "REVIEWS"), w: 7, need: 40, right: true},
		{id: "tasks", head: "TASKS", w: 6, need: 40, right: true},
		{id: "trees", head: "WORKTREES", w: 9, need: 56, right: true},
	})
	y := 0
	if p.h() >= 8 {
		x := p.label(2, 0, "FEATURES")
		p.cell(x+2, 0, p.w()-x-3, plural(len(v.w.features), "tag")+" · a count includes everything under the tag", c.TextDim)
		y = 2
	}
	if p.h() >= 6 {
		p.heads(y, cols)
		y++
	}
	bottom := p.h()
	if p.h() >= 8 {
		bottom--
		if v.adding {
			b := p.band(bottom, c.SurfaceHi)
			ix := b.putA(1, 0, "# New feature under "+featureName(rows[at].path)+": ", c.Violet, bold)
			v.input.draw(b, ix, 0, b.w()-ix-1, c.Text, true, "its name")
		} else {
			p.noteLine(bottom, &v.note, "Tasks, review entries and worktrees carry a feature; a parent gathers its children.")
		}
	}
	list := p.sub(0, y, p.w(), bottom-y)
	from, to := v.sel.window(len(rows), list.h())
	for i := from; i < to; i++ {
		f := rows[i]
		b := list.row(i-from, i == at, vt.ColorDefault)
		name := colOf(cols, "name")
		depth := featureDepth(f.path)
		x := name.x + 2*depth
		kids := v.hasKids(f.path)
		switch {
		case kids && v.folded[f.path]:
			b.put(x, 0, "▸", c.TextDim)
		case kids:
			b.put(x, 0, "▾", c.TextDim)
		default:
			b.put(x, 0, "#", c.Violet)
		}
		fg, attr := c.TextDim, plain
		if depth == 0 {
			fg, attr = c.Text, bold
		}
		if i == at {
			fg = c.Text
		}
		b.cellA(x+2, 0, name.x+name.w-x-2, featureName(f.path), fg, attr)
		tasks, trees, reviews := featureCounts(v.w, f.path)
		if col := colOf(cols, "bar"); col.w > 0 {
			states := make([]string, len(reviews))
			for j, st := range reviews {
				states[j] = map[string]string{"works": "done", "broken": "failed", "totest": "review", "unseen": "todo"}[st]
			}
			b.laneBar(col.x, 0, col.w, states)
		}
		num := func(id string, n int) {
			if col := colOf(cols, id); col.w > 0 {
				fg := c.TextDim
				if n == 0 {
					fg = c.Border
				}
				b.right(col.x, 0, col.w, itoa(n), fg)
			}
		}
		num("reviews", len(reviews))
		num("tasks", tasks)
		num("trees", trees)
	}
	if dw := drawerW(p.w()); v.drawer && dw > 0 && list.h() >= 4 {
		d := list.drawerPen(dw)
		f := rows[at]
		d.cellA(0, 0, d.w(), "# "+strings.ReplaceAll(f.path, "/", " › "), c.Text, bold)
		drawLedger(d.sub(0, 2, d.w(), d.h()-2), recordRows(v.w, wref{kind: "feature", id: f.path}), -1, 12)
	}
}
