package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

// A show page is a ledger: the name of a section is printed once in the left margin
// and every row under it is one line. Rows that lead somewhere can be focused.

type lrow struct {
	sec   string // the section this row starts; empty on its other rows
	side  int    // 0: the main column, 1: the second column on a wide page
	glyph string
	gtone string // a tone name, or a state name
	text  string
	bold  bool
	note  string
	right string
	badge string // an orange warning instead of text
	bars  []string
	ref   wref   // enter opens this record
	act   string // done, merged or next: what enter or space does here
	key   string // the key shown at the right of an action row
	lead  string // a key shown before the text, as in a list of steps
	mark  bool   // set apart from the other rows, without being the focus
}

func canFocus(r lrow) bool { return r.ref.kind != "" || r.act != "" }

const ledgerMargin = 14

// drawLedger draws rows in p. cursor is the index of the focused row, or -1.
func drawLedger(p pen, rows []lrow, cursor, margin int) {
	if p.w() >= 132 && hasSide(rows) {
		var left, right []lrow
		lc, rc := -1, -1
		for i, r := range rows {
			if r.side == 1 {
				if i == cursor {
					rc = len(right)
				}
				right = append(right, r)
				continue
			}
			if i == cursor {
				lc = len(left)
			}
			left = append(left, r)
		}
		if len(right) > 0 {
			lw := p.w() * 56 / 100
			drawLedgerColumn(p.sub(0, 0, lw-1, p.h()), left, lc, margin)
			drawLedgerColumn(p.sub(lw+1, 0, p.w()-lw-1, p.h()), right, rc, margin)
			return
		}
	}
	drawLedgerColumn(p, rows, cursor, margin)
}

func hasSide(rows []lrow) bool {
	for _, r := range rows {
		if r.side == 1 {
			return true
		}
	}
	return false
}

func drawLedgerColumn(p pen, rows []lrow, cursor, margin int) {
	drawLedgerRows(p, rows, cursor, margin, true)
}

// drawLedgerTight draws the rows from the top with no blank lines between sections.
func drawLedgerTight(p pen, rows []lrow, cursor, margin int) {
	drawLedgerRows(p, rows, cursor, margin, false)
}

func drawLedgerRows(p pen, rows []lrow, cursor, margin int, airy bool) {
	c := p.c()
	// One blank line before each section, when everything still fits.
	type placed struct {
		row lrow
		at  int
	}
	gaps := 0
	for i, r := range rows {
		if r.sec != "" && i > 0 {
			gaps++
		}
	}
	spaced := airy && (len(rows)+gaps <= p.h() || cursor >= 0)
	var lines []placed
	y, cy := 0, 0
	for i, r := range rows {
		if spaced && r.sec != "" && i > 0 {
			y++
		}
		if i == cursor {
			cy = y
		}
		lines = append(lines, placed{r, y})
		y++
	}
	top := clamp(cy-p.h()*2/3, 0, max(y-p.h(), 0))
	if !airy {
		top = 0
	}
	if margin > p.w()/3 {
		margin = max(p.w()/4, 0)
	}
	for i, l := range lines {
		ly := l.at - top
		if ly < 0 || ly >= p.h() {
			continue
		}
		r := l.row
		b := p.row(ly, i == cursor, vt.ColorDefault)
		if r.mark && i != cursor {
			b = p.band(ly, c.SurfaceHi)
		}
		if r.sec != "" && margin > 4 {
			b.cellA(2, 0, margin-3, r.sec, c.Muted, bold)
		}
		x := margin
		if r.glyph != "" {
			b.put(x, 0, r.glyph, glyphTone(b, r.gtone))
		}
		x += 2
		end := b.w() - 1
		if r.key != "" && b.w() > 50 {
			end -= sw(r.key) + 1
			b.put(end+1, 0, r.key, c.Amber)
		}
		if r.right != "" && b.w() > 44 {
			end -= sw(r.right) + 1
			b.put(end+1, 0, r.right, c.Muted)
		}
		if r.lead != "" {
			b.cellA(x, 0, 6, r.lead, c.Amber, bold)
			x += 7
		}
		switch {
		case r.badge != "":
			x = b.badge(x, 0, r.badge, c.Bg, c.NoProject) + 1
		case len(r.bars) > 0:
			bw := min(len(r.bars)*4-1, max(end-x-24, 3))
			b.laneBar(x, 0, bw, r.bars)
			x += bw + 2
		default:
			fg, attr := c.Text, plain
			if r.bold || i == cursor {
				attr = bold
			}
			if !canFocus(r) && !r.bold {
				fg = c.TextDim
			}
			w := min(sw(r.text), max(end-x, 0))
			b.cellA(x, 0, w, r.text, fg, attr)
			x += w + 2
		}
		if r.note != "" && end-x > 6 {
			b.cell(x, 0, end-x, r.note, c.Muted)
		}
	}
}

// glyphTone reads a tone name or, failing that, a state name.
func glyphTone(p pen, name string) vt.Color {
	switch name {
	case "violet", "emerald", "sky", "teal", "amber", "rose", "cyan", "none":
		return p.tone(name)
	case "":
		return p.c().Muted
	}
	return p.state(name)
}

// ledgerView is the show page of one record.
type ledgerView struct {
	w    *world
	ref  wref
	sel  sel
	g    bool
	note note
	// The question before a file is reset: which file, and the optional note.
	asking string
	input  *line
}

func newTreeShow(w *world, t *wTree) *ledgerView {
	return &ledgerView{w: w, ref: wref{kind: "tree", id: t.branch}}
}

func newRepoShow(w *world, r *wRepo) *ledgerView {
	return &ledgerView{w: w, ref: wref{kind: "repo", id: r.name}}
}

func newRecordPage(w *world, r wref) *ledgerView { return &ledgerView{w: w, ref: r} }

func (v *ledgerView) name() string {
	if a := v.action(); a != nil {
		return a.label
	}
	return v.ref.id
}

func (v *ledgerView) action() *wAction {
	if v.ref.kind != "action" {
		return nil
	}
	return actionOf(v.w, v.ref.id)
}

func (v *ledgerView) rows() []lrow {
	switch v.ref.kind {
	case "tree":
		return treeRows(v.w, treeOf(v.w, v.ref.id), true)
	case "repo":
		return repoRows(v.w, repoOf(v.w, v.ref.id))
	case "action":
		if a := v.action(); a != nil {
			return actionRows(v.w, a, 70, true)
		}
	}
	return recordRows(v.w, v.ref)
}

// stops are the indexes of the rows that can be focused.
func (v *ledgerView) stops(rows []lrow) []int {
	var out []int
	for i, r := range rows {
		if canFocus(r) {
			out = append(out, i)
		}
	}
	return out
}

func (v *ledgerView) focused() (lrow, int) {
	rows := v.rows()
	stops := v.stops(rows)
	if len(stops) == 0 {
		return lrow{}, -1
	}
	i := stops[clamp(v.sel.at(), 0, len(stops)-1)]
	return rows[i], i
}

func (v *ledgerView) hints() []proto.Hint {
	if v.asking != "" {
		return hints("type", "a note, if you like", "enter", "reset the file", "esc", "keep the changes")
	}
	h := hints("j/k", "move", "tab", "next section")
	row, _ := v.focused()
	switch {
	case row.act == "reset":
		h = append(h, hints("enter", "reset this file")...)
	case row.act == "next":
		h = append(h, hints("enter", "do it")...)
	case row.act != "":
		h = append(h, hints("enter/space", "toggle")...)
	case row.ref.kind != "":
		h = append(h, hints("enter", "open "+kindWord(row.ref.kind))...)
	}
	if v.ref.kind == "tree" {
		h = append(h, hints("d", "done", "m", "merged", "n", "next action", "b", "bindings")...)
	}
	return append(h, hints("g g/G", "ends")...)
}

func (v *ledgerView) handle(k keymap.Key) (bool, wref) {
	if v.asking != "" {
		switch k.Name {
		case "esc":
			v.asking = ""
		case "enter":
			if t := treeOf(v.w, v.ref.id); t != nil && resetFile(v.w, t, v.asking, strings.TrimSpace(v.input.text())) != nil {
				v.note.say("rose", "Reset "+v.asking+". A copy is kept: History restores it.")
			}
			v.asking = ""
		default:
			v.input.handle(k)
		}
		return true, wref{}
	}
	rows := v.rows()
	stops := v.stops(rows)
	if listKeys(k, &v.sel, len(stops), 10, &v.g) {
		return true, wref{}
	}
	row, at := v.focused()
	t := treeOf(v.w, v.ref.id)
	if v.ref.kind != "tree" {
		t = nil
	}
	switch k.Name {
	case "tab", "backtab":
		v.jumpSection(rows, stops, at, k.Name == "tab")
	case "enter", "space":
		switch {
		case row.act == "reset" && t != nil:
			if k.Name == "enter" {
				v.asking, v.input = row.text, newLine("", 60)
			}
		case row.act != "" && t != nil:
			v.act(t, row.act)
		case row.ref.kind != "" && k.Name == "enter":
			return true, row.ref
		default:
			return k.Name == "enter", wref{}
		}
	case "d":
		if t == nil {
			return false, wref{}
		}
		v.act(t, "done")
	case "m":
		if t == nil {
			return false, wref{}
		}
		v.act(t, "merged")
	case "n":
		if t == nil {
			return false, wref{}
		}
		v.act(t, "next")
	case "b":
		if t == nil {
			return false, wref{}
		}
		return true, wref{kind: "bindings", id: t.branch}
	default:
		return false, wref{}
	}
	return true, wref{}
}

func (v *ledgerView) act(t *wTree, what string) {
	switch what {
	case "done":
		setDone(t, !t.done)
		v.note.say("emerald", "Work "+onOff(t.done, "marked done just now", "is not done any more"))
	case "merged":
		setMerged(v.w, t, !t.merged)
		v.note.say("teal", onOff(t.merged, "Marked merged into "+t.into+" just now", "Not merged any more"))
	case "next":
		v.note.say("cyan", doNext(v.w, t))
	}
}

// jumpSection moves the cursor to the first row of the next or previous section.
func (v *ledgerView) jumpSection(rows []lrow, stops []int, at int, forward bool) {
	if len(stops) == 0 {
		return
	}
	secOf := func(i int) int {
		for ; i > 0 && rows[i].sec == ""; i-- {
		}
		return i
	}
	here := secOf(at)
	cur := clamp(v.sel.at(), 0, len(stops)-1)
	if forward {
		for i := cur + 1; i < len(stops); i++ {
			if secOf(stops[i]) != here {
				v.sel.set(i, len(stops))
				return
			}
		}
		v.sel.set(0, len(stops))
		return
	}
	for i := cur - 1; i >= 0; i-- {
		if s := secOf(stops[i]); s != here {
			for i > 0 && secOf(stops[i-1]) == s {
				i--
			}
			v.sel.set(i, len(stops))
			return
		}
	}
	v.sel.set(len(stops)-1, len(stops))
}

func (v *ledgerView) tick(now time.Time) bool { return v.note.tick(now) }

func (v *ledgerView) draw(p pen) {
	c := p.c()
	head := 3
	switch v.ref.kind {
	case "tree":
		drawTreeHead(p, v.w, treeOf(v.w, v.ref.id))
	case "repo":
		r := repoOf(v.w, v.ref.id)
		x := p.putA(0, 0, "▎", p.tone(projectTone(v.w, r.project)), bold)
		x = p.putA(x+1, 0, r.name, c.Text, bold) + 2
		x = p.badge(x, 0, "⑂ "+r.branch, c.Text, c.SurfaceHi) + 1
		if len(r.releases) > 0 {
			p.badge(x, 0, r.releases[0].tag, c.Bg, c.Teal)
		} else {
			p.badge(x, 0, "NO RELEASE", c.TextDim, c.SurfaceHi)
		}
		p.put(2, 1, r.path+" · "+plural(len(treesOfRepo(v.w, r.name)), "worktree"), c.TextDim)
	case "action":
		a := v.action()
		if a == nil {
			break
		}
		x := p.badge(1, 0, onOff(a.lost, "DESTRUCTIVE ACTION", "ACTION"), onOffColor(a.lost, c.Bg, c.Text), onOffColor(a.lost, c.Rose, c.SurfaceHi)) + 1
		p.putA(x, 0, a.label, c.Text, bold)
		p.cell(2, 1, p.w()-3, a.what, c.TextDim)
	default:
		x := p.badge(1, 0, strings.ToUpper(kindWord(v.ref.kind)), c.Text, c.SurfaceHi) + 1
		p.putA(x, 0, v.ref.id, c.Text, bold)
		p.cellA(2, 1, p.w()-3, "The plain record page: every link is a row, and enter follows it.", c.Muted, italic)
	}
	if p.h() < 9 {
		head = 2
	}
	bottom := p.h()
	if p.h() >= 8 {
		bottom--
		p.noteLine(bottom, &v.note, v.idle())
	}
	_, at := v.focused()
	body := p.sub(0, head, p.w(), bottom-head)
	drawLedger(body, v.rows(), at, ledgerMargin)
	if v.asking != "" {
		v.drawAsk(body)
	}
}

// drawAsk is the confirmation before a file is reset. It names the file and what is
// lost, says that a copy is kept, and takes an optional note for the history.
func (v *ledgerView) drawAsk(p pen) {
	c := p.c()
	t := treeOf(v.w, v.ref.id)
	if t == nil {
		return
	}
	add, del := 0, 0
	for _, f := range t.files {
		if f.path == v.asking {
			add, del = f.add, f.del
		}
	}
	w := clamp(p.w()-6, 20, 78)
	text := []string{
		plural(add+del, "line") + " of uncommitted changes will be lost (+" + itoa(add) + " −" + itoa(del) + ").",
		"A copy is kept at " + keptDir + shortPath(v.asking) + ".1225-2140. History can restore it.",
	}
	var lines []string
	for _, s := range text {
		lines = append(lines, wrap(s, w-4)...)
	}
	h := min(len(lines)+6, p.h())
	box := p.panel(max((p.w()-w)/2, 0), max((p.h()-h)/2, 0), w, h, c.SurfaceHi).inset(2, 1)
	x := box.putA(0, 0, "Reset ", c.Rose, bold)
	x = box.putA(x, 0, v.asking, c.Text, bold)
	box.putA(x, 0, "?", c.Rose, bold)
	for i, l := range lines {
		box.cell(0, 1+i, box.w(), l, c.TextDim)
	}
	y := len(lines) + 2
	ix := box.put(0, y, "Note (optional): ", c.Violet)
	v.input.draw(box.on(c.Surface), ix, y, box.w()-ix, c.Text, true, "why you are throwing it away")
	box.cell(0, y+1, box.w(), "enter resets the file · esc keeps the changes", c.Muted)
}

func (v *ledgerView) idle() string {
	if v.ref.kind == "tree" {
		if t := treeOf(v.w, v.ref.id); t != nil {
			verb, _ := treeNext(t)
			if verb != "" {
				return "Next: " + verb + " (n)"
			}
		}
	}
	return "enter follows a link · esc goes back"
}

func kindWord(kind string) string {
	switch kind {
	case "tree":
		return "worktree"
	case "bindings":
		return "bindings"
	case "action":
		return "history item"
	}
	return kind
}
