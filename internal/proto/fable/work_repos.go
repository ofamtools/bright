package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

// repoLine is one row of the Repos page: a repo, or one of its worktrees under it.
type repoLine struct {
	repo *wRepo
	tree *wTree // nil on the row of the repo itself
	last bool   // the last worktree of its repo
}

// repoList is the Repos page: an outline of repos with their worktrees under them.
type repoList struct {
	w      *world
	sel    sel
	g      bool
	folded map[string]bool
	query  *line
	typing bool
}

func newRepoList(w *world) *repoList {
	return &repoList{w: w, folded: map[string]bool{}, query: newLine("", 30)}
}

func (v *repoList) name() string { return "Repos" }

func (v *repoList) lines() []repoLine {
	var out []repoLine
	for _, r := range v.w.repos {
		var kids []repoLine
		for _, t := range treesOfRepo(v.w, r.name) {
			if matches(v.query.text(), t.branch, r.name, t.task) {
				kids = append(kids, repoLine{repo: r, tree: t})
			}
		}
		if len(kids) == 0 && !matches(v.query.text(), r.name, r.project) {
			continue
		}
		out = append(out, repoLine{repo: r})
		if !v.folded[r.name] {
			if len(kids) > 0 {
				kids[len(kids)-1].last = true
			}
			out = append(out, kids...)
		}
	}
	return out
}

func (v *repoList) hints() []proto.Hint {
	if v.typing {
		return hints("type", "filter", "enter", "keep", "esc", "clear")
	}
	h := hints("j/k", "move", "enter", "open page", "space", "fold", "h/l", "fold · unfold", "/", "filter", "g g/G", "ends")
	if !v.query.empty() {
		h = append(h, hints("esc", "clear filter")...)
	}
	return h
}

func (v *repoList) handle(k keymap.Key) (bool, wref) {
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
	lines := v.lines()
	if listKeys(k, &v.sel, len(lines), 10, &v.g) {
		return true, wref{}
	}
	if len(lines) == 0 {
		if k.Name == "esc" && !v.query.empty() {
			v.query.clear()
			return true, wref{}
		}
		return k.Name == "/" && v.startTyping(), wref{}
	}
	at := clamp(v.sel.at(), 0, len(lines)-1)
	ln := lines[at]
	// toRepo puts the cursor on the repo row of the focused line.
	toRepo := func() {
		for i := at; i >= 0; i-- {
			if lines[i].tree == nil {
				v.sel.set(i, len(lines))
				return
			}
		}
	}
	switch k.Name {
	case "enter":
		if ln.tree != nil {
			return true, wref{kind: "tree", id: ln.tree.branch}
		}
		return true, wref{kind: "repo", id: ln.repo.name}
	case "space":
		toRepo()
		v.folded[ln.repo.name] = !v.folded[ln.repo.name]
	case "h", "left":
		if ln.tree == nil {
			v.folded[ln.repo.name] = true
		}
		toRepo()
	case "l", "right":
		if v.folded[ln.repo.name] {
			v.folded[ln.repo.name] = false
		} else if ln.tree == nil {
			v.sel.move(1, len(lines))
		}
	case "/":
		v.startTyping()
	case "esc":
		if v.query.empty() {
			return false, wref{}
		}
		v.query.clear()
	default:
		return false, wref{}
	}
	return true, wref{}
}

func (v *repoList) startTyping() bool {
	v.typing = true
	return true
}

func (v *repoList) tick(time.Time) bool { return false }

func (v *repoList) draw(p pen) {
	c := p.c()
	lines := v.lines()
	cols := fitColumns(3, p.w()-1, []column{
		{id: "name", head: "REPO · WORKTREE"},
		{id: "project", head: "PROJECT", w: 10, need: 70},
		{id: "branch", head: "DEFAULT", w: 8, need: 84},
		{id: "release", head: "RELEASE", w: 14, need: 56},
		{id: "trees", head: "WORKTREES", w: 22, need: 100},
		{id: "lanes", head: "LANES", w: 5, need: 44, right: true},
		{id: "tasks", head: "TASKS", w: 5, need: 44, right: true},
	})
	y := 0
	if p.h() >= 8 {
		x := p.label(2, 0, "REPOS")
		x = p.put(x+2, 0, plural(len(v.w.repos), "repo")+" · "+plural(len(v.w.trees), "worktree"), c.TextDim)
		if v.typing || !v.query.empty() {
			x = max(x+2, p.w()-34)
			x = p.put(x, 0, "/ ", c.Amber)
			v.query.draw(p, x, 0, p.w()-x-1, c.Text, v.typing, "repo, branch or task")
		}
		y = 2
	}
	if p.h() >= 6 {
		p.heads(y, cols)
		y++
	}
	list := p.sub(0, y, p.w(), p.h()-y)
	if len(lines) == 0 {
		list.cellA(3, min(1, list.h()-1), list.w()-4, "No repo or worktree matches. esc clears the filter.", c.Muted, italic)
		return
	}
	// A blank line sets the repos apart when all of it fits.
	gaps := 0
	for i, ln := range lines {
		if ln.tree == nil && i > 0 {
			gaps++
		}
	}
	spaced := len(lines)+gaps <= list.h()
	from, to := 0, len(lines)
	if !spaced {
		from, to = v.sel.window(len(lines), list.h())
	}
	at := clamp(v.sel.at(), 0, len(lines)-1)
	ry := 0
	for i := from; i < to; i++ {
		if spaced && lines[i].tree == nil && i > 0 {
			ry++
		}
		v.drawLine(list, ry, cols, lines[i], i == at)
		ry++
	}
}

func (v *repoList) drawLine(p pen, y int, cols []column, ln repoLine, focused bool) {
	c := p.c()
	r := p.row(y, focused, p.tone(projectTone(v.w, ln.repo.project)))
	name := colOf(cols, "name")
	if t := ln.tree; t != nil {
		branch := "├ "
		if ln.last {
			branch = "└ "
		}
		x := r.put(name.x+1, 0, branch, c.Border)
		st := treeState(t)
		x = r.put(x, 0, stateGlyph(st)+" ", r.state(st))
		fg := c.TextDim
		if focused {
			fg = c.Text
		}
		if !t.onDisk {
			fg = c.Muted
		}
		// With room to spare, what the worktree is for sits on a second edge.
		if taskX := name.x + 38; name.w >= 70 {
			r.cell(x, 0, taskX-x-2, t.branch, fg)
			if t.task == "" {
				r.badge(taskX, 0, "NO TASK", c.Bg, c.NoProject)
			} else {
				r.cell(taskX, 0, name.x+name.w-taskX, t.task, c.Muted)
			}
		} else {
			r.cell(x, 0, name.x+name.w-x, t.branch, fg)
		}
		if col := colOf(cols, "branch"); col.w > 0 && t.ahead > 0 {
			r.cell(col.x, 0, col.w, "↑"+itoa(t.ahead), c.Cyan)
		}
		if col := colOf(cols, "release"); col.w > 0 && t.merged {
			r.cell(col.x, 0, col.w, "◆ "+mergedWhere(t), c.Teal)
		}
		if col := colOf(cols, "trees"); col.w > 0 {
			x := col.x
			if t.done {
				x = r.put(x, 0, "✔ done", c.Emerald) + 2
			}
			switch {
			case !t.onDisk:
				r.cell(x, 0, col.x+col.w-x, "removed", c.Muted)
			case t.merged:
				r.cell(x, 0, col.x+col.w-x, "still on disk", c.Amber)
			case t.done:
				r.cell(x, 0, col.x+col.w-x, "◇ not merged", c.Amber)
			case t.pane != "":
				r.cell(x, 0, col.x+col.w-x, "● "+t.pane, c.Cyan)
			}
		}
		if col := colOf(cols, "lanes"); col.w > 0 {
			if n := len(lanesOfTree(v.w, t.branch)); n > 0 {
				r.right(col.x, 0, col.w, itoa(n), c.Muted)
			}
		}
		return
	}
	rp := ln.repo
	fold := "▾ "
	if v.folded[rp.name] {
		fold = "▸ "
	}
	x := r.put(name.x, 0, fold, c.TextDim)
	x = r.cellA(x, 0, min(sw(rp.name), name.x+name.w-x), rp.name, c.Text, bold) + 2
	if name.x+name.w-x > 12 {
		r.cell(x, 0, name.x+name.w-x, rp.path, c.Muted)
	}
	if col := colOf(cols, "project"); col.w > 0 {
		r.cell(col.x, 0, col.w, rp.project, r.tone(projectTone(v.w, rp.project)))
	}
	if col := colOf(cols, "branch"); col.w > 0 {
		r.cell(col.x, 0, col.w, "⑂ "+rp.branch, c.TextDim)
	}
	if col := colOf(cols, "release"); col.w > 0 {
		if len(rp.releases) > 0 {
			x := r.put(col.x, 0, rp.releases[0].tag, c.Teal)
			r.cell(x+1, 0, col.x+col.w-x-1, ago(rp.releases[0].mins), c.Muted)
		} else {
			r.cell(col.x, 0, col.w, "no release", c.Muted)
		}
	}
	trees := treesOfRepo(v.w, rp.name)
	if col := colOf(cols, "trees"); col.w > 0 {
		states := make([]string, len(trees))
		for i, t := range trees {
			states[i] = treeState(t)
		}
		r.laneBar(col.x, 0, col.w, states)
	}
	lanes, tasks := 0, map[string]bool{}
	for _, t := range trees {
		for _, l := range lanesOfTree(v.w, t.branch) {
			if l.status != "done" && l.status != "merged" {
				lanes++
			}
		}
		if task := taskOf(v.w, t.task); task != nil && task.status != "done" {
			tasks[task.title] = true
		}
	}
	if col := colOf(cols, "lanes"); col.w > 0 {
		r.right(col.x, 0, col.w, itoa(lanes), c.TextDim)
	}
	if col := colOf(cols, "tasks"); col.w > 0 {
		r.right(col.x, 0, col.w, itoa(len(tasks)), c.TextDim)
	}
}
