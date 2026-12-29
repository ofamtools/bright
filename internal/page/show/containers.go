package show

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/navstage"
	"ofam.dev/mabuchii/internal/page/show/actionbar"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

// The page has head containers (the action bar and dots strip) and, with a view of the
// template nav, a list of sections. A direction goes to a container, enter activates it,
// and esc leaves one level back. See docs/designs/container-focus.md.

func sectionAt(sections []view.Section, at int) int {
	in := 0
	for i, sec := range sections {
		if sec.First() <= at {
			in = i
		}
	}
	return in
}

func navItems(sections []view.Section, pal render.Palette) []navstage.Item {
	out := make([]navstage.Item, len(sections))
	for i, sec := range sections {
		out[i] = navstage.Item{Title: sec.Title(), Color: sec.Paint(pal)}
	}
	return out
}

func (p *Page) containerFacts(f *page.Facts, root domain.Record, b view.Bound, s page.Snapshot) {
	switch {
	case p.head.ApplyFacts(f, root, b, s):
	case p.rail.Focused():
		sections := b.Sections()
		f.Cursor = page.Cursor{At: sectionAt(sections, f.Cursor.At), Size: len(sections), Chrome: 4, RowHeight: 1}
		f.Extra["inNav"] = "true"
		delete(f.Extra, "property")
	default:
		actionbar.ApplyEdge(f, root, b, s)
		if p.rail.Shown() {
			f.Extra["hubFocus"] = "true"
		}
	}
}

func (p *Page) container(in page.Command, s page.Snapshot) ([]page.Effect, bool) {
	p.refresh(s)
	if eff, ok := p.head.Command(in.Name, s, p.graph.Root, p.bound); ok {
		return eff, true
	}
	switch in.Name {
	case "esc":
		p.rail.Leave()
		return nil, true
	case "activate":
		return nil, p.rail.Enter()
	}
	return nil, false
}

func (p *Page) column(step int, s page.Snapshot) []page.Effect {
	p.refresh(s)
	if eff, ok := p.head.Column(step, s, p.graph.Root, p.bound); ok {
		return eff
	}
	if step < 0 {
		p.rail.Leave()
	} else {
		p.rail.Enter()
	}
	return nil
}

func (p *Page) selectRow(i int, s page.Snapshot) []page.Effect {
	p.refresh(s)
	if p.rail.Focused() && !p.head.OnDots(s, p.graph.Root, p.bound) {
		p.toSection(i)
		return nil
	}
	p.cursor.Select(i, p.bound.Len())
	return p.head.Leave()
}

func (p *Page) clickAction(idx int, s page.Snapshot) []page.Effect {
	p.refresh(s)
	eff, row, ok := p.head.Click(idx, p.bound)
	if !ok {
		return nil
	}
	p.rail.Enter()
	if row >= 0 {
		p.cursor.Select(row, p.bound.Len())
	}
	return eff
}

func (p *Page) toSection(i int) {
	if sections := p.bound.Sections(); len(sections) > 0 {
		p.cursor.SelectTop(sections[max(0, min(i, len(sections)-1))].First(), p.bound.Len())
	}
}
