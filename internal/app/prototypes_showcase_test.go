package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestPrototypeShowcaseModelSwitchingAndLiveFlow(t *testing.T) {
	h := newPrototypesUI(t)

	// Initial state: Neon · Agent TUI (Alpha) with component count, summary, and clear hints.
	h.wantScreen(
		"Gemini 4 Neon",
		"Alpha",
		"2 templates",
		"Thesis of Alpha",
		"TEMPLATES",
		"enter",
		"live",
		"reset",
		"fullscreen",
	)

	// Component selection via j/k.
	h.press("j")
	h.wantScreen("Type into Alpha Form.", "2/2")
	h.press("k")
	h.wantScreen("Type into Alpha Page.", "1/2")

	// Model tab switching via L/H cycles through all registered models.
	models := proto.Models()
	for i := 1; i < len(models); i++ {
		h.press("L")
		if !strings.HasPrefix(h.a.prototypes.label(), models[i].Label) {
			t.Fatalf("after %d L presses: label=%q, want prefix %q", i, h.a.prototypes.label(), models[i].Label)
		}
	}
	for i := len(models) - 2; i >= 0; i-- {
		h.press("H")
		if !strings.HasPrefix(h.a.prototypes.label(), models[i].Label) {
			t.Fatalf("after H back to %d: label=%q, want prefix %q", i, h.a.prototypes.label(), models[i].Label)
		}
	}

	// Enter live mode, type into stage, exit via ctrl+g, reset via r.
	h.press("enter")
	if !h.a.prototypeLive() {
		t.Fatal("expected enter to activate live mode")
	}
	h.wantScreen("● LIVE", "ctrl+g", "exit")
	h.text("hi")
	h.wantScreen("text=hi;")
	h.press("ctrl+g")
	if h.a.prototypeLive() {
		t.Fatal("expected ctrl+g to exit live mode")
	}
	h.wantScreen("BROWSE", "text=hi;")
	h.press("r")
	h.wantScreen("text=;")

	// Fullscreen toggle hides sidebar & inspector, then restores them.
	h.press("f")
	if !h.a.prototypeFullStage() {
		t.Fatal("expected f to enable fullscreen stage")
	}
	scr := h.screen()
	if strings.Contains(scr, "TEMPLATES") || strings.Contains(scr, "INSPECTOR") {
		t.Fatalf("fullscreen stage should hide sidebar and inspector:\n%s", scr)
	}
	h.wantScreen("exit full")
	h.press("f")
	if h.a.prototypeFullStage() {
		t.Fatal("expected second f to exit fullscreen stage")
	}
	h.wantScreen("TEMPLATES", "INSPECTOR")
}

func TestPrototypeShowcaseFilePickerAlternatives(t *testing.T) {
	h := newPrototypesUI(t)

	// Step backwards one skill tab (`h`) to reach the File Picker showcase tab.
	h.press("h")
	h.wantScreen(
		"File Picker",
		"Switchable File Picker Templates",
		"5 templates",
		"1 · Miller Columns",
		"2 · Telescope Split",
		"3 · Tree + Inspector",
		"4 · Dual Commander",
		"5 · Spatial Grid",
		"g f",
	)

	// Enter live mode on Miller Columns, move cursor, mark file, switch to Spatial Grid (`5`),
	// verify state carries over, then exit live mode with ctrl+g and reset with r.
	h.press("enter", "j", "space", "5")
	h.wantScreen("● LIVE", "Layout: Spatial Grid", "Marked: 1")
	h.press("ctrl+g")
	if h.a.prototypeLive() {
		t.Fatal("expected ctrl+g to exit live file picker showcase")
	}
	h.wantScreen("BROWSE", "Layout: Spatial Grid", "Marked: 1")
	h.press("r")
	h.wantScreen("Layout: Miller Columns", "Marked: 0")
}

func TestPrototypeShowcaseRichThemeOptOut(t *testing.T) {
	h := newPrototypesUI(t)
	pal := render.DefaultPalette()

	// Default rich theme is enabled when ui.prototypes_rich_theme is unset (true).
	if !h.a.ui.settingBool("ui.prototypes_rich_theme", true) {
		t.Fatal("expected ui.prototypes_rich_theme to default to true")
	}
	h.wantScreen("◆ ", "TEMPLATES", "2 templates")

	// Distinct semantic accents per model in rich mode.
	wantAccents := map[string]vt.Color{
		"neon":   pal.Cyan,
		"astra":  pal.Emerald,
		"opus":   pal.Violet,
		"fable":  pal.Amber,
		"sonnet": pal.Rose,
	}
	for id, want := range wantAccents {
		if got := prototypeModelAccent(id, pal, true); got != want {
			t.Errorf("rich accent for %q = %v, want %v", id, got, want)
		}
		if got := prototypeModelAccent(id, pal, false); got != pal.Accent {
			t.Errorf("opt-out accent for %q = %v, want pal.Accent %v", id, got, pal.Accent)
		}
	}

	// Opt out via ui.prototypes_rich_theme=false and confirm restrained classic chrome.
	if _, err := h.st.Upsert(context.Background(), "setting", "ui.prototypes_rich_theme", map[string]any{"value": false}); err != nil {
		t.Fatalf("upsert setting: %v", err)
	}
	h.a.refreshCacheIfNeeded()
	if h.a.ui.settingBool("ui.prototypes_rich_theme", true) {
		t.Fatal("expected ui.prototypes_rich_theme=false after upsert")
	}
	_, scr, _ := strings.Cut(h.screen(), "\n") // the top row has a ◆ for new decisions
	if strings.Contains(scr, "◆ ") || strings.Contains(scr, "TEMPLATES") {
		t.Fatalf("rich chrome still visible with ui.prototypes_rich_theme=false:\n%s", scr)
	}
	h.wantScreen("Alpha", "Thesis of Alpha", "BROWSE", "Type into Alpha Page.")
}

func TestPrototypeShowcaseExclusiveFocusColorCompliance(t *testing.T) {
	pal := render.DefaultPalette()

	// 1. No model accent or kind badge color may ever collide with pal.Focus or pal.FocusBg.
	for _, m := range proto.Models() {
		for _, rich := range []bool{true, false} {
			c := prototypeModelAccent(m.ID, pal, rich)
			if c == pal.Focus || c == pal.FocusBg {
				t.Fatalf("model %q (rich=%v) accent %v collides with exclusive focus colors", m.ID, rich, c)
			}
		}
	}
	for _, k := range proto.Kinds() {
		for _, rich := range []bool{true, false} {
			c := prototypeKindColor(k, pal, rich)
			if c == pal.Focus || c == pal.FocusBg {
				t.Fatalf("kind %q (rich=%v) color %v collides with exclusive focus colors", k, rich, c)
			}
		}
	}

	// 2. Cell-level audit across all model tabs and both browse & live states:
	//    - Tab rows (y=0, y=1) and caption/divider rows NEVER use pal.Focus or pal.FocusBg.
	//    - Browse-mode stage NEVER uses pal.Focus or pal.FocusBg.
	//    - Unfocused sidebar (live=true or browsing=false) NEVER uses pal.Focus or pal.FocusBg.
	p := newPrototypesPage(fakePrototypes())
	scr := render.NewScreen(140, 36)
	rect := render.Rect{X: 0, Y: 0, W: 140, H: 36}

	assertNoFocusInRect := func(label string, box render.Rect) {
		t.Helper()
		for y := box.Y; y < box.Y+box.H; y++ {
			for x := box.X; x < box.X+box.W; x++ {
				cell := scr.CellAt(x, y)
				if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.FG == pal.FocusBg || cell.BG == pal.FocusBg {
					t.Fatalf("%s leaked exclusive focus color at (%d,%d): rune=%q fg=%v bg=%v", label, x, y, cell.Rune, cell.FG, cell.BG)
				}
			}
		}
	}

	for mi := range proto.Models() {
		p.modelIdx = mi
		for _, skillIdx := range []int{0, len(prototypeSkills()) - 1} {
			p.skillIdx = skillIdx
			for _, rich := range []bool{true, false} {
				headerH := 2
				if p.shelf() != nil {
					headerH = 3
					if rich {
						headerH = 5
					}
				} else if rich {
					headerH = 3
				}

				// Browse mode, unfocused (e.g. Tasks modal open): zero focus color anywhere on page!
				scr.BeginFrame(pal.Bg)
				p.draw(scr, rect, pal, false, false, rich)
				assertNoFocusInRect("unfocused page", rect)

				// Browse mode, list focused: tab chrome and stage have zero focus color!
				scr.BeginFrame(pal.Bg)
				p.draw(scr, rect, pal, false, true, rich)
				assertNoFocusInRect("browse tab/caption chrome", render.Rect{X: 0, Y: 0, W: rect.W, H: headerH})
				assertNoFocusInRect("browse stage", render.Rect{X: prototypeListW, Y: headerH, W: rect.W - prototypeListW, H: rect.H - headerH})

				// Live mode: tab chrome and left sidebar have zero focus color!
				if p.slot() != nil {
					scr.BeginFrame(pal.Bg)
					p.draw(scr, rect, pal, true, true, rich)
					assertNoFocusInRect("live tab/caption chrome", render.Rect{X: 0, Y: 0, W: rect.W, H: headerH})
					assertNoFocusInRect("live unfocused sidebar", render.Rect{X: 0, Y: headerH, W: prototypeListW, H: rect.H - headerH})
				}
			}
		}
	}
}
