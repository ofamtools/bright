package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/app/visualpick"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/form/visual"
)

func TestGlyphsModalSlashRoutesViaFilterBarTraitMode(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	var picked string
	a.pushDialog(overlayPicker, visualpick.Spec(form.PickVisual{
		Kind:  visual.KindIcon,
		Label: "Icon",
	}, nil), func(res any) {
		if val, ok := visualpick.Picked(res); ok {
			picked = val
		}
	})

	facts := a.currentFacts()
	if !facts.HasMinorMode("minor.trait.filter_bar") || !facts.HasMinorMode("minor.trait.grid") {
		t.Fatalf("glyphs modal facts missing minor.trait.filter_bar / minor.trait.grid: %v", facts.MinorModes)
	}
	if facts.Extra["filterField"] != "true" || facts.Extra["grid2d"] != "true" {
		t.Fatalf("glyphs modal facts missing filterField/grid2d=true: %v", facts.Extra)
	}
	if a.ui.isOverlayInsert() {
		t.Fatal("glyphs modal should start in picker normal navigation mode")
	}

	// 2D grid navigation runs via minor.trait.grid (column-major visual movement, ctrl+p clamps at column top).
	a.HandleKeyForTest(keymap.Key{Name: "l"})
	df, _ := a.dialogFacts()
	col2Top := df.Cursor.At
	if col2Top <= 0 {
		t.Fatalf("expected l to move into column 2, cursor=%d", col2Top)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+p"})
	if df, _ := a.dialogFacts(); df.Cursor.At != col2Top {
		t.Fatalf("ctrl+p at top of column 2 moved to %d, want clamp at %d", df.Cursor.At, col2Top)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+n"})
	if df, _ := a.dialogFacts(); df.Cursor.At != col2Top+1 {
		t.Fatalf("ctrl+n moved to %d, want %d", df.Cursor.At, col2Top+1)
	}
	a.HandleKeyForTest(keymap.Key{Name: "G"})
	if df, _ := a.dialogFacts(); df.Cursor.At != df.Cursor.Size-1 {
		t.Fatalf("G moved to %d, want last index %d", df.Cursor.At, df.Cursor.Size-1)
	}
	a.HandleKeyForTest(keymap.Key{Name: "g"})
	a.HandleKeyForTest(keymap.Key{Name: "g"})
	if df, _ := a.dialogFacts(); df.Cursor.At != 0 {
		t.Fatalf("g g moved to %d, want 0", df.Cursor.At)
	}

	// Typing `/` focuses the centered search field via minor.trait.filter_bar -> ui.page.command(filter).
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	if !a.ui.isOverlayInsert() {
		t.Fatal("expected `/` to focus the glyphs centered search field (overlayInsert=true)")
	}

	for _, r := range "lantern" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	// Exit search focus back to grid navigation while keeping filter active.
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.isOverlayInsert() {
		t.Fatal("expected enter to leave search focus back to grid")
	}
	// Confirm picked glyph from filtered grid.
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if picked != "🏮" {
		t.Fatalf("expected picked glyph 🏮, got %q", picked)
	}
}
