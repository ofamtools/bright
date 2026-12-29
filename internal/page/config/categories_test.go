package config

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestSettingsTabOrdersByTenCategoriesAndShowsLabels(t *testing.T) {
	s := world{
		byKind: map[string][]domain.Record{
			"setting": {
				{Kind: "setting", ID: "ui.fps_cap", Props: map[string]any{"title": "Frame Rate Cap", "category": "system", "value": 60, "valueType": "int", "description": "Max FPS"}},
				{Kind: "setting", ID: "ui.theme", Props: map[string]any{"title": "Active Theme", "category": "appearance", "value": "night", "valueType": "string", "description": "Theme name"}},
				{Kind: "setting", ID: "ui.mouse", Props: map[string]any{"title": "Mouse Support", "category": "input", "value": true, "valueType": "bool", "description": "Enable mouse"}},
			},
		},
	}

	p := Spec().New().(*Page)
	p.Do(Tab(3), s) // Settings tab
	rows := p.records(s)
	if len(rows) != 3 {
		t.Fatalf("expected 3 settings, got %d", len(rows))
	}
	if rows[0].ID != "ui.theme" || rows[1].ID != "ui.mouse" || rows[2].ID != "ui.fps_cap" {
		t.Fatalf("unexpected category sort order: %s, %s, %s", rows[0].ID, rows[1].ID, rows[2].ID)
	}

	sc := render.NewScreen(140, 16)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 16}, Palette: pal, Live: true}, s)
	var b strings.Builder
	for y := 0; y < 16; y++ {
		for x := 0; x < 140; x++ {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	frame := b.String()
	for _, want := range []string{"[Appearance & Theme]", "[Input & Keybindings]", "[Performance & System]"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Settings tab missing category label %q:\n%s", want, frame)
		}
	}
}
