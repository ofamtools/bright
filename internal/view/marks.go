package view

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// SubagentSource is an optional Source capability that supplies the subagents of a pane, or of
// its newest turn, most urgent first.
type SubagentSource interface {
	SubagentsOf(rec domain.Record) []domain.Record
}

// subagents is the subagents of the record, each offering @state, @name, @since, @source and @below.
func (b *binder) subagents(rec domain.Record) []item {
	src, ok := underlying(b.src).(SubagentSource)
	if !ok {
		return nil
	}
	var out []item
	for _, sub := range src.SubagentsOf(rec) {
		since, _ := sub.Props["since"].(time.Time)
		below, _ := sub.Props["below"].(int)
		vars := map[string]string{
			"state": sub.StringProp("state"), "name": sub.Title(), "source": sub.StringProp("source"),
			"below": strconv.Itoa(below),
		}
		if !since.IsZero() {
			vars["since"] = render.Clock(since)
		}
		out = append(out, item{rec: sub, open: sub.Ref(), vars: vars})
	}
	return out
}

// Mark is one spot of a "spots" row, for a caller that draws it itself.
type Mark struct {
	Glyph string
	Color string // the name of a palette colour
	Fill  bool
	Ref   domain.Ref
}

// Marks are the spots of the rows above the sections, in order.
func (b Bound) Marks() []Mark {
	var out []Mark
	for _, r := range b.head {
		out = append(out, r.listed()...)
	}
	return out
}

func (r row) listed() []Mark {
	var out []Mark
	for _, c := range r.cells {
		out = append(out, c.listed()...)
	}
	return out
}

func (c cell) listed() []Mark {
	var out []Mark
	for _, m := range c.marks {
		out = append(out, Mark{Glyph: m.glyph, Color: m.color, Fill: m.fill, Ref: m.open})
	}
	return out
}

// Paint is the palette colour of a Mark's colour name.
func Paint(pal render.Palette, name string) vt.Color {
	if status, ok := strings.CutPrefix(name, "spot:"); ok {
		name = status
	}
	return paint(pal, name)
}
