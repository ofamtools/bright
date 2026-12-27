package view

import (
	"strings"

	"bright/internal/render"
	"bright/internal/vt"
)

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
			out = append(out, Section{title: b.sections[sec].text, color: b.sections[sec].color, first: i})
		}
	}
	return out
}

// HeadHasDots is true when the head has the strip of dots.
func (b Bound) HeadHasDots() bool {
	for _, r := range b.head {
		if r.kind == "dots" {
			return true
		}
	}
	return false
}
