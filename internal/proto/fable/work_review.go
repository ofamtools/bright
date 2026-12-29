package fable

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

var reviewFilters = []struct{ label, state string }{
	{"All", ""}, {"Unseen", "unseen"}, {"To test", "totest"}, {"Works", "works"}, {"Broken", "broken"},
}

// reviewLine is a row of the review list: a group heading or an entry.
type reviewLine struct {
	head  string
	sub   string
	entry *wReview
}

// reviewView is the Code review page: the list of entries, and one entry open with its
// steps beside a sandbox.
type reviewView struct {
	w       *world
	sel     sel
	g       bool
	filter  int
	byFeat  bool
	open    *wReview
	box     *sandbox
	inBox   bool // the sandbox has the keyboard
	stepAt  int
	writing bool // the one-line note of a broken entry
	input   *line
	note    note
}

func newReview(w *world) *reviewView { return &reviewView{w: w, input: newLine("", 70)} }

func (v *reviewView) name() string { return "Code review" }

func (v *reviewView) entries() []*wReview {
	var out []*wReview
	for _, r := range v.w.reviews {
		if st := reviewFilters[v.filter].state; st == "" || st == r.state {
			out = append(out, r)
		}
	}
	group := func(r *wReview) string {
		if v.byFeat {
			return r.feature
		}
		return r.release
	}
	slices.SortStableFunc(out, func(a, b *wReview) int {
		if ga, gb := group(a), group(b); ga != gb {
			if v.byFeat {
				return strings.Compare(ga, gb)
			}
			return strings.Compare(gb, ga)
		}
		return reviewRank(a.state) - reviewRank(b.state)
	})
	return out
}

// lines are the entries with a heading before each group.
func (v *reviewView) lines() []reviewLine {
	var out []reviewLine
	last := "\x00"
	entries := v.entries()
	for _, r := range entries {
		g := r.release
		if v.byFeat {
			g = r.feature
		}
		if g != last {
			last = g
			n, left := 0, 0
			for _, x := range entries {
				if (v.byFeat && x.feature == g) || (!v.byFeat && x.release == g) {
					n++
					if x.state == "unseen" || x.state == "totest" {
						left++
					}
				}
			}
			sub := plural(n, "entry")
			if n != 1 {
				sub = itoa(n) + " entries"
			}
			if left > 0 {
				sub += " · " + itoa(left) + " left to test"
			} else {
				sub += " · all reviewed"
			}
			out = append(out, reviewLine{head: strings.ReplaceAll(g, "/", " › "), sub: sub})
		}
		out = append(out, reviewLine{entry: r})
	}
	return out
}

func (v *reviewView) hints() []proto.Hint {
	switch {
	case v.writing:
		return hints("type", "what is broken", "enter", "save and make a task", "esc", "cancel")
	case v.open != nil && v.inBox:
		return hints("type", "keys go to the sandbox", "R", "reset", "tab", "back to the entry", "esc", "back")
	case v.open != nil:
		h := hints("w", "works", "b", "broken", "u", "to test again", "j/k", "next · previous entry", "o", "open worktree", "R", "reset")
		if !v.box.empty() {
			h = append(hints("enter/tab", "try it in the sandbox"), h...)
		}
		return append(h, hints("esc", "list")...)
	}
	h := hints("j/k", "move", "enter", "open entry", "h/l", "state", "v", onOff(v.byFeat, "group by release", "group by feature"), "w", "works", "g g/G", "ends")
	return h
}

func (v *reviewView) show(r *wReview) {
	v.open, v.box, v.stepAt, v.inBox = r, newSandbox(r.preset), 0, false
	if r.state == "unseen" {
		r.state = "totest"
	}
}

func (v *reviewView) verdict(r *wReview, state string) {
	r.state = state
	if state != "broken" {
		r.note = ""
	}
	v.note.say(reviewTone(state), r.title+": "+reviewWord(state))
}

func (v *reviewView) handle(k keymap.Key) (bool, wref) {
	switch {
	case v.writing:
		v.handleNote(k)
		return true, wref{}
	case v.open != nil && v.inBox:
		v.handleBox(k)
		return true, wref{}
	case v.open != nil:
		return v.handleEntry(k)
	}
	lines := v.lines()
	var stops []int
	for i, l := range lines {
		if l.entry != nil {
			stops = append(stops, i)
		}
	}
	if listKeys(k, &v.sel, len(stops), 10, &v.g) {
		return true, wref{}
	}
	var cur *wReview
	if len(stops) > 0 {
		cur = lines[stops[clamp(v.sel.at(), 0, len(stops)-1)]].entry
	}
	switch k.Name {
	case "h", "left", "backtab":
		v.filter = (v.filter + len(reviewFilters) - 1) % len(reviewFilters)
		v.sel.set(0, 1)
	case "l", "right", "tab":
		v.filter = (v.filter + 1) % len(reviewFilters)
		v.sel.set(0, 1)
	case "v":
		v.byFeat = !v.byFeat
		v.sel.set(0, 1)
	case "enter":
		if cur != nil {
			v.show(cur)
		}
	case "w":
		if cur != nil {
			v.verdict(cur, "works")
		}
	default:
		return false, wref{}
	}
	return true, wref{}
}

func (v *reviewView) handleEntry(k keymap.Key) (bool, wref) {
	r := v.open
	switch k.Name {
	case "esc":
		v.open = nil
		// Keep the cursor on the entry that was open.
		n := 0
		for _, l := range v.lines() {
			if l.entry == r {
				v.sel.set(n, n+1)
			}
			if l.entry != nil {
				n++
			}
		}
	case "enter", "tab":
		if v.box.empty() {
			v.note.say("amber", "Nothing to try by keys here: check the linked record, then w or b")
		} else {
			v.inBox = true
		}
	case "w":
		v.verdict(r, "works")
	case "u":
		v.verdict(r, "totest")
	case "b":
		v.writing = true
		v.input.set(r.note)
	case "R":
		v.box, v.stepAt = newSandbox(r.preset), 0
		v.note.say("cyan", "Sandbox and steps reset")
	case "o":
		return true, wref{kind: "tree", id: r.tree}
	case "j", "down", "k", "up":
		entries := v.entries()
		i := slices.Index(entries, r)
		if i < 0 {
			return true, wref{}
		}
		d := 1
		if k.Name == "k" || k.Name == "up" {
			d = -1
		}
		if i+d >= 0 && i+d < len(entries) {
			v.show(entries[i+d])
		}
	default:
		return false, wref{}
	}
	return true, wref{}
}

// handleBox sends a key to the sandbox and ticks the step it was asked for.
func (v *reviewView) handleBox(k keymap.Key) {
	r := v.open
	switch k.Name {
	case "R":
		v.box, v.stepAt = newSandbox(r.preset), 0
		v.note.say("cyan", "Sandbox and steps reset")
		return
	case "tab", "backtab":
		v.inBox = false
		return
	}
	used := v.box.handle(k)
	if !used && k.Name == "esc" {
		v.inBox = false
		return
	}
	if v.stepAt < len(r.steps) && used && slices.Contains(strings.Split(r.steps[v.stepAt].key, "/"), k.Name) {
		v.stepAt++
		if v.stepAt == len(r.steps) {
			v.inBox = false
			v.note.say("emerald", "Every step is ticked. Did it do what EXPECT says? w works · b broken")
		}
	}
}

func (v *reviewView) handleNote(k keymap.Key) {
	r := v.open
	switch k.Name {
	case "esc":
		v.writing = false
	case "enter":
		v.writing = false
		text := strings.TrimSpace(v.input.text())
		if text == "" {
			v.note.say("amber", "No note, no verdict: say in a line what is broken")
			return
		}
		r.state, r.note, r.fix = "broken", text, "Fix: "+text
		if taskOf(v.w, r.fix) == nil {
			project := ""
			if t := taskOf(v.w, r.task); t != nil {
				project = t.project
			}
			v.w.tasks = append(v.w.tasks, &wTask{title: r.fix, status: "todo", project: project, feature: r.feature})
		}
		v.note.say("rose", "Broken. Task created: "+r.fix)
	default:
		v.input.handle(k)
	}
}

func (v *reviewView) tick(now time.Time) bool { return v.note.tick(now) }

func (v *reviewView) draw(p pen) {
	if v.open != nil {
		v.drawEntry(p)
		return
	}
	c := p.c()
	y := 0
	if p.h() >= 6 {
		counts := make([]int, len(reviewFilters))
		labels := make([]string, len(reviewFilters))
		for i, f := range reviewFilters {
			labels[i] = f.label
			for _, r := range v.w.reviews {
				if f.state == "" || f.state == r.state {
					counts[i]++
				}
			}
		}
		x := p.chips(1, 0, labels, counts, v.filter)
		if by := "grouped by " + onOff(v.byFeat, "feature", "release"); p.w()-x > sw(by)+2 {
			p.right(x, 0, p.w()-x-1, by, c.Muted)
		}
		y = 1
		if p.h() >= 12 {
			y = 2
		}
	}
	cols := fitColumns(3, p.w()-1, []column{
		{id: "title", head: "CHANGE"},
		{id: "group", head: onOff(v.byFeat, "RELEASE", "FEATURE"), w: 34, need: 104},
		{id: "tree", head: "WORKTREE", w: 20, need: 142},
		{id: "steps", head: "STEPS", w: 5, need: 50, right: true},
		{id: "state", head: "STATE", w: 9, need: 40},
	})
	if p.h() >= 9 {
		p.heads(y, cols)
		y++
	}
	bottom := p.h()
	if p.h() >= 8 {
		bottom--
		p.noteLine(bottom, &v.note, "Everything a release adds or changes has an entry here: open one to test it in place.")
	}
	list := p.sub(0, y, p.w(), bottom-y)
	lines := v.lines()
	if len(lines) == 0 {
		list.cellA(3, min(1, list.h()-1), list.w()-4, "No entry in this state. h goes back to the other states.", c.Muted, italic)
		return
	}
	// The cursor counts entries only; find its line and keep it in view.
	cur, n := 0, 0
	for i, l := range lines {
		if l.entry != nil {
			if n == v.sel.at() {
				cur = i
			}
			n++
		}
	}
	top := clamp(cur-list.h()+2, 0, max(len(lines)-list.h(), 0))
	if cur <= 1 {
		top = 0
	}
	for i := top; i < len(lines) && i-top < list.h(); i++ {
		l := lines[i]
		if l.entry == nil {
			x := list.putA(1, i-top, l.head, c.Text, bold)
			list.cell(x+2, i-top, list.w()-x-3, l.sub, c.Muted)
			continue
		}
		v.drawRow(list, i-top, cols, l.entry, i == cur)
	}
}

func (v *reviewView) drawRow(p pen, y int, cols []column, r *wReview, focused bool) {
	c := p.c()
	b := p.row(y, focused, vt.ColorDefault)
	b.putA(3, 0, reviewGlyph(r.state), b.tone(reviewTone(r.state)), bold)
	title := colOf(cols, "title")
	fg, attr := c.TextDim, plain
	if r.state == "unseen" {
		fg, attr = c.Text, bold
	}
	if focused {
		fg = c.Text
	}
	b.cellA(title.x+2, 0, title.w-2, r.title, fg, attr)
	if col := colOf(cols, "group"); col.w > 0 {
		b.cell(col.x, 0, col.w, onOff(v.byFeat, r.release, strings.ReplaceAll(r.feature, "/", " › ")), c.TextDim)
	}
	if col := colOf(cols, "tree"); col.w > 0 {
		b.cell(col.x, 0, col.w, r.tree, c.Muted)
	}
	if col := colOf(cols, "steps"); col.w > 0 {
		steps := itoa(len(r.steps))
		if len(r.steps) == 0 {
			steps = "–"
		}
		b.right(col.x, 0, col.w, steps, c.TextDim)
	}
	if col := colOf(cols, "state"); col.w > 0 {
		b.cell(col.x, 0, col.w, reviewWord(r.state), b.tone(reviewTone(r.state)))
	}
}

// entryRows is the open entry as a ledger; w is the room for wrapped text.
func (v *reviewView) entryRows(w int) ([]lrow, int) {
	r := v.open
	var rows []lrow
	text := func(name, s string) {
		var part []lrow
		for _, l := range wrap(s, max(w, 12)) {
			part = append(part, lrow{text: l, bold: true})
		}
		rows = append(rows, section(name, 0, "", part...)...)
	}
	text("CHANGED", r.changed)
	text("GET THERE", r.route)
	text("LOOK FOR", r.look)
	current := -1
	var steps []lrow
	for i, s := range r.steps {
		row := lrow{glyph: "□", lead: s.key, text: s.text}
		switch {
		case i < v.stepAt:
			row.glyph, row.gtone = "■", "emerald"
		case i == v.stepAt:
			row.glyph, row.gtone, row.mark, row.bold = "▶", "amber", true, true
		}
		steps = append(steps, row)
	}
	if v.stepAt < len(r.steps) {
		current = len(rows) + v.stepAt
	}
	rows = append(rows, section("STEPS "+itoa(min(v.stepAt, len(r.steps)))+"/"+itoa(len(r.steps)), 0, "no keys to press for this change", steps...)...)
	if current < 0 {
		current = len(rows) // every step is ticked: what should have happened
	}
	text("EXPECT", r.expect)
	linked := []lrow{
		{glyph: "◆", gtone: "cyan", text: r.task, note: "task"},
		{glyph: "⑂", gtone: "cyan", text: r.tree, note: "worktree · o opens it"},
		{glyph: "●", gtone: "cyan", text: r.commit, note: "commit"},
		{glyph: "◆", gtone: "teal", text: r.release, note: "release"},
	}
	if r.state == "broken" && r.fix != "" {
		linked = append(linked, lrow{glyph: "✖", gtone: "rose", text: r.fix, note: "task made from your note", bold: true})
	}
	return append(rows, section("LINKED", 0, "", linked...)...), current
}

func (v *reviewView) drawEntry(p pen) {
	c := p.c()
	r := v.open
	x := p.badge(1, 0, reviewGlyph(r.state)+" "+strings.ToUpper(reviewWord(r.state)), c.Bg, p.tone(reviewTone(r.state))) + 1
	x = p.putA(x, 0, r.title, c.Text, bold)
	if p.w()-x > 30 {
		p.right(x, 0, p.w()-x-1, r.release+" · "+strings.ReplaceAll(r.feature, "/", " › "), c.TextDim)
	}
	bottom := p.h()
	if p.h() >= 8 {
		bottom--
		if v.writing {
			b := p.band(bottom, c.SurfaceHi)
			ix := b.putA(1, 0, "✖ What is broken? ", c.Rose, bold)
			v.input.draw(b, ix, 0, b.w()-ix-1, c.Text, true, "one line; it becomes a task")
		} else {
			idle := "enter or tab: the keys go to the sandbox · w works · b broken"
			if v.box.empty() {
				idle = "w works · b broken"
			}
			if v.inBox {
				idle = "Press the key of the step marked ▶. R resets, tab comes back."
			}
			p.noteLine(bottom, &v.note, idle)
		}
	}
	body := p.sub(0, 2, p.w(), bottom-2)
	var detail, box pen
	if body.w() >= 100 {
		bw := clamp(body.w()*42/100, 44, 72)
		detail = body.sub(0, 0, body.w()-bw-1, body.h())
		box = body.panel(body.w()-bw, 0, bw, body.h(), c.Surface)
	} else {
		bh := clamp(body.h()*2/5, 4, 11)
		detail = body.sub(0, 0, body.w(), body.h()-bh)
		box = body.panel(0, body.h()-bh, body.w(), bh, c.Surface)
	}
	rows, current := v.entryRows(detail.w() - ledgerMargin - 4)
	drawLedgerAt(detail, rows, current, !v.inBox && !v.writing)

	bx := box.label(2, 0, "SANDBOX")
	switch {
	case v.inBox:
		box.badge(bx+2, 0, "KEYS GO HERE", c.Bg, box.focus())
	case !v.box.empty():
		box.cell(bx+2, 0, box.w()-bx-3, "a small Tasks page · enter or tab to use it", c.Muted)
	}
	if box.w() > 44 && !v.box.empty() {
		box.right(0, 0, box.w()-1, "R reset", c.Amber)
	}
	v.box.draw(box.sub(1, 1, box.w()-2, box.h()-1), v.w, v.inBox)
}

// drawLedgerAt draws rows scrolled so that row keep stays in view; it is the focused
// row when focused is set.
func drawLedgerAt(p pen, rows []lrow, keep int, focused bool) {
	gaps := 0
	for i, r := range rows {
		if r.sec != "" && i > 0 {
			gaps++
		}
	}
	cursor := func(at int) int {
		if focused {
			return at
		}
		return -1
	}
	if len(rows)+gaps <= p.h() {
		drawLedger(p, rows, cursor(keep), ledgerMargin)
		return
	}
	// Too tall: drop the blank lines and start as late as the kept row allows.
	top := clamp(keep-p.h()/2, 0, max(len(rows)-p.h(), 0))
	for top > 0 && rows[top].sec == "" {
		top--
	}
	drawLedgerTight(p, rows[top:], cursor(keep-top), ledgerMargin)
}
