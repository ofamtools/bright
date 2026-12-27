package show

import (
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/navstage"
	"bright/internal/render"
	"bright/internal/view"
)

// The page has two containers besides its spots: the dots in the head, and with a view of the
// template nav the list of sections. A direction goes to a container, enter goes into it, and
// esc one level back. See docs/designs/container-focus.md.

func wantsNav(s page.Snapshot, b view.Bound) bool {
	for rec := range s.Records("view") {
		if rec.ID == b.View() {
			return rec.Template() == domain.TemplateNav
		}
	}
	return false
}

// sectionAt is the section that spot at is in.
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

// hasDotBar is true when the head shows dots that a direction can go to.
func hasDotBar(s page.Snapshot, root domain.Record, b view.Bound) bool {
	if root.ID == "" || !b.HeadHasDots() || !s.Flag("ui.dot_container_focus", true) {
		return false
	}
	dots, opts := s.Dots(root)
	return len(dots) > 0 && opts.Style != domain.DotStyleOff
}

// containerFacts says for the keys what has the focus. The record of the dots is the one that
// the page shows, so that is the focused record while they have it.
func (p *Page) containerFacts(f *page.Facts, root domain.Record, b view.Bound, s page.Snapshot) {
	bar := hasDotBar(s, root, b)
	switch {
	case p.dotBar && bar:
		f.Extra["inDotBar"], f.Extra["hubFocus"] = "true", "true"
		f.Focused, f.HasFocused = root, true
	case p.rail.Focused():
		sections := b.Sections()
		f.Cursor = page.Cursor{At: sectionAt(sections, f.Cursor.At), Size: len(sections), Chrome: 4, RowHeight: 1}
		f.Extra["inNav"] = "true"
	default:
		if bar && f.Cursor.At == 0 {
			f.Extra["atDotEdge"] = "true"
		}
		if p.rail.Shown() {
			f.Extra["hubFocus"] = "true"
		}
	}
}

// onDots is true while the dots have the focus. They lose it when they are gone since, or when
// the setting is off, so that no key goes to a strip that is not there.
func (p *Page) onDots(s page.Snapshot) bool {
	if p.dotBar {
		p.refresh(s)
		p.dotBar = hasDotBar(s, p.graph.Root, p.bound)
	}
	return p.dotBar
}

// container does what a key does in a container. It is false for a key that is not for one.
func (p *Page) container(in page.Command, s page.Snapshot) ([]page.Effect, bool) {
	switch in.Name {
	case "reach_dots":
		p.dotBar = true
		return []page.Effect{page.StepDots{}, page.Status{Text: "Linked records · enter browse · j/esc leave"}}, true
	case "stay_in_dots":
		return nil, true
	case "leave_dots":
		return p.leaveDots(), true
	case "esc":
		if p.onDots(s) {
			return p.leaveDots(), true
		}
		p.rail.Leave()
		return nil, true
	case "activate":
		if p.onDots(s) {
			if _, inside := s.FocusedDot(); inside {
				return nil, true
			}
			return []page.Effect{page.StepDots{Delta: 1}, page.Status{Text: "h/l step · enter open · esc back"}}, true
		}
		return nil, p.rail.Enter()
	}
	return nil, false
}

func (p *Page) leaveDots() []page.Effect {
	if !p.dotBar {
		return nil
	}
	p.dotBar = false
	return []page.Effect{page.StepDots{}}
}

// column is h and l.
func (p *Page) column(step int, s page.Snapshot) []page.Effect {
	if p.onDots(s) {
		if _, inside := s.FocusedDot(); inside {
			return []page.Effect{page.StepDots{Delta: step}}
		}
		return nil
	}
	if step < 0 {
		p.rail.Leave()
	} else {
		p.rail.Enter()
	}
	return nil
}

// selectRow is a motion: over the sections while their list has the focus, else over the spots.
func (p *Page) selectRow(i int, s page.Snapshot) []page.Effect {
	p.refresh(s)
	if p.rail.Focused() && !p.onDots(s) {
		p.toSection(i)
		return nil
	}
	p.cursor.Select(i, p.bound.Len())
	return p.leaveDots()
}

func (p *Page) toSection(i int) {
	if sections := p.bound.Sections(); len(sections) > 0 {
		p.cursor.SelectTop(sections[max(0, min(i, len(sections)-1))].First(), p.bound.Len())
	}
}
