package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

// treeFilters are the views of the Worktrees page.
var treeFilters = []struct {
	label string
	keep  func(t *wTree) bool
}{
	{"All", func(t *wTree) bool { return true }},
	{"Needs merging", func(t *wTree) bool { return t.done && !t.merged }},
	{"Merged, still on disk", func(t *wTree) bool { return t.merged && t.onDisk }},
	{"No task", func(t *wTree) bool { return t.task == "" }},
	{"Uncommitted", func(t *wTree) bool { return len(t.files) > 0 }},
	{"Working now", func(t *wTree) bool { return t.pane != "" && !t.done }},
}

// treeList is the Worktrees page: one line per worktree, with a drawer for the detail.
type treeList struct {
	w      *world
	sel    sel
	g      bool
	filter int
	query  *line
	typing bool
	drawer bool
	pick   *filterPick
	note   note
}

func newTreeList(w *world) *treeList {
	return &treeList{w: w, query: newLine("", 30), pick: newFilterPick("Repo", "Project", "State", "Task", "Pane")}
}

// treeValues are a worktree's values for the shared filter.
func treeValues(w *world, t *wTree) []string {
	state := map[string]string{"merged": "Merged, on disk", "closed": "Merged, removed", "review": "Done, not merged", "working": "Being worked on", "todo": "Not started"}[treeState(t)]
	return []string{t.repo, treeProject(w, t), state, t.task, t.pane}
}

func (v *treeList) facets() [][]string {
	out := make([][]string, len(v.w.trees))
	for i, t := range v.w.trees {
		out[i] = treeValues(v.w, t)
	}
	return out
}

func (v *treeList) name() string { return "Worktrees" }

func (v *treeList) rows() []*wTree {
	var out []*wTree
	for _, t := range v.w.trees {
		if treeFilters[v.filter].keep(t) && v.pick.shows(treeValues(v.w, t)) && matches(v.query.text(), t.branch, t.repo, t.task, t.pane) {
			out = append(out, t)
		}
	}
	return out
}

func (v *treeList) focused() *wTree {
	rows := v.rows()
	if len(rows) == 0 {
		return nil
	}
	return rows[clamp(v.sel.at(), 0, len(rows)-1)]
}

func (v *treeList) hints() []proto.Hint {
	if v.pick.isOpen() {
		return v.pick.hints()
	}
	if v.typing {
		return hints("type", "search", "enter", "keep", "esc", "clear")
	}
	h := hints("j/k", "move", "h/l", "view", "enter", onOff(v.drawer, "open page", "drawer"), "o", "open page", "space", "done", "m", "merged", "x", "remove from disk", "f", "filter", "/", "search", "g g/G", "ends")
	if v.pick.narrowed() {
		h = append(h, hints("F", "show all")...)
	}
	if v.drawer || !v.query.empty() || v.filter != 0 {
		h = append(h, hints("esc", "back")...)
	}
	return h
}

func (v *treeList) handle(k keymap.Key) (bool, wref) {
	if v.pick.isOpen() {
		if v.pick.handle(k, v.facets()) {
			v.sel.set(0, 1)
		}
		return true, wref{}
	}
	if v.typing {
		switch k.Name {
		case "esc":
			v.query.clear()
			v.typing = false
		case "enter":
			v.typing = false
		default:
			v.query.handle(k)
			v.sel.set(0, 1)
		}
		return true, wref{}
	}
	rows := v.rows()
	if listKeys(k, &v.sel, len(rows), 10, &v.g) {
		return true, wref{}
	}
	t := v.focused()
	switch k.Name {
	case "h", "left", "backtab":
		v.filter = (v.filter + len(treeFilters) - 1) % len(treeFilters)
		v.sel.set(0, 1)
	case "l", "right", "tab":
		v.filter = (v.filter + 1) % len(treeFilters)
		v.sel.set(0, 1)
	case "/":
		v.typing = true
	case "f":
		v.drawer = false
		v.pick.start()
	case "F":
		v.pick.showAll()
	case "esc":
		switch {
		case v.drawer:
			v.drawer = false
		case !v.query.empty() || v.filter != 0:
			v.query.clear()
			v.filter = 0
		default:
			return false, wref{}
		}
	case "enter":
		if t == nil {
			return true, wref{}
		}
		if v.drawer {
			v.drawer = false
			return true, wref{kind: "tree", id: t.branch}
		}
		v.drawer = true
	case "o":
		if t != nil {
			v.drawer = false
			return true, wref{kind: "tree", id: t.branch}
		}
	case "space":
		if t != nil {
			setDone(t, !t.done)
			v.note.say("emerald", t.branch+": work "+onOff(t.done, "marked done", "not done any more"))
		}
	case "m":
		if t != nil {
			setMerged(v.w, t, !t.merged)
			v.note.say("teal", t.branch+": "+onOff(t.merged, "marked merged into "+t.into, "not merged any more"))
		}
	case "x":
		switch {
		case t == nil:
		case !t.onDisk:
			v.note.say("amber", t.branch+" is already gone from disk")
		case !t.merged:
			v.note.say("rose", t.branch+" is not merged: merge it (m) before removing it")
		default:
			t.onDisk, t.pane = false, ""
			v.note.say("teal", "Removed "+t.path)
		}
	default:
		return false, wref{}
	}
	return true, wref{}
}

func onOff(on bool, yes, no string) string {
	if on {
		return yes
	}
	return no
}

func (v *treeList) tick(now time.Time) bool { return v.note.tick(now) }

func treeColumns(w int) []column {
	name := 20
	switch {
	case w >= 150:
		name = 32
	case w >= 116:
		name = 24
	}
	return fitColumns(3, w-1, []column{
		{id: "tree", head: "WORKTREE", w: name},
		{id: "repo", head: "REPO", w: 11, need: 60},
		{id: "task", head: "TASK"},
		{id: "lanes", head: "LANES", w: onOffInt(w >= 116, 11, 8), need: 60},
		{id: "pane", head: "PANE", w: 14, need: 132},
		{id: "ahead", head: "AHEAD", w: 5, need: 96, right: true},
		{id: "edits", head: "EDITS", w: 5, need: 96, right: true},
		{id: "done", head: "DONE", w: onOffInt(w >= 116, 7, 5), need: 40},
		{id: "merged", head: "MERGED", w: 9, need: 40},
	})
}

func (v *treeList) draw(p pen) {
	rows := v.rows()
	y := 0
	if p.h() >= 6 {
		counts := make([]int, len(treeFilters))
		labels := make([]string, len(treeFilters))
		for i, f := range treeFilters {
			labels[i] = f.label
			for _, t := range v.w.trees {
				if f.keep(t) {
					counts[i]++
				}
			}
		}
		x := p.chips(1, 0, labels, counts, v.filter)
		if v.typing || !v.query.empty() {
			x = max(x+1, p.w()-34)
			x = p.put(x, 0, "/ ", p.c().Amber)
			v.query.draw(p, x, 0, p.w()-x-1, p.c().Text, v.typing, "branch, repo, task or pane")
		}
		y = 1
		if p.h() >= 12 {
			v.pick.drawLine(p, 1, v.facets())
			y = 2
		}
	}
	cols := treeColumns(p.w())
	if p.h() >= 9 {
		p.heads(y, cols)
		y++
	}
	bottom := p.h()
	if p.h() >= 8 {
		bottom--
		p.noteLine(bottom, &v.note, summaryOfTrees(v.w))
	}
	list := p.sub(0, y, p.w(), bottom-y)
	if len(rows) == 0 {
		list.cellA(3, min(1, list.h()-1), list.w()-4, "No worktree matches. esc shows every view again, F every value.", p.c().Muted, italic)
	}
	from, to := v.sel.window(len(rows), list.h())
	for i := from; i < to && len(rows) > 0; i++ {
		drawTreeRow(list, i-from, cols, v.w, rows[i], i == v.sel.at() && !v.pick.isOpen(), v.query.text())
	}
	if v.pick.isOpen() {
		v.pick.draw(list, v.facets())
	} else if len(rows) == 0 {
	} else if dw := drawerW(p.w()); v.drawer && dw > 0 && list.h() >= 4 {
		d := list.drawerPen(dw)
		t := v.focused()
		drawTreeHead(d, v.w, t)
		drawLedger(d.sub(0, 3, d.w(), d.h()-3), treeRows(v.w, t, false), -1, 12)
	} else if v.drawer {
		p.noteLine(bottom, &v.note, "No room for the drawer here: o opens the page instead")
	}
}

func summaryOfTrees(w *world) string {
	need, stale := 0, 0
	for _, t := range w.trees {
		if t.done && !t.merged {
			need++
		}
		if t.merged && t.onDisk {
			stale++
		}
	}
	return plural(len(w.trees), "worktree") + " · " + itoa(need) + " done and waiting for a merge · " + itoa(stale) + " merged and still on disk"
}

// drawTreeRow draws one worktree on one line. Done and merged are two marks in two columns.
func drawTreeRow(p pen, y int, cols []column, w *world, t *wTree, focused bool, query string) {
	c := p.c()
	r := p.row(y, focused, p.tone(projectTone(w, treeProject(w, t))))
	gone := !t.onDisk
	nameFG := c.Text
	if gone {
		nameFG = c.Muted
	}
	if col := colOf(cols, "tree"); col.w > 0 {
		attr := plain
		if focused {
			attr = bold
		}
		if gone && col.w > 22 {
			r.cellA(col.x, 0, col.w-10, t.branch, nameFG, attr)
			r.right(col.x, 0, col.w, "· removed", c.Muted)
		} else if query != "" {
			r.mark(col.x, 0, col.w, t.branch, query, nameFG, c.Amber)
		} else {
			r.cellA(col.x, 0, col.w, t.branch, nameFG, attr)
		}
	}
	if col := colOf(cols, "repo"); col.w > 0 {
		r.cell(col.x, 0, col.w, t.repo, c.TextDim)
	}
	if col := colOf(cols, "task"); col.w > 0 {
		if t.task == "" {
			r.badge(col.x, 0, "NO TASK", c.Bg, c.NoProject)
		} else {
			fg := c.TextDim
			if focused {
				fg = c.Text
			}
			r.cell(col.x, 0, col.w, t.task, fg)
		}
	}
	if col := colOf(cols, "lanes"); col.w > 0 {
		r.laneBar(col.x, 0, col.w, laneStates(w, t.branch))
	}
	if col := colOf(cols, "pane"); col.w > 0 && t.pane != "" {
		if pn := paneOf(w, t.pane); pn != nil {
			x := r.put(col.x, 0, stateGlyph(pn.state)+" ", r.state(pn.state))
			r.cell(x, 0, col.w-2, pn.name, c.TextDim)
		}
	}
	if col := colOf(cols, "ahead"); col.w > 0 && (t.ahead > 0 || t.behind > 0) {
		s := "↑" + itoa(t.ahead)
		if t.behind > 0 {
			s += "↓" + itoa(t.behind)
		}
		r.right(col.x, 0, col.w, s, c.Cyan)
	}
	if col := colOf(cols, "edits"); col.w > 0 && len(t.files) > 0 {
		r.right(col.x, 0, col.w, "~"+itoa(len(t.files)), c.Amber)
	}
	if col := colOf(cols, "done"); col.w > 0 {
		if t.done {
			r.cell(col.x, 0, col.w, "✔ "+ago(t.doneAgo), c.Emerald)
		} else {
			r.cell(col.x, 0, col.w, "○", c.Muted)
		}
	}
	if col := colOf(cols, "merged"); col.w > 0 {
		switch {
		case t.merged:
			r.cell(col.x, 0, col.w, "◆ "+mergedWhere(t), c.Teal)
		case t.done:
			r.cell(col.x, 0, col.w, "◇ waiting", c.Amber)
		default:
			r.cell(col.x, 0, col.w, "◇", c.Muted)
		}
	}
}

func mergedWhere(t *wTree) string {
	if t.release != "" && t.release != "next release" {
		return t.release
	}
	return t.into
}

// drawTreeHead is the two lines at the top of a worktree's page or drawer.
func drawTreeHead(p pen, w *world, t *wTree) {
	c := p.c()
	tone := p.tone(projectTone(w, treeProject(w, t)))
	x := p.putA(0, 0, "▎", tone, bold)
	x = p.putA(x+1, 0, t.branch, c.Text, bold) + 2
	done, merged := "NOT DONE", "NOT MERGED"
	doneBG, mergedBG := c.SurfaceHi, c.SurfaceHi
	doneFG, mergedFG := c.TextDim, c.TextDim
	if t.done {
		done, doneFG, doneBG = "✔ DONE", c.Bg, c.Emerald
	}
	if t.merged {
		merged, mergedFG, mergedBG = "◆ MERGED", c.Bg, c.Teal
	}
	x = p.badge(x, 0, done, doneFG, doneBG) + 1
	x = p.badge(x, 0, merged, mergedFG, mergedBG) + 1
	if !t.onDisk {
		p.badge(x, 0, "REMOVED FROM DISK", c.TextDim, c.SurfaceHi)
	}
	where := t.repo + " · " + t.path
	if !t.onDisk {
		where = t.repo + " · was at " + t.path
	}
	x = p.put(2, 1, where, c.TextDim)
	var facts []string
	if t.ahead > 0 {
		facts = append(facts, plural(t.ahead, "commit")+" ahead")
	}
	if t.behind > 0 {
		facts = append(facts, itoa(t.behind)+" behind")
	}
	if len(t.files) > 0 {
		facts = append(facts, plural(len(t.files), "file")+" uncommitted")
	}
	for _, f := range facts {
		x = p.put(x, 1, " · ", c.Muted)
		x = p.put(x, 1, f, c.Cyan)
	}
}
