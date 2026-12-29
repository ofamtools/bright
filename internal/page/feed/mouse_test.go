package feed

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
)

func TestMouseHitZonesAndClickFocus(t *testing.T) {
	const w, h = 140, 36
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	trA := domain.Record{ID: "tr-a", Kind: "turn", CreatedAt: t0.Add(time.Minute), Props: map[string]any{"prompt": "Prompt A", "response": "Resp A", "paneId": "p-a", "status": "working"}}
	trB := domain.Record{ID: "tr-b", Kind: "turn", CreatedAt: t0, Props: map[string]any{"prompt": "Prompt B", "response": "Resp B", "paneId": "p-b", "status": "done"}}
	shA := domain.Record{ID: "p-a-sh1", Kind: "pane", Props: map[string]any{"title": "Shell A1", "harness": "shell", "runStatus": "idle"}}
	exA := domain.Record{ID: "p-a-sh2", Kind: "pane", Props: map[string]any{"title": "Shell A2", "harness": "shell", "runStatus": "idle"}}

	s := fakeSnap{
		records: map[string][]domain.Record{
			"turn": {trA, trB},
		},
		children: map[string][]domain.Record{
			"p-a": {shA, exA},
		},
		alive:    map[string]bool{"p-a": true, "p-b": true, "p-a-sh1": true, "p-a-sh2": true},
		latest:   map[string]time.Time{"p-a": trA.CreatedAt, "p-b": trB.CreatedAt},
		dotFocus: -1,
	}

	fullSpec, modalSpec := Specs(composer.New())
	p := fullSpec.New()
	p.Do(page.Settle{W: w, H: h}, s)

	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)

	var compHit, card0Hit, card1Hit, shellHit, extraHit render.HitZone
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			z, ok := scr.HitAt(x, y)
			if !ok || z.Scope != "page" {
				continue
			}
			switch {
			case z.Kind == "composer" && compHit.Kind == "":
				compHit = z
			case z.Kind == "card" && z.Index == 0 && card0Hit.Kind == "":
				card0Hit = z
			case z.Kind == "card" && z.Index == 1 && card1Hit.Kind == "":
				card1Hit = z
			case z.Kind == "side_card" && z.ID == "p-a-sh1" && shellHit.Kind == "":
				shellHit = z
			case z.Kind == "side_card" && z.ID == "p-a-sh2" && extraHit.Kind == "":
				extraHit = z
			}
		}
	}
	if compHit.Kind == "" || card0Hit.Kind == "" || card1Hit.Kind == "" || shellHit.Kind == "" || extraHit.Kind == "" {
		t.Fatalf("missing hit zones: comp=%+v card0=%+v card1=%+v shell=%+v extra=%+v", compHit, card0Hit, card1Hit, shellHit, extraHit)
	}
	if card0Hit.ID != "p-a" || card1Hit.ID != "p-b" {
		t.Fatalf("card IDs = %q, %q; want p-a, p-b", card0Hit.ID, card1Hit.ID)
	}

	// Click composer -> enters composing mode.
	eff := p.Do(page.Click{Kind: "composer"}, s)
	if !p.Facts(s).Editing {
		t.Fatal("clicking composer must set Editing=true")
	}
	if len(eff) == 0 || eff[0] != (page.Mode{Insert: true}) {
		t.Fatalf("clicking composer effects = %+v, want Mode{Insert: true}", eff)
	}

	// Click card 1 -> exits composer and focuses tr-b.
	eff = p.Do(page.Click{Kind: "card", ID: card1Hit.ID, Index: card1Hit.Index}, s)
	if f := p.Facts(s); f.Editing || f.Focused.ID != "tr-b" {
		t.Fatalf("after card 1 click: editing=%v focused=%q, want false / tr-b", f.Editing, f.Focused.ID)
	}
	if len(eff) == 0 || eff[0] != (page.Mode{Insert: false}) {
		t.Fatalf("exiting composer via card click effects = %+v, want Mode{Insert: false}", eff)
	}

	// Click side shell card on row 0 -> focuses row 0 and side shell p-a-sh1.
	p.Do(page.Click{Kind: shellHit.Kind, ID: shellHit.ID, Index: shellHit.Index, Sub: shellHit.Sub}, s)
	if f := p.Facts(s); f.Focused.ID != "p-a-sh1" || f.Extra["sideFocus"] != "shell" {
		t.Fatalf("after side shell click: focused=%q sideFocus=%q, want p-a-sh1 / shell", f.Focused.ID, f.Extra["sideFocus"])
	}

	// Click extra side pane strip on row 0 -> focuses extra side pane p-a-sh2.
	p.Do(page.Click{Kind: extraHit.Kind, ID: extraHit.ID, Index: extraHit.Index, Sub: extraHit.Sub}, s)
	if f := p.Facts(s); f.Focused.ID != "p-a-sh2" || f.Extra["sideFocus"] != "extra" {
		t.Fatalf("after extra side click: focused=%q sideFocus=%q, want p-a-sh2 / extra", f.Focused.ID, f.Extra["sideFocus"])
	}

	// Click main card on row 0 -> resets side focus back to primary card tr-a.
	p.Do(page.Click{Kind: card0Hit.Kind, ID: card0Hit.ID, Index: card0Hit.Index}, s)
	if f := p.Facts(s); f.Focused.ID != "tr-a" || f.Extra["sideFocus"] != "primary" {
		t.Fatalf("after card 0 click: focused=%q sideFocus=%q, want tr-a / primary", f.Focused.ID, f.Extra["sideFocus"])
	}

	// Click composer then click Kind "term" for p-b -> exits composer and focuses tr-b.
	p.Do(page.Click{Kind: "composer"}, s)
	p.Do(page.Click{Kind: "term", ID: "p-b"}, s)
	if f := p.Facts(s); f.Editing || f.Focused.ID != "tr-b" || f.Extra["sideFocus"] != "primary" {
		t.Fatalf("after term click p-b: editing=%v focused=%q sideFocus=%q", f.Editing, f.Focused.ID, f.Extra["sideFocus"])
	}

	// Click Kind "term" for side shell p-a-sh1 -> focuses row 0 side shell.
	p.Do(page.Click{Kind: "term", ID: "p-a-sh1"}, s)
	if f := p.Facts(s); f.Focused.ID != "p-a-sh1" || f.Extra["sideFocus"] != "shell" {
		t.Fatalf("after term click p-a-sh1: focused=%q sideFocus=%q", f.Focused.ID, f.Extra["sideFocus"])
	}

	// Verify Card modal handles term click to toggle side shell focus in PTY view and view tab click.
	m := modalSpec.New()
	m.Do(page.Show{Record: trA}, s)
	m.Do(page.Click{Kind: "view", Index: viewPTY}, s)
	if f := m.Facts(s); f.Extra["view"] != "2" {
		t.Fatalf("modal view = %q, want 2 (PTY)", f.Extra["view"])
	}
	m.Do(page.Click{Kind: "term", ID: "p-a-sh1"}, s)
	if f := m.Facts(s); f.Extra["pane"] != "p-a-sh1" {
		t.Fatalf("modal focused pane = %q, want p-a-sh1", f.Extra["pane"])
	}
	m.Do(page.Click{Kind: "term", ID: "p-a"}, s)
	if f := m.Facts(s); f.Extra["pane"] != "p-a" {
		t.Fatalf("modal focused pane = %q, want p-a", f.Extra["pane"])
	}
}
