package glyphs

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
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
	sp := Spec(Ask{Title: "Icon"})
	if sp.KeysFirst {
		t.Fatal("glyphs Spec must not set KeysFirst")
	}
	pg := sp.New().(*Page)
	pg.Do(page.Settle{W: 100, H: 24}, nil)
	pg.Do(page.Command{Name: "grid_right"}, nil)
	top := pg.cursor
	pg.Do(page.Command{Name: "grid_up"}, nil)
	if pg.cursor != top {
		t.Fatalf("grid_up at the top of column 2 went to %d, want %d", pg.cursor, top)
	}
	pg.Do(page.Command{Name: "grid_down"}, nil)
	if pg.cursor != top+1 {
		t.Fatalf("grid_down went to %d, want %d", pg.cursor, top+1)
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

type flagSnap struct {
	page.Snapshot
	flags map[string]bool
}

func (f flagSnap) Flag(setting string, fallback bool) bool {
	if v, ok := f.flags[setting]; ok {
		return v
	}
	return fallback
}

func (f flagSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(nil, "")
}

func TestGlyphCatalogLargeAndTerminalSafe(t *testing.T) {
	if len(Known) < 400 {
		t.Fatalf("expected >=400 curated glyphs+emojis, got %d", len(Known))
	}
	validCats := map[string]bool{}
	for _, c := range Categories {
		if c != "All" {
			validCats[c] = true
		}
	}
	seen := map[string]bool{}
	emojiCount, glyphCount := 0, 0
	for _, g := range Known {
		if g.Symbol == "" || g.Name == "" || g.Keywords == "" {
			t.Errorf("incomplete glyph entry: %+v", g)
		}
		if !validCats[g.Category] {
			t.Errorf("glyph %q has unknown category %q", g.Name, g.Category)
		}
		if seen[g.Symbol] {
			t.Errorf("duplicate symbol %q (%s)", g.Symbol, g.Name)
		}
		seen[g.Symbol] = true
		if rc := utf8.RuneCountInString(g.Symbol); rc != 1 {
			t.Errorf("glyph %q (%s) must be single-rune for terminal safety, got %d runes", g.Symbol, g.Name, rc)
		}
		w := runewidth.StringWidth(g.Symbol)
		if w < 1 || w > 2 {
			t.Errorf("glyph %q (%s) has unsafe terminal width %d", g.Symbol, g.Name, w)
		}
		r, _ := utf8.DecodeRuneInString(g.Symbol)
		if strings.HasPrefix(g.Category, "Emoji") || r >= 0x1F300 {
			emojiCount++
		} else {
			glyphCount++
		}
	}
	if emojiCount < 250 {
		t.Fatalf("expected >=250 emojis, got %d", emojiCount)
	}
	if glyphCount < 150 {
		t.Fatalf("expected >=150 Unicode glyphs, got %d", glyphCount)
	}

	// Verify global Google-style search finds emojis and glyphs even when starting on another category.
	for _, tc := range []struct {
		query, want string
	}{
		{"rocket", "🚀"},
		{"lantern", "🏮"},
		{"mabuchii", "🏮"},
		{"branch", "⎇"},
	} {
		pg := Spec(Ask{Title: "Icon"}).New().(*Page)
		pg.Do(page.Settle{W: 96, H: 24}, nil)
		pg.Do(page.Click{Kind: "cat", ID: "1"}, nil) // start on Shapes
		pg.Do(page.Command{Name: "filter"}, nil)
		for _, r := range tc.query {
			pg.Do(page.Type{Rune: r}, nil)
		}
		matches := pg.filtered(nil)
		if !slices.ContainsFunc(matches, func(g Glyph) bool { return g.Symbol == tc.want }) {
			t.Errorf("query %q did not find %q (matches=%d)", tc.query, tc.want, len(matches))
		}
	}
}

func TestCenteredGoogleStyleSearchBarInteractionsAndOptOut(t *testing.T) {
	pg := Spec(Ask{Title: "Icon"}).New().(*Page)
	pg.Do(page.Settle{W: 100, H: 26}, nil)

	// 1. Default: centered Google-style rounded search box renders horizontally centered.
	sc := render.NewScreen(100, 26)
	pg.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 26}, Palette: render.DefaultPalette(), Live: true}, nil)
	searchZone, ok := sc.FindHit("modal", "search", "focus", 0)
	if !ok {
		t.Fatal("expected centered search box hit zone")
	}
	if searchZone.Rect.H != 3 {
		t.Fatalf("centered search box height = %d, want 3", searchZone.Rect.H)
	}
	if searchZone.Rect.X <= 8 || searchZone.Rect.X+searchZone.Rect.W >= 92 {
		t.Fatalf("expected search box centered horizontally, got rect %+v in W=100", searchZone.Rect)
	}
	if got := sc.CellAt(searchZone.Rect.X, searchZone.Rect.Y).Rune; got != '╭' {
		t.Fatalf("search box top-left corner = %q, want '╭'", got)
	}

	// 2. Click inside centered search box -> focuses it; typing filters live & shows clickable `×`.
	pg.Do(page.Click{Kind: "search", ID: "focus"}, nil)
	if !pg.Facts(nil).Editing {
		t.Fatal("clicking search box must focus it (Editing=true)")
	}
	for _, r := range "lantern" {
		pg.Do(page.Type{Rune: r}, nil)
	}
	sc2 := render.NewScreen(100, 26)
	pg.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 100, H: 26}, Palette: render.DefaultPalette(), Live: true}, nil)
	if _, hasClear := sc2.FindHit("modal", "search_clear", "clear", 0); !hasClear {
		t.Fatal("expected clickable search_clear (×) hit zone when query is non-empty")
	}
	if got := pg.filtered(nil); len(got) == 0 || got[0].Symbol != "🏮" {
		t.Fatalf("expected lantern 🏮 after live typing, got %+v", got)
	}

	// 3. Clicking outside the search box (`bg`) exits search focus while keeping filter active.
	pg.Do(page.Click{Kind: "bg"}, nil)
	if pg.Facts(nil).Editing {
		t.Fatal("clicking outside search box must exit search focus")
	}
	eff := pg.Do(page.Command{Name: "confirm"}, nil)
	if len(eff) != 2 || eff[1].(page.Result).Value != (Picked{Glyph: "🏮"}) {
		t.Fatalf("expected confirm to pick filtered lantern 🏮, got %#v", eff)
	}

	// 4. Clicking `×` clears query and restores full catalog.
	pg.Do(page.Click{Kind: "search_clear", ID: "clear"}, nil)
	if pg.buf.Len() != 0 || len(pg.filtered(nil)) != len(Known) {
		t.Fatalf("after clicking clear, buf=%q len=%d want empty and %d", pg.buf.String(), len(pg.filtered(nil)), len(Known))
	}

	// 5. Opt-out ui.glyphs_centered_search=false restores compact classic filter bar.
	optOut := flagSnap{flags: map[string]bool{domain.GlyphsCenteredSearchSetting: false}}
	sc3 := render.NewScreen(100, 26)
	pg.Draw(page.Canvas{Screen: sc3, Area: render.Rect{W: 100, H: 26}, Palette: render.DefaultPalette(), Live: true}, optOut)
	if _, hasCentered := sc3.FindHit("modal", "search", "focus", 0); hasCentered {
		t.Fatal("centered search box must be disabled when ui.glyphs_centered_search=false")
	}
}

func TestWideEmojiRendersInsideGridCellBounds(t *testing.T) {
	pg := Spec(Ask{Title: "Icon"}).New().(*Page)
	pg.Do(page.Settle{W: 96, H: 24}, nil)
	pg.Do(page.Command{Name: "filter"}, nil)
	for _, r := range "rocket" {
		pg.Do(page.Type{Rune: r}, nil)
	}
	pg.Do(page.Command{Name: "normal"}, nil)

	sc := render.NewScreen(96, 24)
	pg.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 96, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)

	var rocketZone render.HitZone
	for y := range 24 {
		for x := range 96 {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "glyph" && z.ID == "🚀" {
					rocketZone = z
					break
				}
			}
		}
	}
	if rocketZone.ID == "" {
		t.Fatal("expected hit zone for wide emoji 🚀")
	}
	symCell := sc.CellAt(rocketZone.Rect.X+2, rocketZone.Rect.Y)
	if symCell.Rune != '🚀' || symCell.Width != 2 {
		t.Fatalf("expected 2-cell wide 🚀 at cell+2, got rune=%q width=%d", symCell.Rune, symCell.Width)
	}
	gapCell := sc.CellAt(rocketZone.Rect.X+4, rocketZone.Rect.Y)
	if gapCell.Rune != ' ' {
		t.Fatalf("expected clean 1-cell gap after wide emoji at cell+4, got %q", gapCell.Rune)
	}
	lblCell := sc.CellAt(rocketZone.Rect.X+5, rocketZone.Rect.Y)
	if lblCell.Rune != 'r' {
		t.Fatalf("expected label 'rocket' to start cleanly at cell+5, got %q", lblCell.Rune)
	}
	// Cell right after hit box must not carry the focused background.
	afterX := rocketZone.Rect.X + rocketZone.Rect.W
	if afterX < 94 {
		pal := render.DefaultPalette()
		if sc.CellAt(afterX, rocketZone.Rect.Y).BG == pal.FocusBg {
			t.Fatalf("wide emoji cell overflowed focus background into column %d", afterX)
		}
	}
}

func TestSlashRoutesViaFilterBarTraitMinorMode(t *testing.T) {
	// `/` runs through minor.trait.filter_bar; 2D grid navigation runs through minor.trait.grid;
	// g g / G run through picker ui.motion — none may be hardcoded Go page keys.
	disallowed := map[string]bool{
		"/": true, "h": true, "left": true, "l": true, "right": true,
		"j": true, "down": true, "k": true, "up": true,
		"ctrl+n": true, "ctrl+p": true, "g": true, "G": true,
	}
	for _, k := range Spec(Ask{}).Keys {
		if k.Mode == "normal" && disallowed[k.Name] {
			t.Fatalf("expected %q to route via trait/motion bindings, not hardcoded Spec.Keys: %+v", k.Name, k)
		}
	}

	pg := Spec(Ask{Title: "Icon"}).New().(*Page)
	f := pg.Facts(nil)
	if f.Guards["filterField"] != "true" || f.Guards["grid2d"] != "true" {
		t.Fatalf("expected glyphs Facts.Guards[filterField,grid2d]=true, got %v", f.Guards)
	}
	if !slices.Contains(f.MinorModes, "minor.trait.filter_bar") || !slices.Contains(f.MinorModes, "minor.trait.grid") {
		t.Fatalf("expected glyphs Facts.MinorModes to include minor.trait.filter_bar + minor.trait.grid, got %v", f.MinorModes)
	}
}
