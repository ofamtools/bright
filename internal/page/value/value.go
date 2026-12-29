// Package value draws a property and its value in the one way that every page shares: what it
// is set to, and what else it can be.
package value

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// DefaultSign stands after the choice that Bright comes with.
const DefaultSign = "°"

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

func (st Style) spans(text string, now bool) []domain.Span {
	if st.Find == nil {
		return nil
	}
	spans := st.Find(text)
	if now && st.Found && len(spans) == 0 {
		return []domain.Span{{Start: 0, End: utf8.RuneCountInString(text)}}
	}
	return spans
}

// Fits is true when all choices of a value have room in w cells.
func Fits(v domain.ValueView, w int) bool {
	return v.Kind == domain.ValueChoice && choicesWidth(v) <= w
}

func choiceText(v domain.ValueView, i int) string {
	if v.HasDefault && v.Choices[i] == v.Default {
		return v.Choices[i] + DefaultSign
	}
	return v.Choices[i]
}

func choicesWidth(v domain.ValueView) int {
	w := 0
	for i := range v.Choices {
		w += runewidth.StringWidth(choiceText(v, i)) + 2
	}
	return w
}

// Text is a value that is not shown as a row of choices: the value and what goes in there.
func Text(v domain.ValueView) (now, rest string) {
	now = v.Now
	if now == "" {
		now = "empty"
	}
	switch v.Kind {
	case domain.ValueChoice:
		return now, fmt.Sprintf("1 of %d choices", len(v.Choices))
	case domain.ValueSeveral:
		if len(v.Picked) == 0 {
			return "none", "list of " + v.Word + "s"
		}
		return fmt.Sprintf("%d %s", len(v.Picked), plural(v.Word, len(v.Picked))), strings.Join(v.Picked, ", ")
	case domain.ValueKnown:
		return now, v.Word + ", or type one"
	}
	return now, v.Word
}

func plural(word string, n int) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// Draw shows a value in w cells: every choice with the present one filled in and the default
// marked, or else the value and a word for what goes in there.
func Draw(s *render.Screen, x, y, w int, v domain.ValueView, st Style) {
	pal := st.Palette
	if !Fits(v, w) {
		now, rest := Text(v)
		fg, attr := pal.Accent, vt.AttrBold
		if v.Now == "" && len(v.Picked) == 0 {
			fg, attr = pal.Muted, 0
		}
		more := "· " + rest
		inMore := st.spans(more, false)
		end := searchbox.DrawHighlighted(s, x+1, y, w-1, now, fg, st.BG, attr, st.spans(now, len(inMore) == 0), pal, true)
		if room := x + w - end - 1; room >= 4 {
			searchbox.DrawHighlighted(s, end+1, y, room, more, pal.Muted, st.BG, 0, inMore, pal, true)
		}
		return
	}
	for i, choice := range v.Choices {
		text, fg, bg, attr := " "+choiceText(v, i)+" ", pal.Muted, st.BG, vt.Attr(0)
		if choice == v.Now {
			fg, bg, attr = pal.Bg, pal.Accent, vt.AttrBold
		}
		if i == st.Marked {
			text = "‹" + choiceText(v, i) + "›"
			attr |= vt.AttrBold | vt.AttrUnderline
			if choice != v.Now {
				fg = pal.Text
			}
		}
		end := s.DrawText(x, y, runewidth.StringWidth(text), text, fg, bg, attr)
		if spans := st.spans(choice, choice == v.Now); len(spans) > 0 {
			searchbox.DrawHighlighted(s, x+1, y, runewidth.StringWidth(choice), choice, fg, bg, attr, spans, pal, true)
		}
		x = end
	}
}
