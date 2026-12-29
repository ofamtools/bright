package page

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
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

func TestDrawRightDots(t *testing.T) {
	pal := render.DefaultPalette()
	rec := domain.Record{Kind: "lane", ID: "lane-1"}
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "page", ID: "p1"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Design"},
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "PR #1"},
	}

	unfocusedSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}}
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

// A list with columns keeps the room of its widest strip free, and a dimmed row has dimmed dots.
func TestRightDotsWidthAndMutedDots(t *testing.T) {
	pal := render.DefaultPalette()
	recs := []domain.Record{{Kind: "lane", ID: "a"}, {Kind: "lane", ID: "b"}}
	dots := make([]domain.DotSpec, 5)
	for i := range dots {
		dots[i] = domain.DotSpec{Kind: "pane", Glyph: "▸", Color: "blue", Status: "blocked", Label: "Pane"}
	}
	snap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}}
	for maxW, want := range map[int]int{20: 5, 4: 4, 2: 0} {
		if got := RightDotsWidth(recs, maxW, snap); got != want {
			t.Errorf("RightDotsWidth(max %d) = %d, want %d", maxW, got, want)
		}
	}
	snap.dots = dots[:1]
	if got := RightDotsWidth(recs, 20, snap); got != minRightDots {
		t.Errorf("one dot keeps %d cells free, want %d", got, minRightDots)
	}
	snap.dots, snap.opts.FocusIdx = dots[:2], 1
	scr := render.NewScreen(20, 1)
	scr.BeginFrame(pal.Bg)
	DrawMutedRightDots(scr, 0, 20, 0, recs[0], pal.Bg, pal, snap)
	if got := scr.CellAt(18, 0); got.FG != pal.Muted || got.BG != pal.Bg {
		t.Errorf("a dot of a dimmed row = %+v, want muted on the row", got)
	}
	if got := scr.CellAt(19, 0); got.BG != pal.Focus {
		t.Errorf("the focused dot of a dimmed row = %+v, want the focus color", got)
	}
}

func TestRightDotsStaySingleLineByType(t *testing.T) {
	pal := render.DefaultPalette()
	rec := domain.Record{Kind: "task", ID: "t1"}
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "PR #1"},
		{Ref: domain.Ref{Kind: "page", ID: "p1"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Design"},
		{Ref: domain.Ref{Kind: "page", ID: "p2"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Notes"},
	}
	unfocused := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, ByType: true, MaxDots: 8, FocusIdx: -1}}
	// Compact right-aligned row dots stay on one horizontal line even in by_type layout.
	scr := render.NewScreen(40, 3)
	scr.BeginFrame(pal.Bg)
	if right := DrawRightDots(scr, 10, 36, 0, rec, pal.Bg, pal, unfocused); right != 31 {
		t.Fatalf("DrawRightDots(by_type) right = %d, want 31", right)
	}
	if scr.CellAt(33, 0).Rune != '⌥' || scr.CellAt(34, 0).Rune != '▤' || scr.CellAt(35, 0).Rune != '▤' {
		t.Fatalf("right dots should render all 3 compact dots on row 0")
	}
}
