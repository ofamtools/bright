package view

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// HasNav is true when the view that was drawn wants its sections in a list beside them.
func (b Bound) HasNav() bool { return b.template == domain.TemplateNav }

// Section is a run of spots under one title.
type Section struct {
	title, color string
	first        int
}

// Title is what the section says over its spots, or "Details" when it has no title.
func (s Section) Title() string {
	if t := strings.TrimSpace(s.title); t != "" {
		return t
	}
	return "Details"
}

// First is its first spot.
func (s Section) First() int { return s.first }

// Paint is its colour.
func (s Section) Paint(pal render.Palette) vt.Color { return paint(pal, s.color) }

// Sections are the sections that have spots, in order.
func (b Bound) Sections() []Section {
	var out []Section
	last := -1
	for i, r := range b.rows {
		if sec := r.in(); sec != last {
			last = sec
			out = append(out, b.sections[sec].section(i))
		}
	}
	return out
}

// HeadHasDots is true when the head has the strip of dots.
func (b Bound) HeadHasDots() bool {
	for _, r := range b.head {
		if r.isDots() {
			return true
		}
	}
	return false
}
