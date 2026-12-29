package themepick

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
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
