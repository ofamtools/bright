package fable

import (
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

// One filter for every list. Two steps: pick what to filter by, then a checklist of the
// values that are really there, with counts. Everything starts checked and checked
// always means "show". The picker remembers what was turned off, so a value that
// appears later is shown. A list gives it, for every row, one value per property.

type savedView struct {
	name   string
	hidden map[string]map[string]bool
}

type valueCount struct {
	value string
	n     int
}

type filterPick struct {
	names   []string // what a list can be filtered by
	hidden  map[string]map[string]bool
	open    bool
	inVals  bool // the second step: the values
	fsel    sel
	vsel    sel
	find    *line
	finding bool
	views   []savedView
	said    string
}

func newFilterPick(names ...string) *filterPick {
	return &filterPick{names: names, hidden: map[string]map[string]bool{}, find: newLine("", 24)}
}

func (f *filterPick) isOpen() bool { return f.open }

func (f *filterPick) start() {
	f.open, f.inVals, f.finding, f.said = true, false, false, ""
	f.find.clear()
}

// showAll checks everything again.
func (f *filterPick) showAll() { f.hidden = map[string]map[string]bool{} }

func (f *filterPick) narrowed() bool {
	for _, h := range f.hidden {
		if len(h) > 0 {
			return true
		}
	}
	return false
}

// shows is whether a row with these values, one per property, is checked in all of them.
func (f *filterPick) shows(vals []string) bool {
	for i, name := range f.names {
		if i < len(vals) && f.hidden[name][vals[i]] {
			return false
		}
	}
	return true
}

// values are the values property i really has in rows, most frequent first; rows
// without a value come last, on a line of their own.
func (f *filterPick) values(rows [][]string, i int) []valueCount {
	count := map[string]int{}
	var order []string
	for _, r := range rows {
		if i >= len(r) {
			continue
		}
		if count[r[i]] == 0 {
			order = append(order, r[i])
		}
		count[r[i]]++
	}
	out := make([]valueCount, 0, len(order))
	for _, v := range order {
		if matches(f.find.text(), f.word(i, v)) || !f.inVals {
			out = append(out, valueCount{v, count[v]})
		}
	}
	slices.SortStableFunc(out, func(a, b valueCount) int {
		if (a.value == "") != (b.value == "") {
			if a.value == "" {
				return 1
			}
			return -1
		}
		return b.n - a.n
	})
	return out
}

// word is how a value reads; a row without one is "No project", "No worktree".
func (f *filterPick) word(i int, value string) string {
	if value == "" {
		return "No " + strings.ToLower(f.names[i])
	}
	return value
}

// hiddenLine says what is switched off, so nothing goes missing unnoticed.
func (f *filterPick) hiddenLine(rows [][]string) string {
	var parts []string
	for i, name := range f.names {
		for _, vc := range f.valuesAll(rows, i) {
			if f.hidden[name][vc.value] {
				parts = append(parts, f.word(i, vc.value)+" "+itoa(vc.n))
			}
		}
	}
	return strings.Join(parts, " · ")
}

func (f *filterPick) valuesAll(rows [][]string, i int) []valueCount {
	was := f.inVals
	f.inVals = false
	out := f.values(rows, i)
	f.inVals = was
	return out
}

func (f *filterPick) hints() []proto.Hint {
	switch {
	case f.finding:
		return hints("type", "find a value", "enter", "keep", "esc", "clear")
	case f.inVals:
		return hints("j/k", "move", "space", "on or off", "o", "only this one", "a", "all or none", "/", "find", "s", "save as a view", "h", "what by", "esc", "done")
	}
	return hints("j/k", "move", "enter/l", "its values", "a", "show all", "s", "save as a view", "esc", "done")
}

func (f *filterPick) set(name, value string, hide bool) {
	if f.hidden[name] == nil {
		f.hidden[name] = map[string]bool{}
	}
	if hide {
		f.hidden[name][value] = true
	} else {
		delete(f.hidden[name], value)
	}
}

// handle takes a key while the picker is open; the list changes as it does.
func (f *filterPick) handle(k keymap.Key, rows [][]string) bool {
	if f.finding {
		switch k.Name {
		case "esc":
			f.find.clear()
			f.finding = false
		case "enter":
			f.finding = false
		default:
			f.find.handle(k)
			f.vsel.set(0, 1)
		}
		return true
	}
	f.said = ""
	if !f.inVals {
		n := len(f.names) + len(f.views)
		at := clamp(f.fsel.at(), 0, n-1)
		switch k.Name {
		case "j", "down":
			f.fsel.move(1, n)
		case "k", "up":
			f.fsel.move(-1, n)
		case "enter", "l", "right", "space":
			if at >= len(f.names) {
				v := f.views[at-len(f.names)]
				f.hidden = map[string]map[string]bool{}
				for name, h := range v.hidden {
					f.hidden[name] = maps.Clone(h)
				}
				f.said = "Using the view: " + v.name
				break
			}
			f.inVals = true
			f.vsel.set(0, 1)
		case "a":
			f.showAll()
		case "s":
			f.save(rows)
		case "esc", "f":
			f.open = false
		default:
			return false
		}
		return true
	}
	i := clamp(f.fsel.at(), 0, len(f.names)-1)
	name := f.names[i]
	vals := f.values(rows, i)
	at := clamp(f.vsel.at(), 0, len(vals)-1)
	switch k.Name {
	case "j", "down":
		f.vsel.move(1, len(vals))
	case "k", "up":
		f.vsel.move(-1, len(vals))
	case "space", "enter":
		if len(vals) > 0 {
			f.set(name, vals[at].value, !f.hidden[name][vals[at].value])
		}
	case "o":
		for _, vc := range f.valuesAll(rows, i) {
			f.set(name, vc.value, len(vals) > 0 && vc.value != vals[at].value)
		}
	case "a":
		all := f.valuesAll(rows, i)
		hide := len(f.hidden[name]) == 0
		for _, vc := range all {
			f.set(name, vc.value, hide)
		}
	case "/":
		f.finding = true
	case "s":
		f.save(rows)
	case "h", "left", "esc":
		f.inVals = false
		f.find.clear()
	default:
		return false
	}
	return true
}

// toggleOnly shows only the value keep of a property, or everything of it again.
func (f *filterPick) toggleOnly(name string, all []string, keep string) bool {
	if len(f.hidden[name]) > 0 {
		delete(f.hidden, name)
		return false
	}
	for _, v := range all {
		f.set(name, v, v != keep)
	}
	return true
}

// save keeps what is hidden now as a view, named after it.
func (f *filterPick) save(rows [][]string) {
	if !f.narrowed() {
		f.said = "Nothing is hidden: there is no view to save"
		return
	}
	var parts []string
	for i, name := range f.names {
		all := f.valuesAll(rows, i)
		var off, on []string
		for _, vc := range all {
			if f.hidden[name][vc.value] {
				off = append(off, f.word(i, vc.value))
			} else {
				on = append(on, f.word(i, vc.value))
			}
		}
		switch {
		case len(off) == 0:
		case len(on) == 1:
			parts = append(parts, "Only "+on[0])
		case len(off) <= 2:
			parts = append(parts, "Without "+strings.Join(off, ", "))
		default:
			parts = append(parts, name+": "+itoa(len(on))+" of "+itoa(len(all)))
		}
	}
	view := savedView{name: strings.Join(parts, " · "), hidden: map[string]map[string]bool{}}
	for name, h := range f.hidden {
		view.hidden[name] = maps.Clone(h)
	}
	for _, v := range f.views {
		if v.name == view.name {
			f.said = "Already saved: " + view.name
			return
		}
	}
	f.views = append(f.views, view)
	f.said = "Saved as a view: " + view.name
}

// drawLine draws the line above a list that says what is hidden. It reports whether
// there was anything to say.
func (f *filterPick) drawLine(p pen, y int, rows [][]string) bool {
	line := f.hiddenLine(rows)
	if line == "" {
		return false
	}
	c := p.c()
	x := p.putA(2, y, "hidden: ", c.Amber, bold)
	keys := "f change  F show all"
	room := p.w() - x - 1
	if room > sw(keys)+12 {
		p.right(x, y, room, keys, c.Muted)
		room -= sw(keys) + 2
	}
	p.cell(x, y, room, line, c.Text)
	return true
}

// width is how much of a page w cells wide the open picker covers.
func (f *filterPick) width(w int) int {
	if w < 60 {
		return w
	}
	return clamp(w*46/100, 50, 72)
}

// draw paints the open picker over the right part of p.
func (f *filterPick) draw(p pen, rows [][]string) {
	c := p.c()
	pw := f.width(p.w())
	d := p.panel(p.w()-pw, 0, pw, p.h(), c.Surface)
	if pw < p.w() {
		d.vrule(0, 0, d.h(), c.Border)
	}
	in := d.sub(2, 0, d.w()-3, d.h())
	leftW := clamp(in.w()*36/100, 12, 22)
	left, right := in.sub(0, 0, leftW, in.h()), in.sub(leftW+2, 0, in.w()-leftW-2, in.h())

	left.label(0, 0, "FILTER BY")
	fat := clamp(f.fsel.at(), 0, len(f.names)+len(f.views)-1)
	y := 1
	for i, name := range f.names {
		b := left.row(y, i == fat && !f.inVals, vt.ColorDefault)
		if i == fat && f.inVals {
			b = left.band(y, c.SurfaceHi)
		}
		fg, attr := c.TextDim, plain
		if i == fat {
			fg, attr = c.Text, bold
		}
		b.cellA(2, 0, b.w()-2, name, fg, attr)
		if n := len(f.hidden[name]); n > 0 && b.w() > sw(name)+8 {
			b.right(0, 0, b.w(), itoa(n)+" off", c.Amber)
		}
		y++
	}
	if len(f.views) > 0 && y+2 < left.h() {
		left.label(0, y+1, "SAVED VIEWS")
		y += 2
		for i, v := range f.views {
			b := left.row(y, len(f.names)+i == fat && !f.inVals, vt.ColorDefault)
			b.cell(2, 0, b.w()-2, v.name, c.TextDim)
			y++
		}
	}

	if fat >= len(f.names) {
		right.label(0, 0, "VIEW")
		for i, l := range wrap(f.views[fat-len(f.names)].name+". enter uses it on this list.", right.w()) {
			right.cell(0, 1+i, right.w(), l, c.TextDim)
		}
		f.drawFoot(in)
		return
	}
	name := f.names[fat]
	x := right.label(0, 0, strings.ToUpper(name))
	if f.finding || !f.find.empty() {
		x = right.put(x+2, 0, "/ ", c.Amber)
		f.find.draw(right, x, 0, right.w()-x, c.Text, f.finding, "find")
	} else if n := len(f.hidden[name]); n > 0 {
		right.put(x+2, 0, itoa(n)+" hidden", c.Amber)
	}
	vals := f.values(rows, fat)
	vat := clamp(f.vsel.at(), 0, len(vals)-1)
	list := right.sub(0, 1, right.w(), right.h()-3)
	from, to := 0, min(len(vals), list.h())
	if f.inVals {
		from, to = f.vsel.window(len(vals), list.h())
	}
	if len(vals) == 0 {
		list.cellA(2, 0, list.w()-2, "no value matches", c.Muted, italic)
	}
	for i := from; i < to; i++ {
		vc := vals[i]
		b := list.row(i-from, f.inVals && i == vat, vt.ColorDefault)
		on := !f.hidden[name][vc.value]
		box, fg := "[x]", c.Text
		if !on {
			box, fg = "[ ]", c.Muted
		}
		b.put(2, 0, box, onOffColor(on, c.Emerald, c.Muted))
		num := itoa(vc.n)
		b.right(0, 0, b.w()-1, num, c.TextDim)
		attr := plain
		if vc.value == "" {
			attr = italic
		}
		b.cellA(6, 0, b.w()-8-sw(num), f.word(fat, vc.value), fg, attr)
	}
	f.drawFoot(in)
}

func (f *filterPick) drawFoot(p pen) {
	if p.h() < 6 {
		return
	}
	text := "Checked means shown. The list changes as you pick."
	tone := p.c().Muted
	if f.said != "" {
		text, tone = f.said, p.c().Text
	}
	p.cell(0, p.h()-1, p.w(), text, tone)
}

func onOffColor(on bool, yes, no vt.Color) vt.Color {
	if on {
		return yes
	}
	return no
}
