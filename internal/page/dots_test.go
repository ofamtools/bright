package page

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/render"
)

type dotStubSnapshot struct {
	Snapshot
	dots    []domain.DotSpec
	opts    render.DotRenderOptions
	focused domain.DotSpec
	hasFoc  bool
}

func (d dotStubSnapshot) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return d.dots, d.opts
}

func (d dotStubSnapshot) FocusedDot() (domain.DotSpec, bool) {
	return d.focused, d.hasFoc
}

func TestDotRowsAndDrawRightDots(t *testing.T) {
	pal := render.DefaultPalette()
	rec := domain.Record{Kind: "lane", ID: "lane-1"}
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "page", ID: "p1"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Design"},
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "PR #1"},
	}

	offSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}}
	if got := DotRows(rec, offSnap); got != 0 {
		t.Fatalf("DotRows(off) = %d, want 0", got)
	}

	unfocusedSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}}
	if got := DotRows(rec, unfocusedSnap); got != 1 {
		t.Fatalf("DotRows(unfocused) = %d, want 1", got)
	}

	focusedSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: 0}, focused: dots[0], hasFoc: true}
	if got := DotRows(rec, focusedSnap); got != 2 {
		t.Fatalf("DotRows(focused) = %d, want 2", got)
	}

	// Options that nobody filled in have no focused dot.
	if got := DotRows(rec, dotStubSnapshot{opts: render.DotRenderOptions{Style: domain.DotStyleBlocks}}); got != 0 {
		t.Fatalf("DotRows(no dots, zero focus) = %d, want 0", got)
	}

	scr := render.NewScreen(40, 2)
	scr.BeginFrame(pal.Bg)
	newRight := DrawRightDots(scr, 10, 36, 0, rec, pal.Bg, pal, unfocusedSnap)
	// Two compact 1-cell dots occupy columns 34 and 35 -> newRight = 34 - 2 = 32.
	if newRight != 32 {
		t.Fatalf("DrawRightDots right = %d, want 32", newRight)
	}
	if scr.CellAt(34, 0).Rune != '▤' || scr.CellAt(35, 0).Rune != '⌥' {
		t.Fatalf("expected drawn dots at cols 34..35, got %q %q", scr.CellAt(34, 0).Rune, scr.CellAt(35, 0).Rune)
	}
	// Tight space leaves rightX unchanged and draws nothing.
	if got := DrawRightDots(scr, 34, 36, 0, rec, pal.Bg, pal, unfocusedSnap); got != 36 {
		t.Fatalf("DrawRightDots tight space = %d, want 36", got)
	}
}
