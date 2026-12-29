package colorpick

import (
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
