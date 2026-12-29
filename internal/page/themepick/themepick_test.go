package themepick

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestThemePickerFilterAndPreviewDraw(t *testing.T) {
	themes := []domain.Record{
		{Kind: "theme", ID: "obsidian", Props: map[string]any{"title": "Obsidian Violet", "bg": "#11111B", "surface": "#181825", "accent": "#A78BFA", "focus": "#FF2E97", "focusBg": "#361433", "text": "#E2E8F0", "muted": "#64748B"}},
		{Kind: "theme", ID: "emerald", Props: map[string]any{"title": "Emerald Terminal", "bg": "#0B1312", "surface": "#121E1C", "accent": "#34D399", "focus": "#FF2E97", "focusBg": "#341430", "text": "#ECFDF5", "muted": "#6B7280"}},
	}
	p := Spec(Ask{Title: "Pick Color Theme", Themes: themes, Current: "obsidian"}).New()
	p.Do(page.Settle{W: 90, H: 24}, nil)

	// Draw both wide (2-pane) and narrow (stacked) layouts without panicking.
	sc := render.NewScreen(90, 24)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 90, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 44, H: 18}, Palette: render.DefaultPalette(), Live: true}, nil)

	p.Do(page.Command{Name: "insert"}, nil)
	for _, r := range "emerald" {
		p.Do(page.Type{Rune: r}, nil)
	}
	p.Do(page.Command{Name: "normal"}, nil)
	eff := p.Do(page.Command{Name: "confirm"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{ID: "emerald"}) {
		t.Fatalf("expected emerald pick, got %#v", eff)
	}
}

func TestStackedListKeepsTheCursorVisibleAndDrawChangesNothing(t *testing.T) {
	var themes []domain.Record
	for i := range 20 {
		themes = append(themes, domain.Record{Kind: "theme", ID: string(rune('a' + i)), Props: map[string]any{"title": "Theme " + string(rune('A'+i))}})
	}
	p := Spec(Ask{Themes: themes}).New().(*Page)
	p.Do(page.Settle{W: 44, H: 18}, nil)
	p.Do(page.Command{Name: "last"}, nil)
	f := p.Facts(nil).Cursor
	if want := listHeight(44, 18-bodyChrome, 20) - 1; f.At != 19 || f.ViewBottom != 19 || f.ViewBottom-f.ViewTop+1 != want {
		t.Fatalf("cursor %d in view %d..%d, want %d rows that end at the cursor", f.At, f.ViewTop, f.ViewBottom, want)
	}
	before := *p
	p.Draw(page.Canvas{Screen: render.NewScreen(90, 24), Area: render.Rect{W: 90, H: 24}, Palette: render.DefaultPalette()}, nil)
	if p.rows != before.rows || p.lastW != before.lastW || p.lastH != before.lastH {
		t.Fatal("Draw changed the state of the page")
	}
}
