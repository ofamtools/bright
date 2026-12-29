package questions

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestMouseHitZonesClickAndWheel(t *testing.T) {
	const w, h = 100, 30
	s := twoGroups()
	p := Spec().New()
	p.Do(page.Settle{W: w, H: h}, s)

	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)

	side, sheet, ok := split(render.Rect{W: w, H: h})
	if !ok {
		t.Fatal("split failed")
	}

	// Regions.
	if z, ok := scr.HitAt(side.X+2, side.Y+1); !ok || z.Scope != "page" || z.Kind != "region" || z.ID != "groups" {
		t.Fatalf("groups region hit = %+v (ok=%v), want region/groups", z, ok)
	}
	if z, ok := scr.HitAt(sheet.X+2, sheet.Y+1); !ok || z.Scope != "page" || z.Kind != "region" || z.ID != "sheet" {
		t.Fatalf("sheet region hit = %+v (ok=%v), want region/sheet", z, ok)
	}

	// Locate group hit zones (0 and 1) and sheet item hit zones (0, 1, and submit=2).
	groupsFound := map[int]render.HitZone{}
	for y := side.Y; y < side.Y+side.H; y++ {
		if z, ok := scr.HitAt(side.X+4, y); ok && z.Scope == "page" && z.Kind == "group" {
			groupsFound[z.Index] = z
		}
	}
	if len(groupsFound) != 2 {
		t.Fatalf("found %d group hit zones, want 2: %+v", len(groupsFound), groupsFound)
	}

	itemsFound := map[int]render.HitZone{}
	for y := sheet.Y; y < sheet.Y+sheet.H; y++ {
		if z, ok := scr.HitAt(sheet.X+4, y); ok && z.Scope == "page" && z.Kind == "item" {
			itemsFound[z.Index] = z
		}
	}
	if _, ok := itemsFound[0]; !ok {
		t.Fatalf("missing item 0 hit zone: %+v", itemsFound)
	}
	if _, ok := itemsFound[1]; !ok {
		t.Fatalf("missing item 1 hit zone: %+v", itemsFound)
	}
	if _, ok := itemsFound[2]; !ok {
		t.Fatalf("missing submit row (item 2) hit zone: %+v", itemsFound)
	}

	// Click item 1 -> focuses sheet, selects a2.
	p.Do(page.Click{Kind: "item", ID: itemsFound[1].ID, Index: 1}, s)
	if f := p.Facts(s); f.Extra["focus"] != "question" || f.Focused.ID != "a2" {
		t.Fatalf("after item 1 click: focus=%q focused=%q, want question/a2", f.Extra["focus"], f.Focused.ID)
	}

	// Click submit row -> focuses submit.
	p.Do(page.Click{Kind: "item", ID: itemsFound[2].ID, Index: 2}, s)
	if f := p.Facts(s); f.Extra["focus"] != "submit" {
		t.Fatalf("after submit click: focus=%q, want submit", f.Extra["focus"])
	}

	// Click group 1 -> focuses groups nav, selects group B, resets item cursor.
	p.Do(page.Click{Kind: "group", ID: groupsFound[1].ID, Index: 1}, s)
	if f := p.Facts(s); f.Extra["focus"] != "groups" || f.Focused.ID != "b1" {
		t.Fatalf("after group 1 click: focus=%q focused=%q, want groups/b1", f.Extra["focus"], f.Focused.ID)
	}

	// Click sheet region -> focuses sheet.
	p.Do(page.Click{Kind: "region", ID: "sheet"}, s)
	if f := p.Facts(s); f.Extra["focus"] != "question" || f.Focused.ID != "b1" {
		t.Fatalf("after sheet region click: focus=%q focused=%q, want question/b1", f.Extra["focus"], f.Focused.ID)
	}

	// Click groups region -> focuses groups.
	p.Do(page.Click{Kind: "region", ID: "groups"}, s)
	if f := p.Facts(s); f.Extra["focus"] != "groups" {
		t.Fatalf("after groups region click: focus=%q, want groups", f.Extra["focus"])
	}

	// Wheel over groups steps back to group 0.
	p.Do(page.Wheel{Delta: -3, Kind: "group", ID: groupsFound[1].ID}, s)
	if f := p.Facts(s); f.Extra["focus"] != "groups" || f.Focused.ID != "a1" {
		t.Fatalf("after wheel up on groups: focus=%q focused=%q, want groups/a1", f.Extra["focus"], f.Focused.ID)
	}

	// Wheel over sheet moves from a1 to a2.
	p.Do(page.Wheel{Delta: 3, Kind: "region", ID: "sheet"}, s)
	if f := p.Facts(s); f.Extra["focus"] != "question" || f.Focused.ID != "a2" {
		t.Fatalf("after wheel down on sheet: focus=%q focused=%q, want question/a2", f.Extra["focus"], f.Focused.ID)
	}
}

func TestMouseWheelScrollsTallCardAndClickResetsScroll(t *testing.T) {
	const w, h = 80, 14
	longDetails := strings.Repeat("Extra context detail line for scrolling inside a tall question card. ", 20)
	s := data{
		questions: []domain.Record{
			{Kind: "decision", ID: "q1", Props: map[string]any{"title": "Tall Q", "details": longDetails, "status": "open", "groupId": "G", "groupTitle": "Group G", "groupOrder": 1}},
			{Kind: "decision", ID: "q2", Props: map[string]any{"title": "Short Q", "status": "open", "groupId": "G", "groupTitle": "Group G", "groupOrder": 2}},
		},
	}
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: w, H: h}, s)

	// Wheel down scrolls inside q1 first.
	p.Do(page.Wheel{Delta: 3, Kind: "item", ID: "q1"}, s)
	if p.scroll == 0 {
		t.Fatal("expected wheel down on tall card to increase scroll offset")
	}

	// Clicking item 0 resets p.scroll to 0.
	p.Do(page.Click{Kind: "item", ID: "q1", Index: 0}, s)
	if p.scroll != 0 {
		t.Fatalf("expected item click to reset scroll to 0, got %d", p.scroll)
	}
}
