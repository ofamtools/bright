// Package colorpick adapts ofam.dev/o-tui/colorpick as a Mabuchii page dialog,
// wiring Mabuchii's unified filter mode and rich filter bar.
package colorpick

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/o-edit/textedit"
	ocolorpick "ofam.dev/o-tui/colorpick"
	oscreen "ofam.dev/o-tui/screen"
)

// Ask configures a color picker dialog.
type Ask struct {
	Title   string
	Current string
	HexMode bool
	Options []string
}

type (
	Swatch    = ocolorpick.Swatch
	Picked    = ocolorpick.Picked
	Cancelled = ocolorpick.Cancelled
)

// NormalizeHex parses "#RGB" or "#RRGGBB" (with or without leading '#') into uppercase "#RRGGBB".
func NormalizeHex(raw string) (string, bool) { return ocolorpick.NormalizeHex(raw) }

// Page wraps an ofam.dev/o-tui/colorpick.Picker as a Mabuchii page.Page.
type Page struct {
	core *ocolorpick.Picker
}

// Spec constructs the Mabuchii page spec for a color picker dialog.
func Spec(ask Ask) page.Spec {
	defs := ocolorpick.DefaultKeys(ask.HexMode)
	keys := make([]page.Key, len(defs))
	for i, k := range defs {
		keys[i] = page.Key{Name: k.Key, Mode: k.Mode, When: k.When, Intent: page.Command{Name: k.Command}}
	}
	return page.Spec{
		New: func() page.Page {
			return &Page{
				core: ocolorpick.New(ocolorpick.Options{
					Title:        ask.Title,
					Current:      ask.Current,
					HexMode:      ask.HexMode,
					ExtraOptions: ask.Options,
				}),
			}
		},
		Keys: keys,
	}
}

func filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode("*")
}

func filterFunc(s page.Snapshot) ocolorpick.FilterFunc {
	mode := filterMode(s)
	var (
		lastQ   string
		matcher domain.FilterMatcher
		ready   bool
	)
	return func(query string, sw ocolorpick.Swatch) bool {
		if !ready || query != lastQ {
			lastQ, matcher, ready = query, domain.CompileFilterMode(mode, query), true
		}
		if matcher.IsEmpty() {
			return true
		}
		_, ok := matcher.MatchFields(sw.Name, sw.Hex, sw.Name+" "+sw.Hex+" "+sw.Group)
		return ok
	}
}

func (p *Page) Facts(page.Snapshot) page.Facts {
	extra := map[string]string{}
	modeFor := "*"
	if p.core.HexInput() {
		extra["hexInput"] = "true"
		modeFor = ""
	}
	c := p.core.Cursor()
	return page.Facts{
		Editing:  p.core.Editing(),
		ModeFor:  modeFor,
		Caret:    p.core.Caret(),
		TextLen:  p.core.TextLen(),
		EditText: p.core.EditText(),
		Cursor: page.Cursor{
			At:        c.At,
			Size:      c.Size,
			Columns:   c.Columns,
			Chrome:    c.Chrome,
			RowHeight: c.RowHeight,
		},
		Extra: extra,
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.core.SetFilter(filterFunc(s))
	switch in := in.(type) {
	case page.Settle:
		p.core.Settle(in.W, in.H)
	case page.Type:
		p.core.Type(in.Rune)
	case page.ReplaceText:
		p.core.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Edit:
		p.core.Edit(in.Op)
	case page.Select:
		p.core.Select(in.Index)
	case page.Click:
		return toEffects(p.core.Click(in.Kind, in.Index, in.Double))
	case page.Wheel:
		p.core.Wheel(in.Delta)
	case page.Command:
		return toEffects(p.core.Command(in.Name))
	}
	return nil
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if c.Screen == nil {
		return
	}
	p.core.Draw(c.Screen.Core(), c.Area, c.Palette, ocolorpick.DrawOptions{
		Live:   c.Live,
		Filter: filterFunc(s),
		DrawFilterBar: func(_ *oscreen.Screen, x, y, w int, editing bool, buf *textedit.Buffer, matched, total int, pal oscreen.Palette) {
			picker.DrawFilterBarRich(c.Screen, x, y, w, "FILTER", editing, buf, filterMode(s), matched, total, s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(s, editing), pal)
		},
	})
}

func toEffects(ev ocolorpick.Event) []page.Effect {
	switch ev.(type) {
	case ocolorpick.Picked, ocolorpick.Cancelled:
		return []page.Effect{page.Close{}, page.Result{Value: ev}}
	}
	return nil
}
