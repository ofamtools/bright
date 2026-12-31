package picker

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/render"
)

func TestDeclarativeNoticeCreateMissingAndCrudBadges(t *testing.T) {
	// Classic list mode (opt-out ui.ref_picker_card_grid=false) keeps bottom-border CRUD badges.
	classic := snap{mode: "fuzzy", flags: map[string]bool{domain.RefPickerCardGridSetting: false}}
	p, _ := open(Ask{
		Title:       "Pick Task",
		Notice:      "Filter applied",
		NoticeTone:  notice.ToneCyan,
		Items:       []Item{{ID: "t1", Label: "Alpha", Badge: "open", Color: "emerald"}},
		CreateKinds: []string{"task"},
		TargetKind:  "task",
		AllowCreate: true,
		AllowEdit:   true,
		Insert:      false,
	})
	p.Do(page.Settle{W: 80, H: 18}, classic)

	sc := render.NewScreen(80, 18)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 18}, Palette: pal, Live: true}, classic)

	var frame strings.Builder
	hits := map[string]string{}
	for y := range 18 {
		for x := range 80 {
			frame.WriteRune(max(' ', sc.CellAt(x, y).Rune))
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" {
					hits[z.Kind] = z.ID
				}
			}
		}
		frame.WriteByte('\n')
	}
	text := frame.String()
	for _, want := range []string{"Pick Task (1 / 1)", "Filter applied", "Alpha", "+ New Task", "edit"} {
		if !strings.Contains(text, want) {
			t.Errorf("classic picker frame missing %q:\n%s", want, text)
		}
	}
	for _, zone := range []string{"item", "filter_mode", crud.NewZone, crud.EditZone} {
		if _, ok := hits[zone]; !ok {
			t.Errorf("missing modal hit zone %q (got %v)", zone, hits)
		}
	}

	// Default card grid mode renders notice, centered search, + New, ✎ Edit, ✓ OK, and create_missing.
	s := snap{mode: "fuzzy"}
	p.Do(page.Settle{W: 84, H: 20}, s)
	sc2 := render.NewScreen(84, 20)
	sc2.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 84, H: 20}, Palette: pal, Live: true}, s)
	var gridFrame strings.Builder
	gridHits := map[string]string{}
	for y := range 20 {
		for x := range 84 {
			gridFrame.WriteRune(max(' ', sc2.CellAt(x, y).Rune))
			for _, z := range sc2.HitsAt(x, y) {
				if z.Scope == "modal" {
					gridHits[z.Kind] = z.ID
				}
			}
		}
		gridFrame.WriteByte('\n')
	}
	for _, want := range []string{"Pick Task (1 / 1)", "Filter applied", "Alpha", "+ New", "✎ Edit", "✓ OK"} {
		if !strings.Contains(gridFrame.String(), want) {
			t.Errorf("card grid frame missing %q:\n%s", want, gridFrame.String())
		}
	}
	for _, zone := range []string{"item", "search", "filter_mode", crud.NewZone, crud.EditZone, "action_ok"} {
		if _, ok := gridHits[zone]; !ok {
			t.Errorf("missing card grid modal hit zone %q (got %v)", zone, gridHits)
		}
	}

	// Non-matching query displays the clickable create_missing prompt row.
	for _, r := range "brandnew" {
		p.Do(page.Type{Rune: r}, s)
	}
	sc2.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 84, H: 20}, Palette: pal, Live: true}, s)
	createID := ""
	for y := range 20 {
		for x := range 84 {
			for _, z := range sc2.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "create_missing" {
					createID = z.ID
				}
			}
		}
	}
	if createID != "brandnew" {
		t.Errorf("create_missing hit ID = %q, want %q", createID, "brandnew")
	}
}
