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

func TestThemePickerDeclarativeChromePreviewAndClickHits(t *testing.T) {
	themes := []domain.Record{
		{Kind: "theme", ID: "obsidian", Props: map[string]any{"title": "Obsidian Violet", "bg": "#11111B", "surface": "#181825", "accent": "#A78BFA", "focus": "#FF2E97", "focusBg": "#361433", "text": "#E2E8F0", "muted": "#64748B"}},
		{Kind: "theme", ID: "emerald", Props: map[string]any{"title": "Emerald Terminal", "bg": "#0B1312", "surface": "#121E1C", "accent": "#34D399", "focus": "#FF2E97", "focusBg": "#341430", "text": "#ECFDF5", "muted": "#6B7280"}},
	}
	p := Spec(Ask{Title: "Pick Color Theme", Themes: themes, Current: "obsidian"}).New()
	p.Do(page.Settle{W: 90, H: 24}, nil)

	sc := render.NewScreen(90, 24)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 90, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)

	text := screenText(sc)
	for _, want := range []string{"THEMES", "Obsidian Violet", "Emerald Terminal", "ACTIVE", "Preview active theme live"} {
		if !containsStr(text, want) {
			t.Errorf("expected rendered theme picker to contain %q\n%s", want, text)
		}
	}

	var themeHits []render.HitZone
	seen := map[render.HitZone]bool{}
	for y := range 24 {
		for x := range 90 {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "theme" && !seen[z] {
					seen[z] = true
					themeHits = append(themeHits, z)
				}
			}
		}
	}
	if len(themeHits) != 2 {
		t.Fatalf("expected 2 modal theme hit zones, got %d (%#v)", len(themeHits), themeHits)
	}
	// Narrow stacked layout renders both the list and stacked preview below it.
	narrow := render.NewScreen(44, 18)
	p.Draw(page.Canvas{Screen: narrow, Area: render.Rect{W: 44, H: 18}, Palette: render.DefaultPalette(), Live: true}, nil)
	narrowText := screenText(narrow)
	for _, want := range []string{"THEMES", "Obsidian Violet", "ACTIVE", "Bg"} {
		if !containsStr(narrowText, want) {
			t.Errorf("expected narrow stacked theme picker to contain %q\n%s", want, narrowText)
		}
	}

	// Single-click selects the first entry (Emerald Terminal, sorted alphabetically).
	p.Do(page.Click{Kind: "theme", ID: themeHits[0].ID}, nil)
	eff := p.Do(page.Click{Kind: "theme", ID: themeHits[0].ID, Double: true}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{ID: "emerald"}) {
		t.Fatalf("expected double-click on first theme hit to pick emerald, got %#v", eff)
	}
}

func screenText(sc *render.Screen) string {
	w, h := sc.Size()
	var buf []rune
	for y := range h {
		for x := range w {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				continue
			}
			buf = append(buf, r)
		}
		buf = append(buf, '\n')
	}
	return string(buf)
}

func containsStr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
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
	const wantRows = 5 // bodyH=12, stacked listH=min(12, max(3, min(6, 21)))=6, minus 1 header row
	if f.At != 19 || f.ViewBottom != 19 || f.ViewBottom-f.ViewTop+1 != wantRows {
		t.Fatalf("cursor %d in view %d..%d, want %d rows that end at the cursor", f.At, f.ViewTop, f.ViewBottom, wantRows)
	}
	before := p.Facts(nil).Cursor
	p.Draw(page.Canvas{Screen: render.NewScreen(90, 24), Area: render.Rect{W: 90, H: 24}, Palette: render.DefaultPalette()}, nil)
	if after := p.Facts(nil).Cursor; after != before {
		t.Fatalf("Draw changed the state of the page: before=%+v after=%+v", before, after)
	}
}
