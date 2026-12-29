package data

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestMouseHitZonesAndClickFocus(t *testing.T) {
	const w, h = 100, 24
	sc := domain.NounSchema{
		Kind:    "task",
		Columns: []string{"title", "status"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "status", Type: domain.PropEnum, Options: []string{"open", "done"}},
		},
	}
	s := explorerWorld{
		schemas: []domain.NounSchema{
			sc,
			{Kind: "link", Columns: []string{"title"}, Properties: []domain.PropertySpec{{Name: "title", Type: domain.PropString}}},
		},
		recs: map[string][]domain.Record{
			"task": {
				{Kind: "task", ID: "t-0", Props: map[string]any{"title": "Alpha", "status": "open"}},
				{Kind: "task", ID: "t-1", Props: map[string]any{"title": "Beta", "status": "done"}},
				{Kind: "task", ID: "t-2", Props: map[string]any{"title": "Gamma", "status": "open"}},
			},
			"link": {
				{Kind: "link", ID: "l-0", Props: map[string]any{"title": "Docs"}},
			},
		},
	}

	p := Spec().New()
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)

	// Left nouns header hits region "nouns".
	if z, ok := scr.HitAt(2, 1); !ok || z.Scope != "page" || z.Kind != "region" || z.ID != "nouns" {
		t.Fatalf("nouns region hit = %+v (ok=%v), want region/nouns", z, ok)
	}
	// Noun rows hit Kind "noun" with the noun's ID.
	zNoun1, ok := scr.HitAt(4, nounsTop+1)
	if !ok || zNoun1.Scope != "page" || zNoun1.Kind != "noun" || zNoun1.ID != "link" {
		t.Fatalf("noun 1 hit = %+v (ok=%v), want noun id link", zNoun1, ok)
	}

	// Right table header hits region "table".
	sideW, _, _ := split(w, h)
	tblX := sideW + 2
	if z, ok := scr.HitAt(tblX+2, 1); !ok || z.Scope != "page" || z.Kind != "region" || z.ID != "table" {
		t.Fatalf("table region hit = %+v (ok=%v), want region/table", z, ok)
	}

	// Star gutter on row 1 hits Kind "row" with Sub -1.
	zRow, ok := scr.HitAt(tblX+1, rowsTop+1)
	if !ok || zRow.Scope != "page" || zRow.Kind != "row" || zRow.Index != 1 || zRow.Sub != -1 {
		t.Fatalf("row 1 gutter hit = %+v (ok=%v), want row index 1 sub -1", zRow, ok)
	}

	// Find two distinct cells on row 2.
	var col0Hit, col1Hit render.HitZone
	for x := tblX; x < w; x++ {
		z, ok := scr.HitAt(x, rowsTop+2)
		if !ok || z.Kind != "cell" || z.Index != 2 {
			continue
		}
		if z.Sub == 0 && col0Hit.Kind == "" {
			col0Hit = z
		}
		if z.Sub == 1 && col1Hit.Kind == "" {
			col1Hit = z
		}
	}
	if col0Hit.Kind == "" || col1Hit.Kind == "" {
		t.Fatalf("expected cell hit zones for cols 0 and 1 on row 2, got col0=%+v col1=%+v", col0Hit, col1Hit)
	}

	// Clicking cell (row 2, col 1) focuses table, selects row 2, and focuses col 1 ("status").
	p.Do(page.Click{Kind: col1Hit.Kind, ID: col1Hit.ID, Index: col1Hit.Index, Sub: col1Hit.Sub}, s)
	f := p.Facts(s)
	if f.Extra["focus"] != "table" || f.Focused.ID != "t-2" || f.Extra["column"] != col1Hit.ID {
		t.Fatalf("after cell click: focus=%q focused=%q col=%q, want table / t-2 / %q",
			f.Extra["focus"], f.Focused.ID, f.Extra["column"], col1Hit.ID)
	}

	// Clicking row 1 focuses table and selects row 1 while keeping column.
	p.Do(page.Click{Kind: zRow.Kind, ID: zRow.ID, Index: zRow.Index, Sub: zRow.Sub}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "table" || f.Focused.ID != "t-1" || f.Extra["column"] != col1Hit.ID {
		t.Fatalf("after row click: focus=%q focused=%q col=%q, want table / t-1 / %q",
			f.Extra["focus"], f.Focused.ID, f.Extra["column"], col1Hit.ID)
	}

	// Clicking the already-selected noun (0) focuses nouns WITHOUT resetting row cursor.
	p.Do(page.Click{Kind: "noun", ID: "task", Index: 0}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "nouns" || f.Focused.ID != "t-1" {
		t.Fatalf("clicking same noun must keep row cursor: focus=%q focused=%q", f.Extra["focus"], f.Focused.ID)
	}

	// Clicking a different noun (1) focuses nouns and resets row cursor to link's row 0.
	p.Do(page.Click{Kind: zNoun1.Kind, ID: zNoun1.ID, Index: zNoun1.Index}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "nouns" || f.NewKind != "link" || f.Focused.ID != "l-0" {
		t.Fatalf("clicking noun 1: focus=%q kind=%q focused=%q", f.Extra["focus"], f.NewKind, f.Focused.ID)
	}

	// Clicking table region focuses table.
	p.Do(page.Click{Kind: "region", ID: "table"}, s)
	if got := p.Facts(s).Extra["focus"]; got != "table" {
		t.Fatalf("after table region click: focus=%q, want table", got)
	}

	// Clicking nouns region focuses nouns.
	p.Do(page.Click{Kind: "region", ID: "nouns"}, s)
	if got := p.Facts(s).Extra["focus"]; got != "nouns" {
		t.Fatalf("after nouns region click: focus=%q, want nouns", got)
	}
}
