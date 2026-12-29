package config

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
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

func TestConfigEditCellResolvesBoolEnumAndTypedSettingsViaValueView(t *testing.T) {
	cases := []struct {
		name        string
		rec         domain.Record
		wantControl domain.ValueControl
		wantChoices []string
	}{
		{
			name:        "explicit bool",
			rec:         domain.Record{Kind: "setting", ID: "s.bool", Props: map[string]any{"title": "Bool", "valueType": "bool", "value": true}},
			wantControl: domain.ControlToggle,
		},
		{
			name:        "inferred raw bool",
			rec:         domain.Record{Kind: "setting", ID: "s.rawbool", Props: map[string]any{"title": "Raw Bool", "value": true}},
			wantControl: domain.ControlToggle,
		},
		{
			name:        "explicit enum",
			rec:         domain.Record{Kind: "setting", ID: "s.enum", Props: map[string]any{"title": "Enum", "valueType": "enum", "options": []string{"modern", "classic"}, "value": "modern"}},
			wantControl: domain.ControlChoice,
			wantChoices: []string{"modern", "classic"},
		},
		{
			name:        "enum with raw bool value does not toggle",
			rec:         domain.Record{Kind: "setting", ID: "s.enumbool", Props: map[string]any{"title": "Enum Bool", "valueType": "enum", "options": []string{"auto", "true", "false"}, "value": true}},
			wantControl: domain.ControlChoice,
			wantChoices: []string{"auto", "true", "false"},
		},
		{
			name:        "options without valueType still picks",
			rec:         domain.Record{Kind: "setting", ID: "s.opts", Props: map[string]any{"title": "Opts", "options": []string{"ask", "when away"}, "value": "ask"}},
			wantControl: domain.ControlChoice,
			wantChoices: []string{"ask", "when away"},
		},
		{
			name:        "typed int opens form",
			rec:         domain.Record{Kind: "setting", ID: "s.int", Props: map[string]any{"title": "Count", "valueType": "int", "value": 10}},
			wantControl: domain.ControlForm,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := world{byKind: map[string][]domain.Record{"setting": {tc.rec}}}
			p := Spec().New().(*Page)
			p.Do(Tab(3), s) // Settings
			p.Do(page.Command{Name: "cell_right"}, s)
			p.Do(page.Command{Name: "cell_right"}, s) // value column

			spec, view := domain.SettingValueView(tc.rec, nil)
			if got := domain.ResolveControl(spec, view); got != tc.wantControl {
				t.Fatalf("ResolveControl = %q, want %q", got, tc.wantControl)
			}

			fx := p.Do(page.Command{Name: "edit_cell"}, s)
			if len(fx) == 0 {
				t.Fatalf("edit_cell returned no effects")
			}
			switch tc.wantControl {
			case domain.ControlToggle:
				patch, ok := fx[0].(page.Patch)
				if !ok || patch.Props["value"] != false {
					t.Fatalf("expected Patch toggling bool to false, got %#v", fx[0])
				}
			case domain.ControlChoice:
				pick, ok := fx[0].(page.Pick)
				if !ok || len(pick.Choices) != len(tc.wantChoices) {
					t.Fatalf("expected Pick with %v, got %#v", tc.wantChoices, fx[0])
				}
				for i, want := range tc.wantChoices {
					if pick.Choices[i].ID != want {
						t.Fatalf("choice[%d] = %q, want %q", i, pick.Choices[i].ID, want)
					}
				}
			case domain.ControlForm:
				re, ok := fx[0].(page.Reapply)
				if !ok || re.Focus != "value" {
					t.Fatalf("expected Reapply focused on value, got %#v", fx[0])
				}
			}
		})
	}
}
