package view

import (
	"cmp"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/sectionhead"
)

// build collects what a Bind makes. Rows before the first section are the head, which
// stays put; rows after it that are in no section get a section without a title.
type build struct {
	head, rows []row
	sections   []header
	dots       []domain.DotSpec
	hasDots    bool
	cur, loose int // the open section and the open untitled one, or -1
}

// header is the title line of a section. One without text has no title and no rule.
type header struct {
	text, color string
	files       bool // it lists changed files, so the names of the columns are below it
}

// place is the section that the next row goes in, or -1 for the head.
func place(out *build) int {
	switch {
	case out.cur >= 0:
		return out.cur
	case len(out.sections) == 0:
		return -1
	case out.loose < 0:
		out.loose = len(out.sections)
		out.sections = append(out.sections, header{})
	}
	return out.loose
}

func put(out *build, n node, b *binder, it item) {
	sec := place(out)
	b.setRow(sec, len(out.rows))
	r := n.row(b, it, sec)
	if sec < 0 {
		out.head = append(out.head, r)
	} else {
		out.rows = append(out.rows, r)
	}
}

// emit adds the rows of this node, and of the nodes inside it, for one item.
func (n node) emit(b *binder, it item, out *build) {
	if !n.repeats && !b.holds(n.when, it) {
		return
	}
	switch n.show {
	case "use":
		if used, ok := b.enter(n.use, n.path); ok {
			used.emit(b, it, out)
			b.leave()
		}
	case "stack":
		for _, sub := range n.items(b, it) {
			for _, p := range n.parts {
				p.emit(b, sub, out)
			}
		}
	case "section":
		n.section(b, it, out)
	case "count", "spots":
		put(out, n, b, it)
	case "dots":
		if n.repeats {
			out.hasDots = true
			for _, sub := range n.items(b, it) {
				out.dots = append(out.dots, b.dotSpec(sub))
			}
		}
		put(out, n, b, it)
	default:
		for _, sub := range n.items(b, it) {
			put(out, n, b, sub)
		}
	}
}

// groups is what the node repeats for: the item itself, or what its `each` lists. With
// `each`, the node's `when` is asked of every item it lists, and keeps those it holds for.
func (n node) groups(b *binder, it item) []group {
	if !n.repeats {
		return []group{{items: []item{it}}}
	}
	groups := b.each(n.of, n.query, n.path, it)
	for i, g := range groups {
		kept := g.items[:0:0]
		for _, sub := range g.items {
			if b.holds(n.when, sub) {
				kept = append(kept, sub)
			}
		}
		groups[i].items = kept
		groups[i].vars["count"] = strconv.Itoa(len(kept))
	}
	return groups
}

func (n node) items(b *binder, it item) []item {
	var out []item
	for _, g := range n.groups(b, it) {
		out = append(out, g.items...)
	}
	return out
}

// section adds a titled group of rows: one group, or with `each` one per group it lists
// (linked records come grouped by noun). A group without rows is left out.
func (n node) section(b *binder, it item, out *build) {
	for _, g := range n.groups(b, it) {
		idx, at := len(out.sections), len(out.rows)
		out.sections = append(out.sections, header{})
		out.cur, out.loose = idx, -1
		for _, sub := range g.items {
			for _, p := range n.parts {
				p.emit(b, sub, out)
			}
		}
		out.cur = -1
		if len(out.rows) == at {
			out.sections = out.sections[:idx]
			continue
		}
		titled := item{rec: it.rec, vars: map[string]string{"count": strconv.Itoa(len(out.rows) - at)}}
		for name, v := range g.vars {
			titled.vars[name] = v
		}
		text := n.label(b, titled)
		out.sections[idx] = header{text: text, color: b.colour(n.color, "blue", text, titled), files: out.rows[at].isFile()}
	}
}

// label is what the node says: its text with every {path} filled in, or its value.
func (n node) label(b *binder, it item) string {
	text := b.first(n.value, it)
	if n.text != "" {
		text = b.fill(n.text, it)
	}
	if n.upper {
		text = strings.ToUpper(text)
	}
	return text
}

// prop is the property that a spot made from this node stands for, if it shows one.
func (n node) prop() string {
	if len(n.value) > 0 && !strings.ContainsAny(n.value[0], "@.'") {
		return n.value[0]
	}
	for _, p := range n.parts {
		if name := p.prop(); name != "" {
			return name
		}
	}
	return ""
}

// enter is what enter does on a spot made from this node, if the layout says.
func (n node) enter(b *binder, it item) action {
	if a, ok := n.on["enter"]; ok {
		return b.act(a, it)
	}
	for _, p := range n.parts {
		if a := p.enter(b, it); a.id != "" {
			return a
		}
	}
	return action{}
}

func (n node) attrs() vt.Attr {
	var a vt.Attr
	if n.bold || n.show == "glyph" {
		a |= vt.AttrBold
	}
	if n.dim {
		a |= vt.AttrDim
	}
	if n.italic {
		a |= vt.AttrItalic
	}
	return a
}

// row makes one row of a stack or a section for one item.
func (n node) row(b *binder, it item, sec int) row {
	kind, text, shown, color := "line", "", "", ""
	var cells []cell
	var sectionHdr *sectionhead.Header
	switch n.show {
	case "markdown":
		kind, text = n.show, n.label(b, it)
		shown = b.withPills(text)
		color = b.colour(n.color, "", text, it)
	case "rule", "dots":
		kind = n.show
	case showsFile:
		kind, text = n.show, b.path("@path", it)
	case showsSectionHeader:
		hdr := n.sectionHeader(b, it)
		kind, sectionHdr = n.show, &hdr
	default:
		cells = n.cells(b, it, 0, 1)
	}
	return row{
		name: n.name, tight: n.tight, style: b.markdownStyle(),
		kind: kind, cells: cells, sectionHdr: sectionHdr, text: text, shown: shown, color: color, lines: n.lines, attrs: n.attrs(), section: sec,
		rec: it.rec, prop: cmp.Or(it.prop, n.prop()), open: it.open, home: it.home, change: it.change, file: it.file, source: it.source, enter: n.enter(b, it),
	}
}

// cells makes the cells of a line. lead is the gap before the first of them, and gap the
// one between a value's repeats.
func (n node) cells(b *binder, it item, lead, gap int) []cell {
	if !n.repeats && !b.holds(n.when, it) {
		return nil
	}
	var out []cell
	switch n.show {
	case "use":
		if used, ok := b.enter(n.use, n.path); ok {
			out = used.cells(b, it, lead, gap)
			b.leave()
		}
	case "line", "stack", "section":
		gap = 1
		if n.gap >= 0 {
			gap = n.gap
		}
		for _, sub := range n.items(b, it) {
			for _, p := range n.parts {
				before := gap
				if len(out) == 0 {
					before = lead
				}
				out = append(out, p.cells(b, sub, before, gap)...)
			}
		}
	case "count":
		if count := len(n.items(b, it)); count > 0 {
			counted := item{rec: it.rec, vars: map[string]string{"count": strconv.Itoa(count)}}
			text := cmp.Or(n.label(b, counted), strconv.Itoa(count))
			out = []cell{{kind: "text", text: text, color: b.colour(n.color, "muted", text, it), gap: lead, attrs: n.attrs()}}
		}
	case "spots":
		groupGap := gap
		if n.gap >= 0 {
			groupGap = n.gap
		}
		for _, g := range n.groups(b, it) {
			var marks []spotMark
			if len(n.parts) > 0 {
				for _, sub := range g.items {
					for _, p := range n.parts {
						if !b.holds(p.when, sub) {
							continue
						}
						status := b.first(p.value, sub)
						marks = append(marks, spotMark{
							glyph: b.fill(p.text, sub),
							color: b.colour(p.color, "spot", status, sub),
							fill:  p.fill,
							open:  sub.open,
						})
					}
				}
			} else {
				for _, sub := range g.items {
					status := b.first(n.value, sub)
					marks = append(marks, spotMark{
						glyph: b.fill(n.text, sub),
						color: b.colour(n.color, "spot", status, sub),
						fill:  n.fill,
						open:  sub.open,
					})
				}
			}
			if len(marks) > 0 {
				before := groupGap
				if len(out) == 0 {
					before = lead
				}
				out = append(out, cell{kind: "spots", marks: marks, gap: before})
			}
		}
	case "text", "badge", "button", "glyph":
		for _, sub := range n.items(b, it) {
			before := lead
			if len(out) > 0 {
				before = gap
			}
			if c, ok := n.cell(b, sub, before); ok {
				out = append(out, c)
			}
		}
	}
	return out
}

// cell makes one value. A value with nothing to say takes no room, unless it is a column.
func (n node) cell(b *binder, it item, gap int) (cell, bool) {
	text, fallback, width := n.label(b, it), "", n.width
	switch n.show {
	case "badge":
		fallback = "status"
	case "button":
		fallback = "cyan"
	case "glyph":
		text, fallback = cmp.Or(text, b.path("@icon", it)), "noun"
		if width == 0 {
			width = 1
		}
	}
	if text == "" && n.width == 0 {
		return cell{}, false
	}
	return cell{
		kind: n.show, text: text, color: b.colour(n.color, fallback, text, it),
		width: width, max: n.max, gap: gap, right: n.align == "right", attrs: n.attrs(), act: b.addAction(n.show, text, b.act(n.on["enter"], it)),
	}, true
}

// listsDots reports whether n (or a view it uses) contains a repeating dots node, even
// when an enclosing `when` did not run for this record.
func (n node) listsDots(b *binder) bool {
	if n.show == "dots" && n.repeats {
		return true
	}
	if n.show == "use" {
		if used, ok := b.enter(n.use, n.path); ok {
			found := used.listsDots(b)
			b.leave()
			return found
		}
		return false
	}
	for _, p := range n.parts {
		if p.listsDots(b) {
			return true
		}
	}
	return false
}

func (b *binder) dotSpec(sub item) domain.DotSpec {
	if sub.dot != nil {
		return *sub.dot
	}
	icon, color := b.src.Style(sub.rec.Kind)
	label := sub.rec.Title()
	if label == "" || label == sub.rec.ID {
		label = sub.rec.DerivedLabel()
	}
	return domain.DotSpec{
		Ref:    sub.rec.Ref(),
		Kind:   sub.rec.Kind,
		Glyph:  cmp.Or(sub.rec.StringProp("icon"), icon, "◆"),
		Color:  cmp.Or(sub.rec.StringProp("color"), color, "cyan"),
		Status: cmp.Or(sub.rec.StringProp("status"), sub.rec.StringProp("runStatus"), sub.rec.StringProp("state")),
		Label:  label,
		Edge:   sub.vars["edge"],
	}
}
