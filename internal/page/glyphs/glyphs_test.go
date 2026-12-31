package glyphs

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestGlyphPickerNavigationFilterAndDraw(t *testing.T) {
	p := Spec(Ask{Title: "Icon", Current: "◈"}).New()
	p.Do(page.Settle{W: 84, H: 24}, nil)

	sc := render.NewScreen(84, 24)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 84, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)

	p.Do(page.Command{Name: "filter"}, nil)
	for _, r := range "branch" {
		p.Do(page.Type{Rune: r}, nil)
	}
	p.Do(page.Command{Name: "normal"}, nil)
	eff := p.Do(page.Command{Name: "confirm"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Glyph: "⎇"}) {
		t.Fatalf("expected branch glyph ⎇, got %#v", eff)
	}

	// Category tab switching and custom glyph input.
	p2 := Spec(Ask{Title: "Icon"}).New()
	p2.Do(page.Command{Name: "next_cat"}, nil)
	p2.Do(page.Command{Name: "custom"}, nil)
	p2.Do(page.Type{Rune: 'Ω'}, nil)
	eff = p2.Do(page.Command{Name: "confirm_custom"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Glyph: "Ω"}) {
		t.Fatalf("expected custom glyph Ω, got %#v", eff)
	}
}

func TestConfirmWithoutAMatchKeepsThePickerOpen(t *testing.T) {
	p := Spec(Ask{Title: "Icon"}).New()
	p.Do(page.Settle{W: 84, H: 24}, nil)
	p.Do(page.Command{Name: "filter"}, nil)
	p.Do(page.ReplaceText{Text: "bracnh"}, nil)
	p.Do(page.Command{Name: "normal"}, nil)
	if eff := p.Do(page.Command{Name: "confirm"}, nil); len(eff) != 0 {
		t.Fatalf("the filter text must not become the icon, got %#v", eff)
	}
}

func TestGlyphPickerSortsVerticallyAndCtrlPMovesVisuallyUp(t *testing.T) {
	pg := Spec(Ask{Title: "Icon"}).New().(*Page)
	pg.Do(page.Settle{W: 100, H: 24}, nil)
	items := pg.filtered(nil)
	if len(items) < 10 {
		t.Fatalf("expected >=10 glyphs, got %d", len(items))
	}
	// Filtered items must be sorted alphabetically so column-major layout reads A-Z vertically.
	for i := 1; i < len(items); i++ {
		if items[i-1].Name > items[i].Name {
			t.Fatalf("items not sorted alphabetically at %d: %q > %q", i, items[i-1].Name, items[i].Name)
		}
	}
	totalRows := pg.totalGridRows(len(items))
	// Start at (col=0, row=0). Move right -> (col=1, row=0) = index totalRows.
	pg.Do(page.Command{Name: "right"}, nil)
	if pg.cursor != totalRows {
		t.Fatalf("after right: cursor = %d, want %d (col 1 row 0)", pg.cursor, totalRows)
	}
	// Move down -> (col=1, row=1) = totalRows + 1.
	pg.Do(page.Command{Name: "down"}, nil)
	if pg.cursor != totalRows+1 {
		t.Fatalf("after down: cursor = %d, want %d (col 1 row 1)", pg.cursor, totalRows+1)
	}
	// Enter filter mode and press ctrl+p (Edit{Op:"previous"}): must move visually UP to (col=1, row=0).
	pg.Do(page.Command{Name: "filter"}, nil)
	pg.Do(page.Edit{Op: "previous"}, nil)
	if pg.cursor != totalRows {
		t.Fatalf("ctrl+p must move visually up to %d, got %d", totalRows, pg.cursor)
	}
	// Pressing ctrl+p again at row 0 of col 1 stays at row 0 of col 1 (visual clamp, never jumps to bottom of col 0).
	pg.Do(page.Edit{Op: "previous"}, nil)
	if pg.cursor != totalRows {
		t.Fatalf("ctrl+p at top of col 1 must clamp at %d, got %d", totalRows, pg.cursor)
	}
}

func TestCtrlPAndCtrlNMoveVisuallyInNormalMode(t *testing.T) {
	pg := Spec(Ask{Title: "Icon"}).New().(*Page)
	pg.Do(page.Settle{W: 100, H: 24}, nil)
	press := func(name string) {
		t.Helper()
		for _, k := range keys() {
			if k.Name == name && k.Mode == "normal" {
				pg.Do(k.Intent, nil)
				return
			}
		}
		t.Fatalf("%s has no key in normal mode", name)
	}
	press("l")
	top := pg.cursor
	press("ctrl+p")
	if pg.cursor != top {
		t.Fatalf("ctrl+p at the top of column 2 went to %d, want %d", pg.cursor, top)
	}
	press("ctrl+n")
	if pg.cursor != top+1 {
		t.Fatalf("ctrl+n went to %d, want %d", pg.cursor, top+1)
	}
}

func TestPickerOpensOnTheCurrentGlyph(t *testing.T) {
	for _, cur := range []string{Known[0].Symbol, Known[len(Known)-1].Symbol, "my-own"} {
		pg := Spec(Ask{Current: cur}).New().(*Page)
		pg.Do(page.Settle{W: 100, H: 24}, nil)
		if got := pg.filtered(nil)[pg.cursor].Symbol; got != cur {
			t.Errorf("opened on %q, want %q", got, cur)
		}
	}
}

func TestGlyphPickerDeclarativeTabsGridPreviewAndClickHits(t *testing.T) {
	pg := Spec(Ask{Title: "Icon", Current: "◈"}).New().(*Page)
	pg.Do(page.Settle{W: 96, H: 24}, nil)

	before := *pg
	sc := render.NewScreen(96, 24)
	pg.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 96, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)
	if pg.cursor != before.cursor || pg.topRow != before.topRow || pg.cols != before.cols || pg.catIdx != before.catIdx {
		t.Fatal("Draw mutated glyphs page state")
	}

	var b strings.Builder
	for y := range 24 {
		for x := range 96 {
			if r := sc.CellAt(x, y).Rune; r != 0 {
				b.WriteRune(r)
			}
		}
		b.WriteByte('\n')
	}
	text := b.String()
	for _, want := range []string{"All", "Shapes", "Status", "Navigation", "Code & Dev", "Objects", "Sample Noun"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected rendered glyphs picker to contain %q\n%s", want, text)
		}
	}

	var catHits, glyphHits []render.HitZone
	seen := map[render.HitZone]bool{}
	for y := range 24 {
		for x := range 96 {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope != "modal" || seen[z] {
					continue
				}
				seen[z] = true
				if z.Kind == "cat" {
					catHits = append(catHits, z)
				} else if z.Kind == "glyph" {
					glyphHits = append(glyphHits, z)
				}
			}
		}
	}
	if len(catHits) != len(Categories) {
		t.Fatalf("expected %d modal category tab hits, got %d", len(Categories), len(catHits))
	}
	if len(glyphHits) < 8 {
		t.Fatalf("expected >=8 modal glyph cell hits, got %d", len(glyphHits))
	}

	// Click category tab "Code & Dev" (index 4).
	pg.Do(page.Click{Kind: "cat", ID: "4"}, nil)
	if pg.catIdx != 4 {
		t.Fatalf("after clicking category tab 4, catIdx = %d", pg.catIdx)
	}
	// Redraw and double-click the first glyph cell in "Code & Dev".
	sc2 := render.NewScreen(96, 24)
	pg.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 96, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)
	var first render.HitZone
findFirst:
	for y := range 24 {
		for x := range 96 {
			for _, z := range sc2.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "glyph" {
					first = z
					break findFirst
				}
			}
		}
	}
	if first.ID == "" {
		t.Fatal("expected at least one glyph hit zone in Code & Dev category")
	}
	eff := pg.Do(page.Click{Kind: "glyph", ID: first.ID, Index: first.Index, Double: true}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Glyph: first.ID}) {
		t.Fatalf("expected double-click on glyph %q to confirm it, got %#v", first.ID, eff)
	}
}
