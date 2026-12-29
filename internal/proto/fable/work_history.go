package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

// History is one row per action that was performed, by the owner, an agent or Bright
// itself, with the note that was written on it. A destructive action keeps a copy.

type wAction struct {
	mins     int    // how long ago
	who      string // you, Bright, or the pane of an agent
	label    string // ACTION, in words
	verb     string // the action's id
	noun     string
	what     string
	note     string
	tree     string
	task     string
	before   string
	after    string
	lost     bool   // destructive: something was thrown away
	copyAt   string // where the kept copy is
	copySize string
	lines    int
	undone   bool
	restored bool
}

const keptDir = "~/.local/share/bright/kept/"

func worldActions(w *world) []*wAction {
	t := func(i int) string { return w.tasks[i].title }
	return []*wAction{
		{mins: 6, who: "work-pages", label: "Committed 3 files", verb: "git.commit", noun: "worktree", what: "proto/work-pages", tree: "proto/work-pages", task: t(1),
			before: "7 files uncommitted", after: "4 files uncommitted · 6 commits ahead"},
		{mins: 14, who: "you", label: "Reset a changed file", verb: "file.reset", noun: "file", what: "internal/render/dag_layout.go", tree: "spike/dag-node",
			note: "The layered layout went nowhere. Keeping dag.go and its test.", before: "+212 −0, not committed", after: "as in the last commit",
			lost: true, copyAt: keptDir + "dag_layout.go.1225-2126", copySize: "6.8 KB", lines: 212},
		{mins: 41, who: "you", label: "Spawned a pane", verb: "pane.spawn", noun: "pane", what: "work-pages", tree: "proto/work-pages", task: t(1),
			note: "Opus for the page prototypes; fable reviews.", before: "no pane in the worktree", after: "claude · opus, working"},
		{mins: 48, who: "store-nouns", label: "Marked work done", verb: "worktree.mark_done", noun: "worktree", what: "feat/store-worktree-nouns", tree: "feat/store-worktree-nouns", task: t(2),
			note: "Both lanes green. Needs the owner to merge: it touches the seed.", before: "not done", after: "done"},
		{mins: 52, who: "Bright", label: "Asked you a question", verb: "question.ask", noun: "question", what: "Merge into main now, or wait for review?", tree: "feat/store-worktree-nouns", task: t(2),
			before: "pane working", after: "pane waiting for you"},
		{mins: 95, who: "Bright", label: "Released v0.3.74", verb: "release.publish", noun: "release", what: "gemini-neon", after: "tagged, signed and installed"},
		{mins: 110, who: "you", label: "Merged into main", verb: "worktree.mark_merged", noun: "worktree", what: "feat/tasks-lanes", tree: "feat/tasks-lanes", task: t(0),
			note: "Squash. CI green on d999d94.", before: "4 commits ahead of main", after: "merged · in v0.3.74"},
		{mins: 180, who: "tasks-lanes", label: "Marked work done", verb: "worktree.mark_done", noun: "worktree", what: "feat/tasks-lanes", tree: "feat/tasks-lanes", task: t(0), before: "not done", after: "done"},
		{mins: 200, who: "you", label: "Changed a setting", verb: "setting.set", noun: "setting", what: "ui.tasks_layout", note: "Trying the lanes layout as the default for a day.", before: "split", after: "lanes"},
		{mins: 270, who: "showcase", label: "Marked work done", verb: "worktree.mark_done", noun: "worktree", what: "docs/noun-experiences", tree: "docs/noun-experiences", task: t(11), before: "not done", after: "done"},
		{mins: 310, who: "Bright", label: "Released v0.3.73", verb: "release.publish", noun: "release", what: "gemini-neon", after: "tagged, signed and installed"},
		{mins: 600, who: "modal-trap", label: "Marked work done", verb: "worktree.mark_done", noun: "worktree", what: "fix/modal-trap", tree: "fix/modal-trap", task: t(10),
			note: "Story added: overlay keeps focus after a resize.", before: "not done", after: "done"},
		{mins: 1500, who: "you", label: "Merged into main", verb: "worktree.mark_merged", noun: "worktree", what: "feat/project-colors", tree: "feat/project-colors", task: t(4), before: "2 commits ahead of main", after: "merged · in v0.3.72"},
		{mins: 1640, who: "you", label: "Removed a worktree from disk", verb: "worktree.remove", noun: "worktree", what: "feat/today-subtasks", tree: "feat/today-subtasks", task: t(5),
			note: "Merged in v0.3.71; the branch stays on origin.", before: "on disk, 41 MB", after: "removed",
			lost: true, copyAt: keptDir + "gemini-neon-today.tar", copySize: "38 MB"},
		{mins: 1790, who: "Bright", label: "Released v0.3.70", verb: "release.publish", noun: "release", what: "gemini-neon", after: "tagged, signed and installed"},
		{mins: 2100, who: "you", label: "Deleted a lane", verb: "lane.delete", noun: "lane", what: "Old inspector lane", tree: "feat/binding-sandbox", task: t(6),
			before: "parked, 0 panes", after: "deleted", lost: true, copyAt: keptDir + "lane-old-inspector.json", copySize: "1.2 KB"},
	}
}

// actionWhen is the day and the clock time of an action. The fake now is Fri 25 Dec, 21:40.
func actionWhen(mins int) (day, clock string) {
	const now = 21*60 + 40
	at := now - mins
	back := 0
	for at < 0 {
		at += 24 * 60
		back++
	}
	days := []string{"Today · Fri 25 Dec", "Yesterday · Thu 24 Dec", "Wed 23 Dec", "Tue 22 Dec"}
	two := func(n int) string { return string(rune('0'+n/10)) + string(rune('0'+n%10)) }
	return days[min(back, len(days)-1)], two(at/60) + ":" + two(at%60)
}

// actionWho is the glyph and tone of who did it.
func actionWho(who string) (glyph, tone string) {
	switch who {
	case "you":
		return "◆", "violet"
	case "Bright":
		return "◇", "teal"
	}
	return "●", "cyan"
}

var (
	changeKinds = []string{"Destructive", "Can be undone", "Nothing to undo"}
	noteKinds   = []string{"With a note", "No note"}
)

// actionFacets are an action's values for the filter, in the order of historyFacets.
var historyFacets = []string{"Project", "Worktree", "Task", "Who", "Noun", "Action", "Change", "Note"}

func actionFacets(w *world, a *wAction) []string {
	project := ""
	if t := taskOf(w, a.task); t != nil {
		project = t.project
	}
	change := changeKinds[1]
	switch {
	case a.lost:
		change = changeKinds[0]
	case a.before == "":
		change = changeKinds[2]
	}
	return []string{project, a.tree, a.task, a.who, a.noun, a.label, change, onOff(a.note != "", noteKinds[0], noteKinds[1])}
}

// historyView is the History page.
type historyView struct {
	w       *world
	sel     sel
	g       bool
	pick    *filterPick
	query   *line
	typing  bool
	drawer  bool
	writing bool
	input   *line
	note    note
}

func newHistory(w *world) *historyView {
	return &historyView{w: w, pick: newFilterPick(historyFacets...), query: newLine("", 30), input: newLine("", 90)}
}

func (v *historyView) name() string { return "History" }

func (v *historyView) facets() [][]string {
	out := make([][]string, len(v.w.actions))
	for i, a := range v.w.actions {
		out[i] = actionFacets(v.w, a)
	}
	return out
}

func (v *historyView) rows() []*wAction {
	var out []*wAction
	for _, a := range v.w.actions {
		if v.pick.shows(actionFacets(v.w, a)) && matches(v.query.text(), a.label, a.what, a.who, a.note, a.verb, a.tree) {
			out = append(out, a)
		}
	}
	return out
}

func (v *historyView) focused() *wAction {
	rows := v.rows()
	if len(rows) == 0 {
		return nil
	}
	return rows[clamp(v.sel.at(), 0, len(rows)-1)]
}

func (v *historyView) hints() []proto.Hint {
	switch {
	case v.pick.isOpen():
		return v.pick.hints()
	case v.writing:
		return hints("type", "the note", "enter", "save", "esc", "cancel")
	case v.typing:
		return hints("type", "search notes too", "enter", "keep", "esc", "clear")
	}
	h := hints("j/k", "move", "enter", onOff(v.drawer, "open its page", "drawer"), "n", "note", "u", "undo", "r", "restore the kept copy",
		"f", "filter", "D", "destructive only", "N", "with notes only", "/", "search", "g g/G", "ends")
	if v.pick.narrowed() {
		h = append(h, hints("F", "show all")...)
	}
	if v.drawer || !v.query.empty() {
		h = append(h, hints("esc", "back")...)
	}
	return h
}

func (v *historyView) handle(k keymap.Key) (bool, wref) {
	a := v.focused()
	switch {
	case v.pick.isOpen():
		if v.pick.handle(k, v.facets()) {
			v.sel.set(0, 1)
		}
		return true, wref{}
	case v.writing:
		switch k.Name {
		case "esc":
			v.writing = false
		case "enter":
			v.writing = false
			if a != nil {
				a.note = strings.TrimSpace(v.input.text())
				v.note.say("violet", onOff(a.note != "", "Note saved on: "+a.label, "Note removed"))
			}
		default:
			v.input.handle(k)
		}
		return true, wref{}
	case v.typing:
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
	if listKeys(k, &v.sel, len(v.rows()), 10, &v.g) {
		return true, wref{}
	}
	switch k.Name {
	case "f":
		v.drawer = false
		v.pick.start()
	case "F":
		v.pick.showAll()
	case "D":
		v.pick.toggleOnly("Change", changeKinds, changeKinds[0])
		v.sel.set(0, 1)
	case "N":
		v.pick.toggleOnly("Note", noteKinds, noteKinds[0])
		v.sel.set(0, 1)
	case "/":
		v.typing = true
	case "enter":
		if a == nil {
			break
		}
		if v.drawer {
			v.drawer = false
			return true, wref{kind: "action", id: actionID(v.w, a)}
		}
		v.drawer = true
	case "n":
		if a != nil {
			v.writing = true
			v.input.set(a.note)
		}
	case "u":
		if a != nil {
			v.note.say(undoAction(v.w, a))
			v.follow(a)
		}
	case "r":
		if a != nil {
			v.note.say(restoreAction(v.w, a))
			v.follow(a)
		}
	case "esc":
		switch {
		case v.drawer:
			v.drawer = false
		case !v.query.empty():
			v.query.clear()
		default:
			return false, wref{}
		}
	default:
		return false, wref{}
	}
	return true, wref{}
}

// follow keeps the cursor on a when rows were added above it.
func (v *historyView) follow(a *wAction) {
	rows := v.rows()
	for i, x := range rows {
		if x == a {
			v.sel.set(i, len(rows))
		}
	}
}

// actionID names an action for a link: its place in the history, oldest first.
func actionID(w *world, a *wAction) string {
	for i, x := range w.actions {
		if x == a {
			return itoa(len(w.actions) - i)
		}
	}
	return ""
}

func actionOf(w *world, id string) *wAction {
	for _, a := range w.actions {
		if actionID(w, a) == id {
			return a
		}
	}
	return nil
}

// recordAction puts a new action at the top of the history.
func recordAction(w *world, a *wAction) { w.actions = append([]*wAction{a}, w.actions...) }

// undoAction reverses a and says, as tone and text, what happened.
func undoAction(w *world, a *wAction) (tone, text string) {
	switch {
	case a.undone:
		return "amber", "Already undone"
	case a.lost:
		return "amber", "This threw something away: restore its kept copy with r"
	case a.before == "":
		return "amber", "Nothing to go back to: " + a.label + " has no earlier state"
	}
	a.undone = true
	if t := treeOf(w, a.tree); t != nil {
		switch a.verb {
		case "worktree.mark_done":
			setDone(t, false)
		case "worktree.mark_merged":
			setMerged(w, t, false)
		}
	}
	recordAction(w, &wAction{who: "you", label: "Undid: " + a.label, verb: "history.undo", noun: a.noun, what: a.what, tree: a.tree, task: a.task, before: a.after, after: a.before})
	return "cyan", "Undone: " + a.what + " is " + a.before + " again"
}

// restoreAction brings back the copy that a destructive action kept.
func restoreAction(w *world, a *wAction) (tone, text string) {
	switch {
	case !a.lost:
		return "amber", "Nothing was thrown away here, so no copy was kept: u undoes it"
	case a.restored:
		return "amber", "The kept copy is already restored"
	}
	a.restored = true
	if t := treeOf(w, a.tree); t != nil {
		switch a.verb {
		case "file.reset":
			t.files = append(t.files, wFile{path: a.what, state: "modified", add: a.lines})
		case "worktree.remove":
			t.onDisk = true
		}
	}
	recordAction(w, &wAction{who: "you", label: "Restored the kept copy", verb: "history.restore", noun: a.noun, what: a.what, tree: a.tree, task: a.task, before: a.after, after: "as it was before: " + strings.ToLower(a.label)})
	return "emerald", "Restored " + a.what + " from " + a.copyAt
}

// resetFile throws away the uncommitted changes of one file, keeps a copy and records it.
func resetFile(w *world, t *wTree, path, note string) *wAction {
	for i, f := range t.files {
		if f.path != path {
			continue
		}
		t.files = append(t.files[:i:i], t.files[i+1:]...)
		a := &wAction{who: "you", label: "Reset a changed file", verb: "file.reset", noun: "file", what: path, tree: t.branch, task: t.task,
			note: note, before: "+" + itoa(f.add) + " −" + itoa(f.del) + ", not committed", after: "as in the last commit",
			lost: true, copyAt: keptDir + shortPath(path) + ".1225-2140", copySize: itoa(max((f.add+f.del)*34/1000, 1)) + " KB", lines: f.add + f.del}
		recordAction(w, a)
		return a
	}
	return nil
}

func (v *historyView) tick(now time.Time) bool { return v.note.tick(now) }

func (v *historyView) draw(p pen) {
	c := p.c()
	facets := v.facets()
	y := 0
	if p.h() >= 9 {
		lost, noted := 0, 0
		for _, a := range v.w.actions {
			if a.lost {
				lost++
			}
			if a.note != "" {
				noted++
			}
		}
		x := p.label(2, 0, "HISTORY")
		x = p.put(x+2, 0, plural(len(v.w.actions), "action")+" · ", c.TextDim)
		x = p.put(x, 0, itoa(lost)+" destructive", c.Rose)
		x = p.put(x, 0, " · "+itoa(noted)+" with a note", c.TextDim)
		if v.typing || !v.query.empty() {
			x = max(x+2, p.w()-34)
			x = p.put(x, 0, "/ ", c.Amber)
			v.query.draw(p, x, 0, p.w()-x-1, c.Text, v.typing, "action, record or note")
		}
		if !v.pick.drawLine(p, 1, facets) {
			p.cell(2, 1, p.w()-3, "f filters by project, worktree, task, who, noun, action, change or note", c.Muted)
		}
		y = 3
	}
	cols := fitColumns(3, p.w()-1, []column{
		{id: "time", head: "TIME", w: 5},
		{id: "who", head: "WHO", w: 14, need: 64},
		{id: "action", head: "ACTION", w: onOffInt(p.w() >= 120, 32, 28)},
		{id: "what", head: "WHAT", w: onOffInt(p.w() >= 120, 34, 26), need: 84},
		{id: "note", head: "NOTE"},
	})
	if p.h() >= 6 {
		p.heads(y, cols)
		y++
	}
	bottom := p.h()
	if p.h() >= 8 {
		bottom--
		if v.writing {
			b := p.band(bottom, c.SurfaceHi)
			ix := b.putA(1, 0, "✎ Note: ", c.Violet, bold)
			v.input.draw(b, ix, 0, b.w()-ix-1, c.Text, true, "why, or what to remember")
		} else {
			p.noteLine(bottom, &v.note, "One row per action. n writes a note on it; / searches the notes too.")
		}
	}
	list := p.sub(0, y, p.w(), bottom-y)
	rows := v.rows()
	if len(rows) == 0 {
		list.cellA(3, min(1, list.h()-1), list.w()-4, "No action matches. F shows everything again.", c.Muted, italic)
	} else {
		v.drawRows(list, cols, rows)
	}
	switch dw := drawerW(p.w()); {
	case v.pick.isOpen():
		v.pick.draw(list, facets)
	case v.drawer && dw > 0 && list.h() >= 4 && len(rows) > 0:
		d := list.drawerPen(dw)
		a := rows[clamp(v.sel.at(), 0, len(rows)-1)]
		d.cellA(0, 0, d.w(), a.label, onOffColor(a.lost, c.Rose, c.Text), bold)
		d.cell(0, 1, d.w(), a.what, c.TextDim)
		drawLedger(d.sub(0, 3, d.w(), d.h()-3), actionRows(v.w, a, d.w()-15, false), -1, 12)
	}
}

// drawRows draws the actions under day headings; the cursor only stops on actions.
func (v *historyView) drawRows(list pen, cols []column, rows []*wAction) {
	type placed struct {
		head string
		a    *wAction
	}
	var lines []placed
	cur, last := 0, ""
	at := clamp(v.sel.at(), 0, len(rows)-1)
	for i, a := range rows {
		if day, _ := actionWhen(a.mins); day != last {
			last = day
			n := 0
			for _, x := range rows {
				if d, _ := actionWhen(x.mins); d == day {
					n++
				}
			}
			lines = append(lines, placed{head: day + " · " + plural(n, "action")})
		}
		if i == at {
			cur = len(lines)
		}
		lines = append(lines, placed{a: a})
	}
	top := clamp(cur-list.h()+2, 0, max(len(lines)-list.h(), 0))
	if cur <= 1 {
		top = 0
	}
	for i := top; i < len(lines) && i-top < list.h(); i++ {
		if lines[i].a == nil {
			list.putA(1, i-top, lines[i].head, list.c().Text, bold)
			continue
		}
		drawActionRow(list, i-top, cols, lines[i].a, i == cur && !v.pick.isOpen(), v.query.text())
	}
}

func onOffInt(on bool, yes, no int) int {
	if on {
		return yes
	}
	return no
}

func drawActionRow(p pen, y int, cols []column, a *wAction, focused bool, query string) {
	c := p.c()
	strip := vt.ColorDefault
	if a.lost && !a.restored {
		strip = c.Rose
	}
	b := p.row(y, focused, strip)
	fg := c.TextDim
	if focused {
		fg = c.Text
	}
	if a.undone {
		fg = c.Muted
	}
	_, clock := actionWhen(a.mins)
	tm := colOf(cols, "time")
	b.cell(tm.x, 0, tm.w, clock, c.Muted)
	if col := colOf(cols, "who"); col.w > 0 {
		g, tone := actionWho(a.who)
		x := b.put(col.x, 0, g+" ", b.tone(tone))
		b.cell(x, 0, col.w-2, a.who, c.TextDim)
	}
	act := colOf(cols, "action")
	label, actFG, attr := a.label, c.Text, plain
	switch {
	case a.undone:
		label, actFG = a.label+" (undone)", c.Muted
	case a.lost && a.restored:
		label, actFG = a.label+" (restored)", c.Muted
	case a.lost:
		actFG, attr = c.Rose, bold
	}
	b.cellA(act.x, 0, act.w, label, actFG, attr)
	if col := colOf(cols, "what"); col.w > 0 {
		b.mark(col.x, 0, col.w, a.what, query, fg, c.Amber)
	}
	if col := colOf(cols, "note"); col.w > 0 {
		switch {
		case a.note != "":
			x := b.put(col.x, 0, "✎ ", c.Violet)
			b.mark(x, 0, col.w-2, a.note, query, fg, c.Amber)
		case a.lost && !a.restored:
			b.cell(col.x, 0, col.w, "copy kept · "+a.copySize+" · r restores", c.Muted)
		}
	}
}

// actionRows is one action as a ledger: the note, what changed, the kept copy, links.
// full makes the links rows that can be followed.
func actionRows(w *world, a *wAction, width int, full bool) []lrow {
	day, clock := actionWhen(a.mins)
	g, tone := actionWho(a.who)
	rows := section("WHEN", 0, "", lrow{text: clock + " · " + day, note: agoWords(a.mins) + ""})
	who := lrow{glyph: g, gtone: tone, text: a.who}
	if p := paneOf(w, a.who); p != nil {
		who.note = "an agent, in this pane"
		if full {
			who.ref = wref{"pane", p.name}
		}
	}
	rows = append(rows, section("WHO", 0, "", who)...)
	var note []lrow
	for _, l := range wrap(a.note, max(width, 12)) {
		if l != "" {
			note = append(note, lrow{text: l, bold: true})
		}
	}
	rows = append(rows, section("NOTE", 0, "no note yet", note...)...)
	rows = append(rows, section("BEFORE", 0, "", lrow{text: onOff(a.before != "", a.before, "nothing: this was new")})...)
	rows = append(rows, section("AFTER", 0, "", lrow{text: a.after, bold: true})...)
	if a.lost {
		size := a.copySize
		if a.lines > 0 {
			size += " · " + plural(a.lines, "line") + " of changes"
		}
		rows = append(rows, section("KEPT", 0, "",
			lrow{glyph: "▪", gtone: "rose", text: a.copyAt, bold: true},
			lrow{text: size, note: onOff(a.restored, "restored", "still there")})...)
	}
	var can []string
	switch {
	case a.lost && !a.restored:
		can = append(can, "r restore the kept copy")
	case !a.lost && !a.undone && a.before != "":
		can = append(can, "u undo")
	}
	can = append(can, onOff(a.note == "", "n add a note", "n edit the note"))
	rows = append(rows, section("NOW", 0, "", lrow{glyph: "▶", gtone: "cyan", text: strings.Join(can, " · "), bold: true, note: onOff(full, "from the History list", "")})...)
	var linked []lrow
	if t := treeOf(w, a.tree); t != nil {
		linked = append(linked, treeLink(t))
	}
	if a.task != "" {
		linked = append(linked, taskLink(w, a.task))
	}
	if !full {
		for i := range linked {
			linked[i].ref = wref{}
		}
	}
	return append(rows, section("LINKED", 0, "no linked record", linked...)...)
}

// historyOfTree is the HISTORY section of a worktree's page.
func historyOfTree(w *world, branch string) []lrow {
	var out []lrow
	for _, a := range w.actions {
		if a.tree != branch {
			continue
		}
		_, clock := actionWhen(a.mins)
		g, tone := actionWho(a.who)
		row := link("", g, tone, a.label, onOff(a.note != "", "✎ "+a.note, a.who), wref{"action", actionID(w, a)})
		row.right = onOff(a.mins < 1300, clock, ago(a.mins))
		if a.lost {
			row.gtone = "rose"
		}
		out = append(out, row)
	}
	return out
}
