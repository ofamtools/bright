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
	if !facts.HasMinorMode("minor.trait.filter_bar") {
		t.Fatalf("glyphs modal facts missing minor.trait.filter_bar: %v", facts.MinorModes)
	}
	if facts.Extra["filterField"] != "true" {
		t.Fatalf("glyphs modal facts missing filterField=true: %v", facts.Extra)
	}
	if a.ui.isOverlayInsert() {
		t.Fatal("glyphs modal should start in picker normal navigation mode")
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
