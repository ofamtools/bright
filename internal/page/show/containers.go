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
		p.inherit.ApplyFacts(f, root)
		p.relGraph.ApplyFacts(f)
	case p.inherit.ApplyFacts(f, root):
		p.relGraph.ApplyFacts(f)
	case p.relGraph.ApplyFacts(f):
		p.inherit.ApplyFacts(f, root)
	case p.rail.Focused():
		sections := b.Sections()
		f.Cursor = page.Cursor{At: sectionAt(sections, f.Cursor.At), Size: len(sections), Chrome: 4, RowHeight: 1}
		f.Extra["inNav"] = "true"
		delete(f.Extra, "property")
	default:
		p.inherit.ApplyFacts(f, root)
		p.relGraph.ApplyFacts(f)
		actionbar.ApplyEdge(f, root, b, s)
		if p.rail.Shown() {
			f.Extra["hubFocus"] = "true"
		}
	}
}

func (p *Page) container(in page.Command, s page.Snapshot) ([]page.Effect, bool) {
	p.refresh(s)
	if in.Name == "activate_space" {
		if p.inherit.Active() {
			return p.inherit.ApplyFocused(p.graph.Root.Ref()), true
		}
		if p.relGraph.Active() {
			mode := p.relGraph.ToggleMode()
			return []page.Effect{page.Status{Text: "Relationships view: " + mode}}, true
		}
		in.Name = "activate"
	}
	if in.Name == "reach_head" {
		if in.N > 0 {
			return nil, true
		}
		if actionbar.HasDots(s, p.graph.Root, p.bound) {
			eff, _ := p.head.Command("reach_dots", s, p.graph.Root, p.bound)
			return eff, true
		}
		return p.head.Command("reach_actions", s, p.graph.Root, p.bound)
	}
	if eff, ok := p.head.Command(in.Name, s, p.graph.Root, p.bound); ok {
		p.inherit.Leave()
		p.relGraph.Leave()
		return eff, true
	}
	switch in.Name {
	case "cycle_panels":
		return p.cyclePanels(in.N, s), true
	case "rel_up":
		if handled, crossed := p.relGraph.StepVert(-1); handled {
			if crossed < 0 {
				if p.inherit.Enter() {
					return nil, true
				}
				if actionbar.HasDots(s, p.graph.Root, p.bound) {
					eff, _ := p.head.Command("reach_dots", s, p.graph.Root, p.bound)
					return eff, true
				}
				if eff, ok := p.head.Command("reach_actions", s, p.graph.Root, p.bound); ok {
					return eff, true
				}
			}
			return nil, true
		}
	case "rel_down":
		if handled, _ := p.relGraph.StepVert(1); handled {
			return nil, true
		}
	case "inherit_up":
		if p.inherit.Active() {
			p.inherit.Leave()
			if actionbar.HasDots(s, p.graph.Root, p.bound) {
				eff, _ := p.head.Command("reach_dots", s, p.graph.Root, p.bound)
				return eff, true
			}
			if eff, ok := p.head.Command("reach_actions", s, p.graph.Root, p.bound); ok {
				return eff, true
			}
			return nil, true
		}
	case "inherit_down":
		if p.inherit.Active() {
			p.inherit.Leave()
			p.relGraph.Enter()
			return nil, true
		}
	case "esc":
		if p.relGraph.Active() {
			p.relGraph.Leave()
			return nil, true
		}
		if p.inherit.Active() {
			p.inherit.Leave()
			return nil, true
		}
		p.rail.Leave()
		return nil, true
	case "activate":
		if p.inherit.Active() {
			return p.inherit.ApplyFocused(p.graph.Root.Ref()), true
		}
		if node, ok := p.relGraph.FocusedNode(); ok {
			return p.open(page.OpenRecord{Ref: node.Record().Ref()}, s), true
		}
		return nil, p.rail.Enter()
	}
	return nil, false
}

func (p *Page) cyclePanels(step int, s page.Snapshot) []page.Effect {
	if step == 0 {
		step = 1
	}
	eff := p.head.Leave()
	p.rail.Enter()
	type zone int
	const (
		zSpots zone = iota
		zInherit
		zGraph
	)
	order := []zone{zSpots}
	if p.inherit.Has() {
		order = append(order, zInherit)
	}
	if p.relGraph.Has() {
		order = append(order, zGraph)
	}
	if len(order) <= 1 {
		return eff
	}
	cur := zSpots
	switch {
	case p.inherit.Active():
		cur = zInherit
	case p.relGraph.Active():
		cur = zGraph
	}
	idx := 0
	for i, z := range order {
		if z == cur {
			idx = i
			break
		}
	}
	next := order[((idx+step)%len(order)+len(order))%len(order)]
	p.inherit.Leave()
	p.relGraph.Leave()
	switch next {
	case zInherit:
		p.inherit.Enter()
	case zGraph:
		p.relGraph.Enter()
	}
	return eff
}

func (p *Page) column(step int, s page.Snapshot) []page.Effect {
	p.refresh(s)
	if eff, ok := p.head.Column(step, s, p.graph.Root, p.bound); ok {
		return eff
	}
	if p.inherit.Step(step) {
		return nil
	}
	if p.relGraph.StepHoriz(step) {
		return nil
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
	p.inherit.Leave()
	p.relGraph.Leave()
	p.cursor.Select(i, p.bound.Len())
	return p.head.Leave()
}

func (p *Page) clickAction(idx int, s page.Snapshot) []page.Effect {
	p.refresh(s)
	eff, row, ok := p.head.Click(idx, p.bound)
	if !ok {
		return nil
	}
	p.inherit.Leave()
	p.relGraph.Leave()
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
