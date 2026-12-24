package searchbox

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

type fakeSnap struct {
	page.Snapshot
	modes     []domain.Record
	highlight bool
}

func (f fakeSnap) Latest(kind string, _ int) []domain.Record {
	if kind == "filter_mode" {
		return f.modes
	}
	return nil
}

func (f fakeSnap) Flag(setting string, fallback bool) bool {
	if setting == "ui.filter_highlight" {
		return f.highlight
	}
	return fallback
}

func TestBoxCyclesTargetScopedModes(t *testing.T) {
	b := New()
	s := fakeSnap{highlight: true}

	if got := b.ActiveMode(s, "binding").ID; got != "fuzzy" {
		t.Fatalf("initial mode = %q, want fuzzy", got)
	}
	wantOrder := []string{"substring", "regex", "binding.key", "binding.action", "fuzzy"}
	for _, want := range wantOrder {
		if changed := b.DoForKind(page.Search{Op: OpCycleMode}, s, "binding"); !changed {
			t.Fatalf("cycle-mode must report changed=true")
		}
		if got := b.ActiveMode(s, "binding").ID; got != want {
			t.Fatalf("after cycle got %q, want %q", got, want)
		}
	}

	// Explicit set-mode works too.
	if !b.DoForKind(page.Search{Op: OpSetModePrefix + "binding.key"}, s, "binding") {
		t.Fatal("set-mode must report changed=true")
	}
	if got := b.ActiveMode(s, "binding").ID; got != "binding.key" {
		t.Fatalf("after set-mode got %q, want binding.key", got)
	}
	// Switching to a kind where binding.key does not apply falls back cleanly to fuzzy.
	if got := b.ActiveMode(s, "setting").ID; got != "fuzzy" {
		t.Fatalf("inapplicable mode on setting must resolve to fuzzy, got %q", got)
	}
}

func TestDrawHighlightedUsesNonFocusSemanticTokenAndRespectsOptOut(t *testing.T) {
	sc := render.NewScreen(40, 4)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)

	spans := domain.MatchSpans("ctrl+r", "bind ctrl+r mode", "substring")
	DrawHighlighted(sc, 0, 0, 30, "bind ctrl+r mode", pal.Text, pal.Bg, 0, spans, pal, true)

	// Cells 5..10 ("ctrl+r") must be highlighted with Amber + Underline + Bold, NEVER pal.Focus!
	for x := 5; x < 11; x++ {
		cell := sc.CellAt(x, 0)
		if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
			t.Fatalf("cell %d used forbidden Focus color: %+v", x, cell)
		}
		if cell.FG != pal.Amber || (cell.Attrs&vt.AttrUnderline) == 0 || (cell.Attrs&vt.AttrBold) == 0 {
			t.Fatalf("cell %d expected amber bold+underline highlight, got %+v", x, cell)
		}
	}
	// Non-matched cell 0 ('b') retains base text style.
	if cell := sc.CellAt(0, 0); cell.FG != pal.Text || (cell.Attrs&vt.AttrUnderline) != 0 {
		t.Fatalf("unmatched cell 0 expected plain pal.Text, got %+v", cell)
	}

	// When highlight=false (opt-out), matched cells stay plain pal.Text without underline.
	DrawHighlighted(sc, 0, 1, 30, "bind ctrl+r mode", pal.Text, pal.Bg, 0, spans, pal, false)
	for x := 5; x < 11; x++ {
		cell := sc.CellAt(x, 1)
		if cell.FG != pal.Text || (cell.Attrs&vt.AttrUnderline) != 0 {
			t.Fatalf("opt-out row cell %d should not be highlighted, got %+v", x, cell)
		}
	}
}
