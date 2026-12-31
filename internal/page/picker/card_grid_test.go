package picker

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/render"
)

type schemaSnap struct {
	snap
	schemas []domain.NounSchema
	records map[domain.Ref]domain.Record
}

func (s schemaSnap) Schemas() []domain.NounSchema { return s.schemas }
func (s schemaSnap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := s.records[ref]
	return r, ok
}
func (s schemaSnap) Text(rec domain.Record, prop string) string {
	return rec.StringProp(prop)
}

func profileTestRig() (schemaSnap, []Item) {
	schema := domain.NounSchema{
		Kind:      "profile",
		Plural:    "Model Profiles",
		Icon:      "◈",
		Color:     "cyan",
		LabelProp: "title",
		Columns:   []string{"title", "harness", "model", "effort", "permissionMode"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString, Label: "Title"},
			{Name: "harness", Type: domain.PropRef, TargetKind: "harness", Label: "Harness"},
			{Name: "model", Type: domain.PropString, Label: "Model"},
			{Name: "effort", Type: domain.PropEnum, Label: "Effort", Options: []string{"low", "medium", "high", "max"}},
			{Name: "permissionMode", Type: domain.PropEnum, Label: "Permission", Options: []string{"default", "auto", "plan"}},
		},
	}
	profiles := []struct{ id, title, harness, model, effort, perm string }{
		{"p-neon", "Gemini Neon High", "antigravity", "neon", "high", "default"},
		{"p-carbon", "Gemini Carbon", "antigravity", "carbon", "medium", "auto"},
		{"p-opus", "Claude Opus 4.7", "claude", "opus", "max", "default"},
		{"p-sonnet", "Claude Sonnet", "claude", "sonnet", "high", "plan"},
		{"p-codex", "Codex Max", "codex", "gpt-5.4", "high", "auto"},
		{"p-omp", "OMP Fast", "omp", "mini", "low", "default"},
		{"p-shell", "Plain Shell", "shell", "zsh", "", "default"},
	}
	recs := map[domain.Ref]domain.Record{}
	items := []Item{{ID: "", Label: "(none)", Badge: "clear", Detail: "Clear reference", Color: "muted"}}
	for _, pr := range profiles {
		recs[domain.Ref{Kind: "profile", ID: pr.id}] = domain.Record{
			Kind: "profile", ID: pr.id,
			Props: map[string]any{
				"title": pr.title, "harness": pr.harness, "model": pr.model,
				"effort": pr.effort, "permissionMode": pr.perm,
			},
		}
		items = append(items, Item{ID: pr.id, Label: pr.title, Badge: "profile", Detail: pr.model, Color: "cyan"})
	}
	s := schemaSnap{snap: snap{mode: "fuzzy"}, schemas: []domain.NounSchema{schema}, records: recs}
	return s, items
}

func renderText(sc *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		for x := range w {
			b.WriteRune(max(' ', sc.CellAt(x, y).Rune))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRefPickerCardGridSearchFacets2DNavAndAlignedPreview(t *testing.T) {
	s, items := profileTestRig()
	p, press := open(Ask{
		Title:       "Pick Agent Profile",
		Items:       items,
		TargetKind:  "profile",
		CreateKinds: []string{"profile"},
		AllowCreate: true,
		AllowEdit:   true,
		Insert:      false,
	})
	p.Do(page.Settle{W: 108, H: 28}, s)

	// 1. Desktop width (108, iw=104 >= 94) => 3 columns; minor.trait.filter_bar + hasFacets exposed.
	f := p.Facts(s)
	if f.Cursor.Columns != 3 {
		t.Fatalf("desktop columns = %d, want 3", f.Cursor.Columns)
	}
	if f.Guards["filterField"] != "true" || f.Guards["hasFacets"] != "true" {
		t.Fatalf("missing trait guards: %+v", f.Guards)
	}
	if !slices.Contains(f.MinorModes, "minor.trait.filter_bar") {
		t.Fatalf("missing minor.trait.filter_bar in MinorModes: %v", f.MinorModes)
	}

	pal := render.DefaultPalette()
	drawAt := func(w, h int) *render.Screen {
		sc := render.NewScreen(w, h)
		sc.BeginFrame(pal.Bg)
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
		return sc
	}
	sc := drawAt(108, 28)
	txt := renderText(sc, 108, 28)

	// 2. Centered Google-style search bar with [+ New] pill beside it.
	searchZone, ok := sc.FindHit("modal", "search", "focus", 0)
	if !ok || searchZone.Rect.H != 3 {
		t.Fatalf("expected 3-row centered search box, got ok=%v rect=%+v", ok, searchZone.Rect)
	}
	if searchZone.Rect.X <= 8 || searchZone.Rect.X+searchZone.Rect.W >= 100 {
		t.Fatalf("search box not centered in W=108: %+v", searchZone.Rect)
	}
	if got := sc.CellAt(searchZone.Rect.X, searchZone.Rect.Y).Rune; got != '╭' {
		t.Fatalf("search box corner = %q, want '╭'", got)
	}
	if _, ok := sc.FindHit("modal", crud.NewZone, "profile", 0); !ok {
		t.Fatalf("expected [+ New] emerald pill hit zone beside centered search:\n%s", txt)
	}

	// 3. Schema-derived facet chips for profile: All, antigravity, claude, codex, omp, shell.
	for _, wantFacet := range []string{"All 7", "antigravity 2", "claude 2", "codex 1", "omp 1", "shell 1"} {
		if !strings.Contains(txt, wantFacet) {
			t.Errorf("missing schema-derived facet chip %q:\n%s", wantFacet, txt)
		}
	}

	// 4. Move right onto p-neon (index 1) and verify pal.Focus border is STRICTLY on focused card only.
	p.Do(page.Column{Step: 1}, s)
	if got := p.Facts(s).Cursor.At; got != 1 {
		t.Fatalf("Column(+1) cursor = %d, want 1", got)
	}
	sc = drawAt(108, 28)
	focusCards, nonFocusCards := 0, 0
	seenIdx := map[int]bool{}
	for y := range 28 {
		for x := range 108 {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "item" && !seenIdx[z.Index] {
					seenIdx[z.Index] = true
					corner := sc.CellAt(z.Rect.X, z.Rect.Y)
					if corner.Rune != '╭' {
						t.Errorf("card %d top-left = %q, want '╭'", z.Index, corner.Rune)
					}
					if z.Index == 1 {
						if corner.FG != pal.Focus {
							t.Errorf("focused card border FG = %v, want pal.Focus (%v)", corner.FG, pal.Focus)
						}
						focusCards++
					} else {
						if corner.FG == pal.Focus {
							t.Errorf("unfocused card %d must NOT use pal.Focus border", z.Index)
						}
						nonFocusCards++
					}
				}
			}
		}
	}
	if focusCards != 1 || nonFocusCards < 4 {
		t.Fatalf("cards focus=%d nonFocus=%d, want 1 and >=4", focusCards, nonFocusCards)
	}

	// 5. Bottom preview strip: strictly fixed column-aligned label & value positions across different cards!
	findPreviewCols := func(screen *render.Screen) (int, int, int, int) {
		lines := strings.Split(renderText(screen, 108, 28), "\n")
		for _, line := range lines {
			if strings.Contains(line, "Harness") && strings.Contains(line, "Model") {
				lx := strings.Index(line, "Harness")
				rx := strings.Index(line, "Model")
				// Find first non-space rune after each label's fixed column.
				return lx, rx, len(line), 0
			}
		}
		return -1, -1, 0, 0
	}
	l1, r1, _, _ := findPreviewCols(sc)
	if l1 < 0 || r1 <= l1 {
		t.Fatalf("bottom preview missing aligned Harness / Model row:\n%s", renderText(sc, 108, 28))
	}
	valPos := func(screen *render.Screen, label, val string) int {
		for _, line := range strings.Split(renderText(screen, 108, 28), "\n") {
			if strings.Contains(line, label) && strings.Contains(line, val) {
				return strings.Index(line, val)
			}
		}
		return -1
	}
	vHarness1 := valPos(sc, "Harness", "antigravity")
	vModel1 := valPos(sc, "Model", "neon")

	// Move to a completely different card (Claude Opus 4.7 at index 3, row 1 col 0).
	p.Do(page.Select{Index: 3}, s)
	scOther := drawAt(108, 28)
	l2, r2, _, _ := findPreviewCols(scOther)
	vHarness2 := valPos(scOther, "Harness", "claude")
	vModel2 := valPos(scOther, "Model", "opus")
	if l1 != l2 || r1 != r2 || vHarness1 != vHarness2 || vModel1 != vModel2 || vHarness1 < 0 || vModel1 < 0 {
		t.Fatalf("preview columns shifted between cards: labels (%d,%d)->(%d,%d) vals (%d,%d)->(%d,%d)",
			l1, r1, l2, r2, vHarness1, vModel1, vHarness2, vModel2)
	}

	// 6. Action interactions: enter selects immediately; e / [✎ Edit] edits; n / [+ New] creates; [Clear] clears.
	if eff := press("normal", s, "enter"); !reflect.DeepEqual(eff, []page.Effect{page.Result{Value: Picked{Item: items[3]}}}) {
		t.Fatalf("enter on card must immediately select, got %+v", eff)
	}
	if eff := p.Do(page.Click{Kind: "action_ok"}, s); !reflect.DeepEqual(eff, []page.Effect{page.Result{Value: Picked{Item: items[3]}}}) {
		t.Fatalf("clicking [✓ OK] got %+v", eff)
	}
	wantEdit := []page.Effect{page.Result{Value: EditRecord{Kind: "profile", ID: "p-opus"}}}
	if eff := press("normal", s, "e"); !reflect.DeepEqual(eff, wantEdit) {
		t.Fatalf("pressing e gave %+v, want %+v", eff, wantEdit)
	}
	if eff := p.Do(page.Click{Kind: crud.EditZone}, s); !reflect.DeepEqual(eff, wantEdit) {
		t.Fatalf("clicking [✎ Edit] gave %+v, want %+v", eff, wantEdit)
	}
	wantNew := []page.Effect{page.Result{Value: CreateRecord{Kind: "profile"}}}
	if eff := p.Do(page.Click{Kind: crud.NewZone}, s); !reflect.DeepEqual(eff, wantNew) {
		t.Fatalf("clicking [+ New] gave %+v, want %+v", eff, wantNew)
	}
	if eff := p.Do(page.Click{Kind: "action_clear"}, s); !reflect.DeepEqual(eff, []page.Effect{page.Result{Value: Picked{Item: items[0]}}}) {
		t.Fatalf("clicking [Clear] gave %+v", eff)
	}

	// 7. Facet switching via command (tab/backtab) and chip click.
	p.Do(page.Command{Name: "next_facet"}, s) // antigravity (2)
	if got := p.Filtered(s); len(got) != 2 {
		t.Fatalf("next_facet (antigravity) filtered len = %d, want 2", len(got))
	}
	p.Do(page.Command{Name: "prev_facet"}, s) // back to All
	if got := p.Filtered(s); len(got) != len(items) {
		t.Fatalf("prev_facet back to All len = %d, want %d", len(got), len(items))
	}
	p.Do(page.Click{Kind: "facet", ID: "claude", Index: 2}, s)
	if got := p.Filtered(s); len(got) != 2 || got[0].ID != "p-opus" {
		t.Fatalf("clicking claude facet gave %+v", got)
	}
	p.Do(page.Click{Kind: "facet", ID: "", Index: 0}, s)

	// 8. `/` via minor.trait.filter_bar (command "filter") focuses search; esc drops to normal BEFORE closing!
	p.Do(page.Command{Name: "filter"}, s)
	if !p.Facts(s).Editing {
		t.Fatal("filter command must focus centered search bar")
	}
	for _, r := range "opus" {
		p.Do(page.Type{Rune: r}, s)
	}
	if got := p.Filtered(s); len(got) != 1 || got[0].ID != "p-opus" {
		t.Fatalf("live search 'opus' gave %+v", got)
	}
	scSearch := drawAt(108, 28)
	if _, ok := scSearch.FindHit("modal", "search_clear", "clear", 0); !ok {
		t.Fatal("expected clickable clear × hit zone when query is non-empty")
	}
	// First esc drops to normal mode without closing modal.
	if eff := press("insert", s, "esc"); len(eff) != 0 || p.Facts(s).Editing {
		t.Fatalf("first esc in search must exit to normal mode without closing, got eff=%+v editing=%v", eff, p.Facts(s).Editing)
	}
	// Second esc in normal mode closes modal.
	if eff := press("normal", s, "esc"); !reflect.DeepEqual(eff, []page.Effect{page.Result{Value: Closed{}}}) {
		t.Fatalf("second esc in normal mode must close, got %+v", eff)
	}
	// Clicking search_clear clears query.
	p.Do(page.Click{Kind: "search_clear"}, s)
	if p.Facts(s).EditText != "" || len(p.Filtered(s)) != len(items) {
		t.Fatalf("search_clear failed: text=%q len=%d", p.Facts(s).EditText, len(p.Filtered(s)))
	}
}

func TestRefPickerResponsiveColumnsAndOptOutFallback(t *testing.T) {
	items := make([]Item, 12)
	for i := range items {
		badge := "open"
		if i%2 == 1 {
			badge = "done"
		}
		items[i] = Item{ID: fmt.Sprintf("t-%02d", i), Label: fmt.Sprintf("Task %02d", i), Badge: badge, Detail: "Details", Color: "emerald"}
	}
	p, _ := open(Ask{Title: "Pick Task", Items: items, TargetKind: "task", AllowCreate: true, AllowEdit: true})
	s := snap{mode: "fuzzy"}

	// Responsive columns: desktop(110)->3, medium(80)->2, phone(48)->1.
	for _, tc := range []struct{ w, cols int }{{110, 3}, {80, 2}, {48, 1}} {
		p.Do(page.Settle{W: tc.w, H: 24}, s)
		if got := p.Facts(s).Cursor.Columns; got != tc.cols {
			t.Errorf("W=%d columns = %d, want %d", tc.w, got, tc.cols)
		}
	}

	// Scroll indicator appears when 12 cards overflow viewport.
	p.Do(page.Settle{W: 80, H: 22}, s)
	sc := render.NewScreen(80, 22)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 22}, Palette: pal, Live: true}, s)
	if txt := renderText(sc, 80, 22); !strings.Contains(txt, "↓ ") {
		t.Fatalf("expected scroll-down indicator for overflowing cards:\n%s", txt)
	}

	// Opt-out ui.ref_picker_card_grid=false restores classic compact list layout inside same renderer.
	optOut := snap{mode: "fuzzy", flags: map[string]bool{domain.RefPickerCardGridSetting: false}}
	p.Do(page.Settle{W: 100, H: 24}, optOut)
	if f := p.Facts(optOut); f.Cursor.Columns != 0 || f.Cursor.RowHeight != 1 {
		t.Fatalf("opt-out must use classic list cursor, got %+v", f.Cursor)
	}
	scClassic := render.NewScreen(100, 24)
	scClassic.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scClassic, Area: render.Rect{W: 100, H: 24}, Palette: pal, Live: true}, optOut)
	if _, hasCentered := scClassic.FindHit("modal", "search", "focus", 0); hasCentered {
		t.Fatal("centered search bar must not render when ui.ref_picker_card_grid=false")
	}
	if txt := renderText(scClassic, 100, 24); !strings.Contains(txt, "NORMAL") || !strings.Contains(txt, "Task 00") {
		t.Fatalf("classic list layout missing expected content:\n%s", txt)
	}
}
