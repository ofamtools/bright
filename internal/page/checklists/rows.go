package checklists

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

// row is one item in its tree, with the cells that its text has.
type row struct {
	rec                  domain.Record
	under, root          int // the numbers of the rows that hold it, both counted from 1; under is 0 at a root
	chain, depth, nested int
	kind, state          string
	final, blank, over   bool // over: it and all below it are final
	indent, markerW      int
	textW, editW         int
	pill, badge          string
}

func isHead(r row) bool { return r.kind == "h1" || r.kind == "h2" }

// look is how the items of one list are drawn: its states, and what the settings say.
type look struct {
	states                                      []string
	outline, folding, keep, wrap, roots         bool
	width, foldW, maxLines, doneFrom, doneTrees int
	pills                                       refpill.Set
}

func setting(s page.Snapshot, id string) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: id})
	return strings.TrimSpace(rec.StringProp("value"))
}

func (p *Page) lookOf(active domain.Record, s page.Snapshot) look {
	most, err := strconv.Atoi(setting(s, "ui.tasks_expand_max_lines"))
	if err != nil {
		most = 8
	}
	w, _ := p.items.Size()
	return look{
		states: ParseStates(active), keep: s.Flag("ui.checklists_keep_spacers", true), wrap: s.Flag("ui.tasks_wrap", true),
		outline:  strings.EqualFold(cmp.Or(setting(s, "ui.checklists_tree_layout"), setting(s, "ui.tasks_tree_layout")), "outline"),
		folding:  s.Flag("ui.checklists_tree_folding", true) && p.search(s) == "",
		roots:    s.Flag("ui.checklists_root_spacing", true),
		maxLines: max(0, most), width: w, pills: refpill.For(s),
	}
}

func parentID(rec domain.Record) string { return strings.TrimSpace(rec.StringProp("parentId")) }

func isBlank(it domain.Record) bool {
	return strings.TrimSpace(it.StringProp("title")) == "" && strings.TrimSpace(it.StringProp("body")) == ""
}

// treeOf finds the place of each item in its tree. base is in depth-first order. With doneLast the trees that
// are finished as a whole come last, and l says from which row on.
func treeOf(l *look, base []domain.Record, doneLast bool) []row {
	rows, at := make([]row, len(base)), make(map[string]int, len(base))
	for i, rec := range base {
		r := row{rec: rec, root: i + 1, state: EffectiveState(rec, l.states), blank: isBlank(rec)}
		r.final = IsFinalState(r.state, l.states)
		r.over = r.final && !r.blank
		if up, ok := at[parentID(rec)]; ok && parentID(rec) != "" {
			r.under, r.root, r.chain = up+1, rows[up].root, rows[up].chain+1
			r.depth = min(7, r.chain)
		} else if parentID(rec) != "" { // the row above it is not here
			r.depth = max(0, min(7, rec.IntProp("level")-1))
		}
		rows[i], at[rec.ID] = r, i
	}
	for _, r := range slices.Backward(rows) {
		if r.under > 0 {
			up := &rows[r.under-1]
			up.nested, up.over = up.nested+rows[at[r.rec.ID]].nested+1, up.over && rows[at[r.rec.ID]].over
		}
	}
	if !doneLast {
		return rows
	}
	order, done := []int{}, []int{}
	for i, r := range rows {
		if !rows[r.root-1].over {
			order = append(order, i)
			continue
		}
		if done = append(done, i); r.root == i+1 {
			l.doneTrees++
		}
	}
	if len(order) > 0 && len(done) > 0 {
		l.doneFrom = len(order)
	}
	moved, out := make([]int, len(rows)+1), make([]row, len(rows))
	for to, from := range append(order, done...) {
		moved[from+1], out[to] = to+1, rows[from]
	}
	for i := range out {
		out[i].under, out[i].root = moved[out[i].under], moved[out[i].root]
	}
	return out
}

// place says what stands beside the text of a row, and which cells that leaves for the text.
func place(l look, r *row, folded bool) {
	most := max(0, l.width-26)
	r.kind, r.markerW, r.indent = "item", 2, min(r.depth*3, most)
	if l.outline {
		r.indent = min(max(0, r.depth-1), most)
		switch {
		case r.depth == 0:
			r.kind, r.indent = "h1", 0
		case r.depth == 1 && r.nested > 0:
			r.kind, r.markerW, r.indent = "h2", 3, 0
		}
	}
	from, end := 1+render.StarGutterWidth+r.indent+l.foldW+r.markerW, l.width-1
	r.editW = max(1, end-from)
	beside := func(text string) string {
		w := runewidth.StringWidth(text)
		if end-w-1 <= from+6 {
			return ""
		}
		end -= w + 1
		return text
	}
	if !(l.keep && r.blank) && (HasCustomStates(l.states) || !r.final && !strings.EqualFold(r.state, "open")) {
		r.pill = beside("[" + r.state + "]")
	}
	if folded && l.folding && r.nested > 0 {
		r.badge = beside(fmt.Sprintf("(+%d)", r.nested))
	}
	r.textW = max(1, end-from)
}

// textOf is what a row says, line by line: all of it while the row is active, else its title. cut is a title
// that has one line, and more that the last line only counts what is left out.
func textOf(l look, r row, active bool) (lines []string, cut, more bool) {
	title, body := strings.TrimSpace(r.rec.StringProp("title")), strings.TrimSpace(r.rec.StringProp("body"))
	switch {
	case l.keep && r.blank:
		return []string{""}, false, false
	case active:
		full := cmp.Or(strings.TrimSpace(r.rec.TaskBody()), title, "(empty item)")
		if ownTitle(title, body) {
			full = title + "\n" + body
		}
		lines, _, _ = render.WrapCells(l.pills.Show(full), 0, r.textW)
		if lines = refpill.Carry(lines); l.maxLines > 1 && len(lines) > l.maxLines {
			rest := fmt.Sprintf("… (+%d more lines)", len(lines)-l.maxLines+1)
			return append(slices.Clone(lines[:l.maxLines-1]), rest), false, true
		} else if l.maxLines == 1 {
			lines = lines[:1]
		}
		return lines, false, false
	}
	title = l.pills.Show(cmp.Or(title, "(empty item)"))
	if body != "" || !l.wrap {
		return []string{title}, true, false
	}
	if !strings.ContainsRune(title, '\n') && len(title) <= r.textW {
		return []string{title}, false, false
	}
	lines, _, _ = render.WrapCells(title, 0, r.textW)
	return refpill.Carry(lines), false, false
}

// ownTitle is true for a title that is not just the beginning of the body.
func ownTitle(title, body string) bool {
	if title == "" || body == "" || title == body || title == domain.CompactTaskTitle(body) {
		return false
	}
	begin := strings.TrimSuffix(title, "…")
	return begin == "" || !strings.HasPrefix(body, begin)
}

// tree is the active list as it is now, with each item in its place.
func (p *Page) tree(s page.Snapshot) (look, []row) {
	active, _ := p.activeList(p.visibleLists(s))
	l := p.lookOf(active, s)
	rows := treeOf(&l, p.baseItemsFor(active, s), s.Flag("ui.checklists_done_bottom", true))
	if l.folding && slices.ContainsFunc(rows, func(r row) bool { return r.under > 0 }) {
		l.foldW = 2
	}
	for i := range rows {
		place(l, &rows[i], p.isCollapsed(rows[i].rec.ID))
	}
	return l, rows
}

// readItems is what the items panel shows.
func (p *Page) readItems(s page.Snapshot) declarative.Reading {
	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	onItems := hasList && !p.isListsFocused(lists)
	l, rows := p.tree(s)
	p.texts = make([]declarative.Painter, len(rows))
	out := declarative.Reading{Away: !onItems || p.editing == editListStates || p.modal && p.editing == editListTitle, Lines: make([]declarative.Line, len(rows))}
	if s.Flag("ui.checklists_sticky_ancestors", true) && p.editing != editListStates {
		out.Pins = 3
	}
	var caret *int
	for i, r := range rows {
		p.texts[i] = func(at declarative.Place) { p.drawText(at, l, r) }
		line := declarative.Line{Key: r.rec.ID, Under: r.under, Pinned: !l.folding, Record: r.rec, Values: func() []value.Field { return p.itemValues(l, r, s) }}
		if p.editing == editItemText && p.editID == r.rec.ID {
			lines, at, _ := render.WrapCells(p.editBuf.String(), p.editBuf.Cursor(), r.editW)
			line.Height, caret = len(lines), &at
		} else {
			lines, _, _ := textOf(l, r, false)
			line.Height, line.Active = len(lines), func() int { lines, _, _ := textOf(l, r, true); return len(lines) }
		}
		switch {
		case i > 0 && i == l.doneFrom:
			line.Above = 3
		case r.kind == "h2" || r.depth == 0 && l.roots:
			line.Above = 1
		}
		if isHead(r) {
			line.Below = 1
		}
		out.Lines[i] = line
	}
	if p.editing == editItemText {
		for i := range out.Lines {
			out.Lines[i].Caret = cmp.Or(caret, new(int))
		}
	}
	out.Values = func() []value.Field {
		done, total := p.progressFor(active, s)
		words, tone := fmt.Sprintf("%d/%d %s", done, total, l.states[len(l.states)-1]), "cyan"
		if total == 0 {
			words, tone = "0 items", "muted"
		} else if done == total {
			tone = "emerald"
		}
		if l.width <= runewidth.StringWidth(words)+4 {
			words = ""
		}
		var barWords []declarative.Word
		if s.Flag(domain.SlantedProgressBarsSetting, true) && total > 0 && words != "" && l.width >= runewidth.StringWidth(words)+progressMeterCols+16 {
			barWords = slantedProgressBar(done, total, tone)
		}
		return []value.Field{
			declarative.Flag("hasList", hasList), declarative.Flag("here", onItems), declarative.Flag("statesEditing", p.editing == editListStates),
			declarative.Flag("hasProgressBar", len(barWords) > 0), declarative.Words("progressBar", barWords...),
			declarative.Text("title", ChecklistTitle(active)), declarative.Toned("progress", words, tone), pipeline(l.states, l.width-2),
		}
	}
	return out
}

const progressMeterCols = 8

func slantedProgressBar(done, total int, tone string) []declarative.Word {
	if total <= 0 {
		return nil
	}
	share := done * 100 / total
	filled := min(max(share, 0), 100) * progressMeterCols / 100
	if done > 0 && filled == 0 {
		filled = 1
	}
	if done >= total {
		filled = progressMeterCols
	}
	var out []declarative.Word
	if filled > 0 {
		out = append(out, declarative.Word{Text: strings.Repeat("▰", filled), Tone: tone})
	}
	if rem := progressMeterCols - filled; rem > 0 {
		out = append(out, declarative.Word{Text: strings.Repeat("▱", rem), Tone: "muted"})
	}
	return out
}

// pipeline lists the states in w cells, with the key that changes them when there is room.
func pipeline(states []string, w int) value.Field {
	out, used := []declarative.Word{{Text: "States: ", Tone: "muted", Cut: true}}, 8
	for i, st := range states {
		if used >= w-2 {
			break
		}
		if i > 0 {
			out, used = append(out, declarative.Word{Text: " → ", Tone: "border", Cut: true}), used+3
		}
		name := StateGlyph(st, states) + " " + st
		out, used = append(out, declarative.Word{Text: name, Tone: StateColorName(st, states)}), used+runewidth.StringWidth(name)
	}
	if used+10 < w {
		out = append(out, declarative.Word{Text: "  "}, declarative.Word{Text: "(S edit)", Tone: "muted", Weight: "italic"})
	}
	return declarative.Words("states", out...)
}

func (p *Page) itemValues(l look, r row, s page.Snapshot) []value.Field {
	tone, first := StateColorName(r.state, l.states), !r.final && StateIndex(r.state, l.states) == 0
	bar, barTone := "▎", tone
	switch {
	case r.final:
		bar, barTone = "▏", "muted"
	case tone == "rose":
		bar = "┃"
	case first:
		bar, barTone = "▏", "slate"
	}
	marker, markerTone := StateGlyph(r.state, l.states), tone
	switch r.kind {
	case "h1":
		marker, markerTone = "#", "accent"
	case "h2":
		marker, markerTone = "##", "cyan"
	}
	if r.final && isHead(r) {
		markerTone = "muted"
	}
	editing := p.editing == editItemText && p.editID == r.rec.ID
	final := l.states[len(l.states)-1]
	done := fmt.Sprintf("%s (%d)", strings.ToUpper(string([]rune(final)[:1]))+string([]rune(final)[1:]), l.doneTrees)
	if editing {
		r.pill, r.badge = "", ""
	}
	return []value.Field{
		declarative.Flag("starred", r.rec.BoolProp("starred") || s.Starred(r.rec)), declarative.Flag("blank", l.keep && r.blank && !editing),
		declarative.Flag("final", r.final), declarative.Flag("fresh", first), declarative.Flag("head", isHead(r)), declarative.Text("kind", r.kind), declarative.Text("tone", tone),
		declarative.Flag("kids", r.nested > 0), declarative.Flag("folding", l.folding),
		declarative.Flag("gutter", s.Flag("ui.checklists_gutter_styling", true)), declarative.Flag("strike", s.Flag("ui.tasks_done_strikethrough", true)),
		declarative.Flag("plain", !editing && s.Flag("ui.tasks_focus_plain_title", true)),
		{Name: "indent", Value: value.IntOf(r.indent)}, {Name: "foldW", Value: value.IntOf(l.foldW)}, {Name: "markerW", Value: value.IntOf(r.markerW)},
		declarative.Toned("bar", bar, barTone), declarative.Toned("more", "▏", barTone), declarative.Toned("marker", marker, markerTone),
		declarative.Text("name", cmp.Or(strings.TrimSpace(r.rec.StringProp("title")), "(empty item)")), declarative.Flag("roomy", r.editW > 10),
		declarative.Text("badge", r.badge), declarative.Toned("pill", r.pill, tone),
		declarative.Text("done", done), declarative.Flag("divides", l.width-2 >= runewidth.StringWidth(done)+7),
	}
}

// readLists is what the sidebar shows.
func (p *Page) readLists(s page.Snapshot) declarative.Reading {
	lists := p.visibleLists(s)
	active, _ := p.activeList(lists)
	here := p.isListsFocused(lists)
	out := declarative.Reading{Away: !here || p.editing == editListStates, Lines: make([]declarative.Line, len(lists)), Values: func() []value.Field {
		return []value.Field{declarative.Flag("here", here), declarative.Text("head", fmt.Sprintf("LISTS (%d)", len(lists)))}
	}}
	for i, cl := range lists {
		out.Lines[i] = declarative.Line{Key: cl.ID, Record: cl, Values: func() []value.Field {
			return []value.Field{
				declarative.Flag("chosen", cl.ID == active.ID), declarative.Flag("starred", cl.BoolProp("starred") || s.Starred(cl)),
				declarative.Flag("unnamed", IsChecklistUnnamed(cl)), declarative.Flag("editing", p.editing == editListTitle && p.editID == cl.ID), p.meta(cl, s),
			}
		}}
	}
	return out
}

// meta is how far a list is, and how many states it has when they are its own.
func (p *Page) meta(cl domain.Record, s page.Snapshot) value.Field {
	var words []string
	tone := "violet"
	if done, total := p.progressFor(cl, s); total > 0 {
		words, tone = append(words, fmt.Sprintf("%d/%d", done, total)), "cyan"
		if done == total {
			tone = "emerald"
		}
	}
	if states := ParseStates(cl); HasCustomStates(states) {
		words = append(words, fmt.Sprintf("%ds", len(states)))
	}
	text := strings.Join(words, " · ")
	if w, _ := p.lists.Size(); w-1-runewidth.StringWidth(text)-1 <= 5+6 {
		text = ""
	}
	return declarative.Toned("meta", text, tone)
}

func (p *Page) readFrame(s page.Snapshot) declarative.Reading {
	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	return declarative.Reading{Values: func() []value.Field {
		w, _ := p.frame.Size()
		out := []value.Field{
			declarative.Flag("split", w >= 64 && s.Flag("ui.checklists_split", true)), declarative.Flag("onLists", p.isListsFocused(lists)),
			declarative.Flag("editing", p.editing != editNone), declarative.Flag("titleEditing", p.editing == editListTitle),
		}
		if hasList {
			out = append(out, declarative.Text("title", ChecklistTitle(active)))
		}
		return out
	}}
}
