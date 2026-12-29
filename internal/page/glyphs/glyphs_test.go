package glyphs

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestGlyphPickerNavigationFilterAndDraw(t *testing.T) {
	p := Spec(Ask{Title: "Icon", Current: "◈"}).New()
	p.Do(page.Settle{W: 84, H: 24}, nil)

	sc := render.NewScreen(84, 24)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 84, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)

	p.Do(page.Command{Name: "filter"}, nil)
	for _, r := range "branch" {
		p.Do(page.Type{Rune: r}, nil)
	}
	p.Do(page.Command{Name: "normal"}, nil)
	eff := p.Do(page.Command{Name: "confirm"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Glyph: "⎇"}) {
		t.Fatalf("expected branch glyph ⎇, got %#v", eff)
	}

	// Category tab switching and custom glyph input.
	p2 := Spec(Ask{Title: "Icon"}).New()
	p2.Do(page.Command{Name: "next_cat"}, nil)
	p2.Do(page.Command{Name: "custom"}, nil)
	p2.Do(page.Type{Rune: 'Ω'}, nil)
	eff = p2.Do(page.Command{Name: "confirm_custom"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Glyph: "Ω"}) {
		t.Fatalf("expected custom glyph Ω, got %#v", eff)
	}
}

func TestConfirmWithoutAMatchKeepsThePickerOpen(t *testing.T) {
	p := Spec(Ask{Title: "Icon"}).New()
	p.Do(page.Settle{W: 84, H: 24}, nil)
	p.Do(page.Command{Name: "filter"}, nil)
	p.Do(page.ReplaceText{Text: "bracnh"}, nil)
	p.Do(page.Command{Name: "normal"}, nil)
	if eff := p.Do(page.Command{Name: "confirm"}, nil); len(eff) != 0 {
		t.Fatalf("the filter text must not become the icon, got %#v", eff)
	}
}
