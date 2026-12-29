package dotstrip

import (
	"bytes"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type dotStubSnapshot struct {
	page.Snapshot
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

func TestRecordRows(t *testing.T) {
	rec := domain.Record{Kind: "lane", ID: "lane-1"}
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "page", ID: "p1"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Design"},
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "PR #1"},
	}

	offSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}}
	if got := RecordRows(rec, offSnap); got != 0 {
		t.Fatalf("RecordRows(off) = %d, want 0", got)
	}

	unfocusedSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}}
	if got := RecordRows(rec, unfocusedSnap); got != 1 {
		t.Fatalf("RecordRows(unfocused) = %d, want 1", got)
	}

	focusedSnap := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: 0}, focused: dots[0], hasFoc: true}
	if got := RecordRows(rec, focusedSnap); got != 2 {
		t.Fatalf("RecordRows(focused) = %d, want 2", got)
	}

	// Options that nobody filled in have no focused dot.
	if got := RecordRows(rec, dotStubSnapshot{opts: render.DotRenderOptions{Style: domain.DotStyleBlocks}}); got != 0 {
		t.Fatalf("RecordRows(no dots, zero focus) = %d, want 0", got)
	}

	dots = []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "PR #1"},
		{Ref: domain.Ref{Kind: "page", ID: "p1"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Design"},
		{Ref: domain.Ref{Kind: "page", ID: "p2"}, Kind: "page", Glyph: "▤", Color: "violet", Label: "Notes"},
	}
	unfocused := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, ByType: true, MaxDots: 8, FocusIdx: -1}}
	if got := RecordRows(rec, unfocused); got != 2 {
		t.Fatalf("RecordRows(by_type, unfocused) = %d, want 2", got)
	}
	focused := dotStubSnapshot{dots: dots, opts: render.DotRenderOptions{Style: domain.DotStyleBlocks, ByType: true, MaxDots: 8, FocusIdx: 1}, focused: dots[1], hasFoc: true}
	if got := RecordRows(rec, focused); got != 3 {
		t.Fatalf("RecordRows(by_type, focused) = %d, want 3 (2 type rows + 1 detail row)", got)
	}
}

func TestDrawByType(t *testing.T) {
	pal := render.DefaultPalette()
	dots := []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pr", ID: "pr1"}, Kind: "pr", Glyph: "⌥", Color: "pink", Status: "open", Label: "Solo PR"},
		{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Glyph: "⊞", Color: "emerald", Label: "Doc 1"},
		{Ref: domain.Ref{Kind: "document", ID: "d2"}, Kind: "document", Glyph: "⊞", Color: "emerald", Label: "Doc 2"},
		{Ref: domain.Ref{Kind: "context", ID: "c1"}, Kind: "context", Glyph: "❖", Color: "cyan", Label: "Ctx 1"},
		{Ref: domain.Ref{Kind: "context", ID: "c2"}, Kind: "context", Glyph: "❖", Color: "cyan", Label: "Ctx 2"},
		{Ref: domain.Ref{Kind: "context", ID: "c3"}, Kind: "context", Glyph: "❖", Color: "cyan", Label: "Ctx 3"},
	}
	opts := render.DotRenderOptions{
		Style:    domain.DotStyleBlocks,
		ByType:   true,
		MaxDots:  2,
		FocusIdx: 2, // second document
		RowBG:    pal.Bg,
	}
	if got := Rows(dots, opts); got != 3 {
		t.Fatalf("Rows(by_type) = %d, want 3", got)
	}

	s := render.NewScreen(32, 4)
	s.BeginFrame(pal.Bg)
	drawn := Draw(s, 0, 0, 30, 4, dots, pal, opts)
	if drawn != 3 {
		t.Fatalf("Draw drew %d rows, want 3", drawn)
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
	s2 := render.NewScreen(32, 2)
	s2.BeginFrame(pal.Bg)
	if got := Draw(s2, 0, 0, 30, 2, dots, pal, opts); got != 2 {
		t.Fatalf("clamped Draw = %d, want 2", got)
	}
	out.Reset()
	_, _, _ = s2.Flush(&out)
	if !strings.Contains(out.String(), "Document") || !strings.Contains(out.String(), "more") {
		t.Fatalf("clamped by_type should keep focused group and show overflow: %q", out.String())
	}
}
