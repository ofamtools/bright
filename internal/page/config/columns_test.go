package config

import (
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

func TestConfigProfilesColumnsDoNotTruncateAndSupportCellFocusAndResize(t *testing.T) {
	s := world{
		byKind: map[string][]domain.Record{
			"profile": {
				{Kind: "profile", ID: "agy-neon", Props: map[string]any{
					"title": "Antigravity · Neon (high)", "harness": "antigravity", "model": "default", "effort": "high", "permissionMode": "auto",
				}},
				{Kind: "profile", ID: "claude-sonnet", Props: map[string]any{
					"title": "Claude · Sonnet (medium)", "harness": "claude", "model": "sonnet", "effort": "medium", "permissionMode": "auto",
				}},
			},
		},
	}

	p := Spec().New().(*Page)
	p.Do(Tab(4), s) // Profiles
	p.Do(page.Settle{W: 140, H: 20}, s)

	// Default scope is cell, cycling cell -> row -> column -> cell.
	if f := p.Facts(s); f.Extra["scope"] != "cell" || f.Extra["column"] != "title" {
		t.Fatalf("expected default cell scope on title, got %+v", f.Extra)
	}
	p.Do(page.Command{Name: "cycle_scope"}, s)
	if got := p.Facts(s).Extra["scope"]; got != "row" {
		t.Fatalf("after 1st cycle_scope got %q, want row", got)
	}
	p.Do(page.Command{Name: "cycle_scope"}, s)
	if got := p.Facts(s).Extra["scope"]; got != "column" {
		t.Fatalf("after 2nd cycle_scope got %q, want column", got)
	}
	p.Do(page.Command{Name: "cycle_scope"}, s)
	if got := p.Facts(s).Extra["scope"]; got != "cell" {
		t.Fatalf("after 3rd cycle_scope got %q, want cell", got)
	}

	// Render Profiles at 140 cols: full profile titles must NOT be clipped to 20 chars!
	sc := render.NewScreen(140, 20)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 20}, Palette: pal, Live: true}, s)
	var b strings.Builder
	for y := 0; y < 20; y++ {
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
	for _, want := range []string{"Antigravity · Neon (high)", "Claude · Sonnet (medium)"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Profiles table clipped %q:\n%s", want, frame)
		}
	}

	// Cell navigation (< / >) moves across columns without changing tab.
	p.Do(page.Command{Name: "cell_right"}, s)
	if f := p.Facts(s); f.Extra["column"] != "id" || f.Focused.Kind != "profile" {
		t.Fatalf("cell_right got %+v", f.Extra)
	}
	p.Do(page.Command{Name: "toggle_expand_col"}, s)
	if p.Facts(s).Extra["colExpanded"] != "true" {
		t.Fatalf("expected colExpanded=true after E")
	}

	// Direct cell edit (O) on id column opens Reapply focused on id.
	fx := p.Do(page.Command{Name: "edit_cell"}, s)
	if len(fx) != 1 {
		t.Fatalf("edit_cell returned %#v", fx)
	}
	if re, ok := fx[0].(page.Reapply); !ok || re.Focus != "id" {
		t.Fatalf("expected Reapply focused on id, got %#v", fx[0])
	}
}
