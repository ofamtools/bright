package colorpick

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestSemanticAndHexPicking(t *testing.T) {
	p := Spec(Ask{Title: "Project Color", Current: "cyan", HexMode: false}).New()
	p.Do(page.Settle{W: 72, H: 22}, nil)
	p.Do(page.Command{Name: "right"}, nil)
	eff := p.Do(page.Command{Name: "confirm"}, nil)
	if len(eff) != 2 {
		t.Fatalf("expected close + result, got %#v", eff)
	}
	res, ok := eff[1].(page.Result)
	if !ok {
		t.Fatalf("expected page.Result, got %T", eff[1])
	}
	picked, ok := res.Value.(Picked)
	if !ok || picked.Value != "sky" {
		t.Fatalf("expected sky after moving right from cyan, got %#v", res.Value)
	}

	// Hex mode custom #RGB expansion and drawing sanity check.
	hp := Spec(Ask{Title: "Accent", Current: "#38BDF8", HexMode: true}).New()
	hp.Do(page.Settle{W: 80, H: 24}, nil)
	hp.Do(page.Command{Name: "hex_input"}, nil)
	hp.Do(page.Edit{Op: "kill-start"}, nil)
	for _, r := range "#0af" {
		hp.Do(page.Type{Rune: r}, nil)
	}
	eff = hp.Do(page.Command{Name: "confirm_hex"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Value: "#00AAFF"}) {
		t.Fatalf("expected custom #00AAFF, got %#v", eff)
	}

	sc := render.NewScreen(80, 24)
	hp.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)
}

func TestColorPickerDeclarativeGridPreviewAndClickHits(t *testing.T) {
	p := Spec(Ask{Title: "Project Color", Current: "cyan", HexMode: false}).New().(*Page)
	p.Do(page.Settle{W: 80, H: 24}, nil)

	beforeCursor := p.core.Cursor()
	beforeTop := p.core.TopRow()
	beforeCols := p.core.Columns()
	sc := render.NewScreen(80, 24)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)
	if p.core.Cursor() != beforeCursor || p.core.TopRow() != beforeTop || p.core.Columns() != beforeCols {
		t.Fatal("Draw mutated colorpick page state")
	}

	var b strings.Builder
	for y := range 24 {
		for x := range 80 {
			if r := sc.CellAt(x, y).Rune; r != 0 {
				b.WriteRune(r)
			}
		}
		b.WriteByte('\n')
	}
	text := b.String()
	for _, want := range []string{"Color Picker", "SEMANTIC", "cyan", "sky", "Sample Title"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected rendered colorpick to contain %q\n%s", want, text)
		}
	}

	var swatchHits []render.HitZone
	seen := map[render.HitZone]bool{}
	for y := range 24 {
		for x := range 80 {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "swatch" && !seen[z] {
					seen[z] = true
					swatchHits = append(swatchHits, z)
				}
			}
		}
	}
	if len(swatchHits) < 5 {
		t.Fatalf("expected >=5 modal swatch hit zones, got %d", len(swatchHits))
	}
	eff := p.Do(page.Click{Kind: "swatch", ID: swatchHits[2].ID, Index: swatchHits[2].Index, Double: true}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Value: swatchHits[2].ID}) {
		t.Fatalf("expected double-click on swatch %q to confirm it, got %#v", swatchHits[2].ID, eff)
	}
}
