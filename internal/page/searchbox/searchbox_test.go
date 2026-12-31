package searchbox

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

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

func TestExactFindsAWholeSecondText(t *testing.T) {
	m := domain.CompileFilterMode(domain.FilterModeSpec{ID: "exact", MatchType: "exact"}, "haiku")
	if !Matches(m, "haiku", "A call", "done", "haiku") || Matches(m, "haiku", "A call", "haiku 4") {
		t.Error("exact has to be all of one of the texts")
	}
}

func TestLeadingSlashInFilter(t *testing.T) {
	box := New()
	if box.Do(page.Search{Rune: '/'}) || box.Text() != "" {
		t.Fatal("repeated search opener changed the filter")
	}
	for _, r := range `\/tmp/file` {
		box.Do(page.Search{Rune: r})
	}
	if got := box.Facts(); got.Text != "/tmp/file" || got.Caret != len("/tmp/file") {
		t.Fatalf("escaped leading slash and embedded slash: %+v", got)
	}
}
