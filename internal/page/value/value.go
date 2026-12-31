// Package value adapts ofam.dev/o-tui/value and ofam.dev/o-tui/searchbox for Mabuchii
// property values, adding setting default lookup and record-title resolution.
package value

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	osearch "ofam.dev/o-tui/searchbox"
	ovalue "ofam.dev/o-tui/value"
)

// DefaultSign stands after the choice that Mabuchii comes with.
const DefaultSign = ovalue.DefaultSign

// OfSetting describes the value of a setting. A record it names shows with Shown.
func OfSetting(s page.Snapshot, rec domain.Record) (domain.PropertySpec, domain.ValueView) {
	var def any
	if h, ok := s.(page.ReleaseHistory); ok {
		if b, ok := h.Default(rec.Ref()); ok {
			if def = b.Value; def == nil {
				def = ""
			}
		}
	}
	spec := domain.ValueSpec(rec, domain.PropertySpec{Name: "value"})
	return spec, domain.ViewValue(spec, rec.Props["value"], def)
}

// Shown is a value for people: the title of a record instead of its ID.
func Shown(s page.Snapshot, v domain.ValueView) domain.ValueView {
	if v.Kind == domain.ValueRecord && v.Now != "" {
		if title := s.Label(domain.Ref{Kind: v.Word, ID: v.Now}); title != "" {
			v.Now = title
		}
	}
	return v
}

// Style is where a value is drawn. Marked is the choice that the cursor is on, or -1. Find
// gives what to highlight in a text, while the user searches; Found is true when the stored
// value matches, which can read differently here (true shows as on).
type Style struct {
	BG      vt.Color
	Palette render.Palette
	Marked  int
	Find    func(text string) []domain.Span
	Found   bool
}

func toDisplay(v domain.ValueView) ovalue.Display {
	kind := ovalue.DisplayText
	switch v.Kind {
	case domain.ValueChoice:
		kind = ovalue.DisplayChoice
	case domain.ValueSeveral:
		kind = ovalue.DisplaySeveral
	case domain.ValueKnown:
		kind = ovalue.DisplayKnown
	case domain.ValueRecord:
		kind = ovalue.DisplayRef
	}
	return ovalue.Display{
		Kind:       kind,
		Now:        v.Now,
		Default:    v.Default,
		HasDefault: v.HasDefault,
		Choices:    v.Choices,
		Picked:     v.Picked,
		Word:       v.Word,
	}
}

// Fits is true when all choices of a value have room in w cells.
func Fits(v domain.ValueView, w int) bool {
	return osearch.FitsDisplay(toDisplay(v), w)
}

// Text is a value that is not shown as a row of choices: the value and what goes in there.
func Text(v domain.ValueView) (now, rest string) {
	return toDisplay(v).Summary()
}

// Draw shows a value in w cells: every choice with the present one filled in and the default
// marked, or else the value and a word for what goes in there.
func Draw(s *render.Screen, x, y, w int, v domain.ValueView, st Style) {
	if s == nil {
		return
	}
	dst := osearch.DisplayStyle{
		BG:      st.BG,
		Palette: st.Palette,
		Marked:  st.Marked,
		Found:   st.Found,
	}
	if st.Find != nil {
		dst.Find = func(text string) []osearch.Span {
			raw := st.Find(text)
			if len(raw) == 0 {
				return nil
			}
			out := make([]osearch.Span, len(raw))
			for i, sp := range raw {
				out[i] = osearch.Span{Start: sp.Start, End: sp.End}
			}
			return out
		}
	}
	osearch.DrawDisplay(s.Core(), x, y, w, toDisplay(v), dst)
}
