package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

// The bindings panel of a show page: every key that works on the record, grouped by
// where the row comes from, and a trace of how one key is resolved: one walk from the
// noun outward (this noun → this page → global), first row that matches and whose guard holds wins.

type bindRow struct {
	key    string // chord steps are joined with a space
	label  string
	action string
	level  int    // 0 this noun, 1 this page, 2 global
	when   string // a guard on the record, or none
}

var bindLevels = []string{"this noun", "this page", "global"}

func bindRows() []bindRow {
	return []bindRow{
		{"x", "remove from disk", "worktree.remove", 0, "merged"},
		{"m", "move to a project", "worktree.move", 0, ""},
		{"o", "open in the editor", "worktree.open", 0, "on disk"},
		{"p", "spawn a pane here", "pane.spawn", 0, "on disk"},
		{"p", "all properties", "record.props", 0, ""},
		{"y", "copy the path", "worktree.copy_path", 0, ""},
		{"d", "toggle work done", "worktree.mark_done", 0, ""},
		{"d d", "delete the record", "worktree.delete", 0, ""},
		{"j", "next row", "ui.motion", 1, ""},
		{"k", "previous row", "ui.motion", 1, ""},
		{"tab", "next section", "ui.motion", 1, ""},
		{"enter", "open the link, or toggle", "worktree.show.activate", 1, ""},
		{"m", "toggle merged", "worktree.mark_merged", 1, ""},
		{"n", "do the next action", "worktree.next", 1, ""},
		{"b", "show these bindings", "ui.bindings.toggle", 1, ""},
		{"g g", "first row", "ui.motion", 1, ""},
		{"enter", "open the record", "record.open", 2, ""},
		{"x", "archive the record", "record.archive", 2, ""},
		{"m", "mark the record", "record.mark", 2, ""},
		{"s", "star the record", "record.star", 2, ""},
		{".", "menu of every action", "ui.actions", 2, ""},
		{"/", "filter", "ui.filter", 2, ""},
		{"?", "help", "ui.help", 2, ""},
		{"g g", "top of the list", "ui.motion", 2, ""},
		{"G", "bottom of the list", "ui.motion", 2, ""},
		{"g 4", "go to Tasks", "ui.page.goto", 2, ""},
		{"g 9", "go to Prototypes", "ui.page.goto", 2, ""},
		{"esc", "back", "ui.back", 2, ""},
	}
}

// guardHolds evaluates a row's guard on the worktree.
func guardHolds(t *wTree, when string) bool {
	switch when {
	case "merged":
		return t.merged
	case "on disk":
		return t.onDisk
	}
	return true
}

type bstep struct {
	where string
	glyph string
	tone  string
	text  string
}

// bindTrace is the outcome of resolving a key sequence.
type bindTrace struct {
	seq     string
	steps   []bstep
	winner  int // the row that runs, or -1
	pending bool
	result  string
}

// resolveBinding walks the levels from the noun outward for the sequence seq.
func resolveBinding(rows []bindRow, t *wTree, seq string) bindTrace {
	tr := bindTrace{seq: seq, winner: -1}
	prior := ""
	if i := strings.LastIndex(seq, " "); i >= 0 {
		prior = seq[:i]
	}
	if prior == "" {
		tr.steps = append(tr.steps, bstep{"key", "⌨", "cyan", seq + " · mode normal · nothing pending"})
	} else {
		tr.steps = append(tr.steps, bstep{"key", "⌨", "cyan", seq[len(prior)+1:] + " · mode normal · pending " + prior})
	}
	stopped := false
	for level, name := range bindLevels {
		var exact, longer []int
		for i, r := range rows {
			if r.level != level {
				continue
			}
			if r.key == seq {
				exact = append(exact, i)
			} else if strings.HasPrefix(r.key, seq+" ") {
				longer = append(longer, i)
			}
		}
		if stopped {
			for _, i := range append(exact, longer...) {
				tr.steps = append(tr.steps, bstep{name, "·", "", rows[i].key + "  " + rows[i].label + ": shadowed, never reached"})
			}
			continue
		}
		hit := false
		for _, i := range exact {
			r := rows[i]
			switch {
			case hit:
				tr.steps = append(tr.steps, bstep{name, "✖", "rose", r.key + "  " + r.label + ": same key, same level; the row above wins"})
			case !guardHolds(t, r.when):
				tr.steps = append(tr.steps, bstep{name, "✖", "amber", r.key + "  " + r.label + ": off while not " + r.when})
			default:
				hit, tr.winner = true, i
				tr.steps = append(tr.steps, bstep{name, "✔", "emerald", r.key + "  " + r.label + ": exact match, runs"})
			}
		}
		switch {
		case hit:
			stopped = true
			for _, i := range longer {
				tr.steps = append(tr.steps, bstep{name, "·", "", rows[i].key + "  " + rows[i].label + ": never reached, " + seq + " runs first"})
			}
		case len(longer) > 0:
			stopped, tr.pending = true, true
			tr.steps = append(tr.steps, bstep{name, "…", "amber", seq + " starts " + rows[longer[0]].key + ": wait for the next key"})
		case len(exact) == 0:
			tr.steps = append(tr.steps, bstep{name, "○", "", "no row for " + seq})
		}
	}
	switch {
	case tr.winner >= 0:
		r := rows[tr.winner]
		tr.result = "Runs " + r.action + ": " + r.label + ", from " + bindLevels[r.level] + "."
	case tr.pending:
		tr.result = "Pending " + seq + ": the next key finishes the chord, on any level."
	default:
		tr.result = "No row anywhere: the key goes to the widget, which ignores it."
	}
	return tr
}

// bindState says in a word what happens to row i when its key is pressed.
func bindState(rows []bindRow, t *wTree, i int) (word, tone string) {
	r := rows[i]
	seq := ""
	for _, part := range strings.Fields(r.key) {
		seq = strings.TrimSpace(seq + " " + part)
		tr := resolveBinding(rows, t, seq)
		switch {
		case seq != r.key && !tr.pending:
			return "✖ never reached: " + seq + " runs first", "rose"
		case seq != r.key:
			continue
		case tr.winner == i:
			return "✔ runs", "emerald"
		case !guardHolds(t, r.when):
			return "○ off while not " + r.when, "amber"
		case tr.winner >= 0 && rows[tr.winner].level == r.level:
			return "✖ conflict: " + rows[tr.winner].label + " wins", "rose"
		case tr.winner >= 0:
			return "· shadowed by " + bindLevels[rows[tr.winner].level], ""
		case tr.pending:
			return "· shadowed by chord", ""
		}
	}
	return "○ unreachable", ""
}

// bindingsView is a worktree's show page with its bindings panel open.
type bindingsView struct {
	w       *world
	tree    string
	rows    []bindRow
	sel     sel
	g       bool
	trying  bool
	pending string
	trace   bindTrace
	shown   int // steps of the trace revealed so far
	playing bool
	beat    beat
}

func newBindings(w *world, t *wTree) *bindingsView {
	v := &bindingsView{w: w, tree: t.branch, rows: bindRows()}
	v.sel.set(0, len(v.rows))
	v.follow()
	return v
}

func (v *bindingsView) name() string { return "Bindings" }

func (v *bindingsView) record() *wTree { return treeOf(v.w, v.tree) }

// follow shows the whole trace of the focused row's key.
func (v *bindingsView) follow() {
	v.trace = resolveBinding(v.rows, v.record(), v.rows[v.sel.at()].key)
	v.shown, v.playing = len(v.trace.steps), false
}

func (v *bindingsView) play(tr bindTrace) {
	v.trace, v.shown, v.playing = tr, 1, true
}

func (v *bindingsView) hints() []proto.Hint {
	if v.trying {
		return hints("type", "any key: watch it resolve", "esc", "stop trying")
	}
	return hints("j/k", "move", "h/l", "level", "enter", "replay step by step", "t", "try keys", "g g/G", "ends")
}

func (v *bindingsView) handle(k keymap.Key) (bool, wref) {
	if v.trying {
		if k.Name == "esc" {
			v.trying, v.pending = false, ""
			v.follow()
			return true, wref{}
		}
		if k.Name == "" {
			return false, wref{}
		}
		seq := strings.TrimSpace(v.pending + " " + k.Name)
		tr := resolveBinding(v.rows, v.record(), seq)
		v.pending = ""
		if tr.pending {
			v.pending = seq
		}
		if tr.winner >= 0 {
			v.sel.set(tr.winner, len(v.rows))
		}
		v.play(tr)
		return true, wref{}
	}
	if listKeys(k, &v.sel, len(v.rows), 10, &v.g) {
		v.follow()
		return true, wref{}
	}
	switch k.Name {
	case "h", "left", "l", "right":
		level := v.rows[v.sel.at()].level
		want := (level + 1) % len(bindLevels)
		if k.Name == "h" || k.Name == "left" {
			want = (level + len(bindLevels) - 1) % len(bindLevels)
		}
		for i, r := range v.rows {
			if r.level == want {
				v.sel.set(i, len(v.rows))
				break
			}
		}
		v.follow()
	case "enter":
		v.play(resolveBinding(v.rows, v.record(), v.rows[v.sel.at()].key))
	case "t":
		v.trying, v.pending = true, ""
		v.trace, v.shown, v.playing = bindTrace{winner: -1}, 0, false
	default:
		return false, wref{}
	}
	return true, wref{}
}

func (v *bindingsView) tick(now time.Time) bool {
	if !v.playing {
		v.beat.step(now, time.Hour)
		return false
	}
	if !v.beat.step(now, 280*time.Millisecond) {
		return false
	}
	v.shown++
	if v.shown >= len(v.trace.steps) {
		v.shown, v.playing = len(v.trace.steps), false
	}
	return true
}

func (v *bindingsView) draw(p pen) {
	t := v.record()
	if t == nil {
		return
	}
	y := 0
	if p.h() >= 14 {
		drawTreeHead(p, v.w, t)
		y = 3
	}
	body := p.sub(0, y, p.w(), p.h()-y)
	switch {
	case body.w() >= 104:
		tw := clamp(body.w()*44/100, 46, 84)
		v.drawList(body.sub(0, 0, body.w()-tw-1, body.h()))
		side := body.panel(body.w()-tw, 0, tw, body.h(), p.c().Surface)
		v.drawTrace(side.inset(2, 0))
	case body.h() >= 16:
		th := clamp(len(v.trace.steps)+5, 8, body.h()/2)
		v.drawList(body.sub(0, 0, body.w(), body.h()-th-1))
		under := body.panel(0, body.h()-th, body.w(), th, p.c().Surface)
		v.drawTrace(under.inset(2, 0))
	default:
		v.drawList(body)
	}
}

func (v *bindingsView) drawList(p pen) {
	c := p.c()
	t := v.record()
	cols := fitColumns(ledgerMargin, p.w()-1, []column{
		{id: "key", head: "KEY", w: 6},
		{id: "does", head: "DOES"},
		{id: "action", head: "ACTION", w: 24, need: 96},
		{id: "state", head: "WHEN PRESSED", w: 34, need: 62},
	})
	x := p.label(2, 0, "BINDINGS")
	runs := 0
	for i := range v.rows {
		if word, _ := bindState(v.rows, t, i); strings.HasPrefix(word, "✔") {
			runs++
		}
	}
	p.cell(x+2, 0, p.w()-x-3, itoa(runs)+" of "+plural(len(v.rows), "row")+" run on this record", c.TextDim)
	if p.h() >= 8 {
		p.heads(1, cols)
	}
	list := p.sub(0, 2, p.w(), p.h()-2)
	// Rows and, between the levels, a blank line when there is room.
	type placed struct{ row, y int }
	var lines []placed
	y, cy := 0, 0
	spaced := len(v.rows)+2 <= list.h()
	for i, r := range v.rows {
		if spaced && i > 0 && r.level != v.rows[i-1].level {
			y++
		}
		if i == v.sel.at() {
			cy = y
		}
		lines = append(lines, placed{i, y})
		y++
	}
	top := clamp(cy-list.h()/2, 0, max(y-list.h(), 0))
	for _, l := range lines {
		ly := l.y - top
		if ly < 0 || ly >= list.h() {
			continue
		}
		r := v.rows[l.row]
		focused := l.row == v.sel.at() && !v.trying
		b := list.row(ly, focused, vt.ColorDefault)
		if v.trying && l.row == v.trace.winner && !v.playing {
			b = list.band(ly, c.SurfaceHi)
			b.putA(0, 0, "▶", c.Emerald, bold)
		}
		if l.row == 0 || v.rows[l.row-1].level != r.level || ly == 0 {
			b.cellA(2, 0, ledgerMargin-3, strings.ToUpper(bindLevels[r.level]), c.Muted, bold)
		}
		word, tone := bindState(v.rows, t, l.row)
		live := strings.HasPrefix(word, "✔")
		key := colOf(cols, "key")
		keyFG, doesFG := c.Amber, c.Text
		if !live {
			keyFG, doesFG = c.Muted, c.Muted
		}
		b.cellA(key.x, 0, key.w, r.key, keyFG, bold)
		does := colOf(cols, "does")
		b.cell(does.x, 0, does.w, r.label, doesFG)
		if col := colOf(cols, "action"); col.w > 0 {
			b.cell(col.x, 0, col.w, r.action, c.TextDim)
		}
		if col := colOf(cols, "state"); col.w > 0 {
			b.cell(col.x, 0, col.w, word, b.tone(tone))
		}
	}
}

func (v *bindingsView) drawTrace(p pen) {
	c := p.c()
	x := p.label(0, 0, "RESOLVE")
	x += 2
	switch {
	case v.trying && v.trace.seq == "":
		p.badge(x, 0, "PRESS ANY KEY", c.Bg, p.focus())
		p.cellA(0, 2, p.w(), "Every key you press is resolved here, step by step.", c.TextDim, plain)
		for i, l := range wrap("Try x (a guard is off), p (two rows clash), m (the noun shadows the page), g then g or 4 (a chord), d (it hides d d).", p.w()) {
			p.cellA(0, 4+i, p.w(), l, c.Muted, italic)
		}
		return
	case v.trying:
		x = p.badge(x, 0, "TRYING", c.Bg, p.focus()) + 1
	}
	for _, part := range strings.Fields(v.trace.seq) {
		x = p.badge(x, 0, part, c.Bg, c.Amber) + 1
	}
	if p.w()-x > 22 {
		p.right(x, 0, p.w()-x, "noun → page → global", c.Muted)
	}
	y := 2
	for i, s := range v.trace.steps {
		if i >= v.shown || y >= p.h() {
			break
		}
		fg := c.Text
		if s.tone == "" {
			fg = c.Muted
		}
		b := p.sub(0, y, p.w(), 1)
		if v.playing && i == v.shown-1 {
			b = p.band(y, c.SurfaceHi)
		}
		b.cell(0, 0, 10, s.where, c.TextDim)
		b.putA(10, 0, s.glyph, b.tone(s.tone), bold)
		b.cell(12, 0, p.w()-12, s.text, fg)
		y++
	}
	if v.shown < len(v.trace.steps) {
		return
	}
	y++
	tone := c.Emerald
	if v.trace.pending {
		tone = c.Amber
	} else if v.trace.winner < 0 {
		tone = c.Muted
	}
	for i, l := range wrap(v.trace.result, p.w()-2) {
		if y+i < p.h() {
			if i == 0 {
				p.putA(0, y, "▶", tone, bold)
			}
			p.cellA(2, y+i, p.w()-2, l, c.Text, bold)
		}
	}
}
