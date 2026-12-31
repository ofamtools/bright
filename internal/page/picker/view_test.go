package picker

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/render"
)

func TestDeclarativeNoticeCreateMissingAndCrudBadges(t *testing.T) {
	s := snap{mode: "fuzzy"}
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
	p.Do(page.Settle{W: 80, H: 18}, s)

	sc := render.NewScreen(80, 18)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 18}, Palette: pal, Live: true}, s)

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
			t.Errorf("picker frame missing %q:\n%s", want, text)
		}
	}
	for _, zone := range []string{"item", "filter_mode", crud.NewZone, crud.EditZone} {
		if _, ok := hits[zone]; !ok {
			t.Errorf("missing modal hit zone %q (got %v)", zone, hits)
		}
	}

	// Non-matching query displays the clickable create_missing prompt row.
	for _, r := range "brandnew" {
		p.Do(page.Type{Rune: r}, s)
	}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 18}, Palette: pal, Live: true}, s)
	createID := ""
	for y := range 18 {
		for x := range 80 {
			for _, z := range sc.HitsAt(x, y) {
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
