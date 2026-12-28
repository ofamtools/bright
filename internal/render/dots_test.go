package render

import (
	"bytes"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/vt"
)

func TestDrawDotStripLoading(t *testing.T) {
	s := NewScreen(32, 1)
	pal := DefaultPalette()
	s.BeginFrame(pal.Bg)
	opts := DotRenderOptions{Loading: true, RowBG: pal.Bg}
	DrawDotStrip(s, 0, 0, 32, []domain.DotSpec{{Glyph: "X"}}, pal, opts)
	var out bytes.Buffer
	if _, _, err := s.Flush(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "··· loading dots") || strings.Contains(out.String(), "X") {
		t.Fatalf("loading row: %q", out.String())
	}
}

func TestDrawDotStripCompactIconsNoBgNoGapsUnlessEmphasizedOrFocused(t *testing.T) {
	s := NewScreen(24, 1)
	pal := DefaultPalette()
	rowBG := pal.Surface
	s.BeginFrame(rowBG)

	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Glyph: "⊞", Color: "emerald", Label: "Doc"},
		{Ref: domain.Ref{Kind: "pane", ID: "p1"}, Kind: "pane", Glyph: "▸", Color: "cyan", Status: "running", Label: "Agent"},
		{Ref: domain.Ref{Kind: "question", ID: "q1"}, Kind: "question", Glyph: "?", Color: "amber", Status: "needs_input", Label: "Needs You"},
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "magenta", Status: "open", Label: "PR"},
	}

	endX := DrawDotStrip(s, 2, 0, 20, dots, pal, DotRenderOptions{
		Style:    domain.DotStyleBlocks,
		MaxDots:  8,
		FocusIdx: 3,
		RowBG:    rowBG,
	})
	// 4 adjacent 1-cell icons with zero gaps => endX == 2 + 4 == 6.
	if endX != 6 {
		t.Fatalf("endX = %d, want 6 (4 tight 1-cell icons with zero space gaps)", endX)
	}

	// Cell 2: plain document -> foreground color, ambient rowBG (no filled bg).
	c0 := s.CellAt(2, 0)
	if c0.Rune != '⊞' || c0.FG != pal.DotBlockBg("", "emerald") || c0.BG != rowBG {
		t.Fatalf("dot 0 (plain) = %+v, want glyph=⊞ fg=emerald bg=rowBG", c0)
	}
	// Cell 3: running pane -> foreground status color, ambient rowBG (no filled bg).
	c1 := s.CellAt(3, 0)
	if c1.Rune != '▸' || c1.FG != pal.DotBlockBg("running", "cyan") || c1.BG != rowBG {
		t.Fatalf("dot 1 (running) = %+v, want glyph=▸ fg=running bg=rowBG", c1)
	}
	// Cell 4: needs_input question -> emphasized filled bg!
	c2 := s.CellAt(4, 0)
	if c2.Rune != '?' || c2.FG != pal.Bg || c2.BG != pal.DotBlockBg("needs_input", "amber") {
		t.Fatalf("dot 2 (needs_input) = %+v, want glyph=? fg=pal.Bg bg=needs_input", c2)
	}
	// Cell 5: focused PR -> exclusive pal.Focus bg!
	c3 := s.CellAt(5, 0)
	if c3.Rune != '⌥' || c3.FG != pal.Bg || c3.BG != pal.Focus || c3.Attrs&vt.AttrBold == 0 {
		t.Fatalf("dot 3 (focused) = %+v, want glyph=⌥ fg=pal.Bg bg=pal.Focus bold", c3)
	}
}

func TestDrawDotStripPillBlocksOptOut(t *testing.T) {
	s := NewScreen(24, 1)
	pal := DefaultPalette()
	s.BeginFrame(pal.Bg)

	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Glyph: "⊞", Color: "emerald", Label: "Doc"},
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "magenta", Label: "PR"},
	}

	endX := DrawDotStrip(s, 1, 0, 20, dots, pal, DotRenderOptions{
		Style:      domain.DotStyleBlocks,
		PillBlocks: true,
		MaxDots:    8,
		FocusIdx:   -1,
		RowBG:      pal.Bg,
	})
	// Legacy 3-cell pills + 1-cell gap => 3 + 1 + 3 = 7 cells -> endX = 1 + 7 = 8.
	if endX != 8 {
		t.Fatalf("pill blocks endX = %d, want 8", endX)
	}
	if s.CellAt(1, 0).Rune != ' ' || s.CellAt(2, 0).Rune != '⊞' || s.CellAt(3, 0).Rune != ' ' || s.CellAt(2, 0).BG != pal.DotBlockBg("", "emerald") {
		t.Fatalf("legacy pill block 0 unexpected: %+v %+v %+v", s.CellAt(1, 0), s.CellAt(2, 0), s.CellAt(3, 0))
	}
	if s.CellAt(4, 0).Rune != ' ' || s.CellAt(4, 0).BG != pal.Bg {
		t.Fatalf("legacy pill gap cell unexpected: %+v", s.CellAt(4, 0))
	}
}

func TestDotStripWidthMatchesDrawnWidth(t *testing.T) {
	pal := DefaultPalette()
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "page", ID: "p1"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Plan Page"},
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "Feature PR"},
		{Ref: domain.Ref{Kind: "link", ID: "l1"}, Kind: "link", Glyph: "↗", Color: "cyan", Label: "Spec URL"},
	}
	for _, tc := range []struct {
		name string
		opts DotRenderOptions
		maxW int
	}{
		{"compact", DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1, RowBG: pal.Bg}, 20},
		{"compact-overflow", DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 2, FocusIdx: -1, RowBG: pal.Bg}, 10},
		{"pill-blocks", DotRenderOptions{Style: domain.DotStyleBlocks, PillBlocks: true, MaxDots: 8, FocusIdx: 1, RowBG: pal.Bg}, 20},
		{"labels", DotRenderOptions{Style: domain.DotStyleLabels, MaxDots: 8, FocusIdx: 0, RowBG: pal.Bg}, 40},
		{"off", DotRenderOptions{Style: domain.DotStyleOff, MaxDots: 8, FocusIdx: -1, RowBG: pal.Bg}, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScreen(tc.maxW+4, 1)
			s.BeginFrame(pal.Bg)
			want := DotStripWidth(dots, tc.maxW, tc.opts)
			endX := DrawDotStrip(s, 0, 0, tc.maxW, dots, pal, tc.opts)
			if endX != want {
				t.Fatalf("DotStripWidth = %d, DrawDotStrip endX = %d", want, endX)
			}
		})
	}
}

func TestDrawDotStripLinesByType(t *testing.T) {
	pal := DefaultPalette()
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "Solo PR"},
		{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Glyph: "⊞", Color: "emerald", Label: "Doc 1"},
		{Ref: domain.Ref{Kind: "document", ID: "d2"}, Kind: "document", Glyph: "⊞", Color: "emerald", Label: "Doc 2"},
		{Ref: domain.Ref{Kind: "context", ID: "c1"}, Kind: "context", Glyph: "❖", Color: "cyan", Label: "Ctx 1"},
		{Ref: domain.Ref{Kind: "context", ID: "c2"}, Kind: "context", Glyph: "❖", Color: "cyan", Label: "Ctx 2"},
		{Ref: domain.Ref{Kind: "context", ID: "c3"}, Kind: "context", Glyph: "❖", Color: "cyan", Label: "Ctx 3"},
	}
	opts := DotRenderOptions{
		Style:    domain.DotStyleBlocks,
		Layout:   domain.DotLayoutByType,
		MaxDots:  2,
		FocusIdx: 2, // second document
		RowBG:    pal.Bg,
	}
	if got := DotStripRows(dots, opts); got != 3 {
		t.Fatalf("DotStripRows(by_type) = %d, want 3", got)
	}

	s := NewScreen(32, 4)
	s.BeginFrame(pal.Bg)
	drawn := DrawDotStripLines(s, 0, 0, 30, 4, dots, pal, opts)
	if drawn != 3 {
		t.Fatalf("DrawDotStripLines drew %d rows, want 3", drawn)
	}
	var out bytes.Buffer
	if _, _, err := s.Flush(&out); err != nil {
		t.Fatal(err)
	}
	txt := out.String()
	for _, want := range []string{"PR", "Document", "Context", "+1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("by_type render missing %q:\n%q", want, txt)
		}
	}
	// Label column width is len("Document") = 8, gap = 2 -> dots start at x = 10.
	// Row 1 has Document dots at x=10 (unfocused) and x=11 (focused with pal.Focus bg).
	if c := s.CellAt(11, 1); c.Rune != '⊞' || c.BG != pal.Focus || c.FG != pal.Bg {
		t.Fatalf("focused doc dot at (11,1) = %+v, want ⊞ on pal.Focus", c)
	}
	// Row 1 label "Document" is highlighted bold pal.Text when its group holds focus.
	if c := s.CellAt(0, 1); c.Rune != 'D' || c.FG != pal.Text || c.Attrs&vt.AttrBold == 0 {
		t.Fatalf("focused group label cell = %+v, want bold pal.Text", c)
	}

	// Clamping to maxRows=2 keeps the focused group visible and draws overflow line.
	s2 := NewScreen(32, 2)
	s2.BeginFrame(pal.Bg)
	if got := DrawDotStripLines(s2, 0, 0, 30, 2, dots, pal, opts); got != 2 {
		t.Fatalf("clamped DrawDotStripLines = %d, want 2", got)
	}
	out.Reset()
	_, _, _ = s2.Flush(&out)
	if !strings.Contains(out.String(), "Document") || !strings.Contains(out.String(), "more") {
		t.Fatalf("clamped by_type should keep focused group and show overflow: %q", out.String())
	}
}
