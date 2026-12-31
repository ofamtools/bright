// Package themepick adapts ofam.dev/o-tui/themepick as a Mabuchii 2-pane visual theme picker,
// converting Mabuchii theme records and wiring Mabuchii's unified filter mode and rich filter bar.
package themepick

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	oscreen "ofam.dev/o-tui/screen"
	othemepick "ofam.dev/o-tui/themepick"
)

// Ask configures a 2-pane theme picker dialog.
type Ask struct {
	Title      string
	Themes     []domain.Record
	Current    string
	AllowEmpty bool
	Insert     bool
}

type (
	Picked    = othemepick.Picked
	Cancelled = othemepick.Cancelled
)

// Page wraps an ofam.dev/o-tui/themepick.Picker as a Mabuchii page.Page.
type Page struct {
	core *othemepick.Picker
}

// Spec constructs the Mabuchii page spec for a 2-pane live theme picker dialog.
func Spec(ask Ask) page.Spec {
	defs := othemepick.DefaultKeys()
	keys := make([]page.Key, len(defs))
	for i, k := range defs {
		keys[i] = page.Key{Name: k.Key, Mode: k.Mode, Intent: page.Command{Name: k.Command}}
	}
	return page.Spec{
		New: func() page.Page {
			return &Page{
				core: othemepick.New(othemepick.Options{
					Title:      ask.Title,
					Themes:     toThemes(ask.Themes),
					Current:    ask.Current,
					AllowEmpty: ask.AllowEmpty,
					Insert:     ask.Insert,
				}),
			}
		},
		Keys: keys,
	}
}

var themeTokenProps = []string{
	"bg", "surface", "accent", "focus", "focusBg", "text", "muted", "noProject", "incoming",
}

func toThemes(recs []domain.Record) []othemepick.Theme {
	out := make([]othemepick.Theme, 0, len(recs))
	for _, rec := range recs {
		tokens := make(map[string]string, len(themeTokenProps))
		for _, k := range themeTokenProps {
			if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
				tokens[k] = v
			}
		}
		out = append(out, othemepick.Theme{
			ID:      rec.ID,
			Title:   cmp.Or(rec.Title(), rec.ID),
			Tokens:  tokens,
			Palette: render.PaletteFromRecord(rec),
		})
	}
	return out
}

func filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode("*")
}

func filterFunc(s page.Snapshot) othemepick.FilterFunc {
	mode := filterMode(s)
	var (
		lastQ   string
		matcher domain.FilterMatcher
		ready   bool
	)
	return func(query string, th othemepick.Theme) bool {
		if !ready || query != lastQ {
			lastQ, matcher, ready = query, domain.CompileFilterMode(mode, query), true
		}
		if matcher.IsEmpty() {
			return true
		}
		hay := th.Title + " " + th.ID + " " + th.Token("bg") + " " + th.Token("accent")
		_, ok := matcher.MatchFields(th.Title, th.ID, hay)
		return ok
	}
}

func (p *Page) ensureEntries(s page.Snapshot) {
	if p.core.Total() == 0 && s != nil {
		p.core.SetThemes(toThemes(slices.Collect(s.Records("theme"))))
	}
}

func (p *Page) Facts(page.Snapshot) page.Facts {
	c := p.core.Cursor()
	return page.Facts{
		Editing:  p.core.Editing(),
		ModeFor:  "*",
		Caret:    p.core.Caret(),
		TextLen:  p.core.TextLen(),
		EditText: p.core.EditText(),
		Cursor: page.Cursor{
			At:          c.At,
			Size:        c.Size,
			Chrome:      c.Chrome,
			RowHeight:   c.RowHeight,
			ViewTop:     c.ViewTop,
			ViewBottom:  c.ViewBottom,
			HasViewport: c.HasViewport,
		},
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensureEntries(s)
	p.core.SetFilter(filterFunc(s))
	switch in := in.(type) {
	case page.Settle:
		p.core.Settle(in.W, in.H, in.Scrolloff, page.ScrollsPastEnd(s))
	case page.Type:
		p.core.Type(in.Rune)
	case page.ReplaceText:
		p.core.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Edit:
		p.core.Edit(in.Op)
	case page.Select:
		p.core.Select(in.Index)
	case page.Click:
		return toEffects(p.core.Click(in.Kind, in.ID, in.Double))
	case page.Wheel:
		p.core.Wheel(in.Delta)
	case page.Command:
		return toEffects(p.core.Command(in.Name))
	}
	return nil
}

var previewSample = othemepick.PreviewSample{
	Tab1:          "Tasks",
	Tab2:          "Agents",
	Item1:         "  ◆ Build visual color & glyph pickers",
	Item2:         "★ Preview active theme live",
	AccentLabel:   "● accent",
	IncomingLabel: "● incoming",
	WarnLabel:     "● unassigned",
	Footer:        "3 records · muted copy · preview only",
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if c.Screen == nil {
		return
	}
	p.core.Draw(c.Screen.Core(), c.Area, c.Palette, othemepick.DrawOptions{
		Live:   c.Live,
		Filter: filterFunc(s),
		Sample: previewSample,
		DrawFilterBar: func(_ *oscreen.Screen, x, y, w int, editing bool, buf *textedit.Buffer, matched, total int, pal oscreen.Palette) {
			picker.DrawFilterBarRich(c.Screen, x, y, w, "FILTER", editing, buf, filterMode(s), matched, total, s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(s, editing), pal)
		},
	})
}

func toEffects(ev othemepick.Event) []page.Effect {
	switch ev.(type) {
	case othemepick.Picked, othemepick.Cancelled:
		return []page.Effect{page.Close{}, page.Result{Value: ev}}
	}
	return nil
}
