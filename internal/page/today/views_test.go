package today

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func screenPlain(sc *render.Screen) string {
	w, h := sc.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestTodayPageAndModalShowAndSwitchAssignedVsCreatedModified(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local)
	yesterday := now.Add(-24 * time.Hour)

	assigned := domain.Record{
		Kind: "task", ID: "tk-assigned",
		Props:     map[string]any{"title": "Assigned Task", "status": "todo", "todayDate": "2026-12-23", "todayHistory": []any{"2026-12-23"}},
		CreatedAt: yesterday, UpdatedAt: yesterday,
	}
	activity := domain.Record{
		Kind: "task", ID: "tk-activity",
		Props:     map[string]any{"title": "Modified Today Task", "status": "todo"},
		CreatedAt: yesterday, UpdatedAt: now,
	}
	s := data{records: []domain.Record{assigned, activity}}

	full, modal := views()
	pal := render.DefaultPalette()

	renderText := func(p page.Page) (string, *render.Screen) {
		sc := render.NewScreen(110, 26)
		p.Do(page.Settle{W: 110, H: 26}, s)
		sc.BeginFrame(pal.Bg)
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 26}, Palette: pal, Live: true}, s)
		return screenPlain(sc), sc
	}

	// Default view is Assigned: shows Assigned (1) and Created & Modified (1), focuses tk-assigned.
	txt, sc := renderText(full)
	if !strings.Contains(txt, "[Assigned (1)]") || !strings.Contains(txt, "Created & Modified (1)") {
		t.Fatalf("full page missing Assigned | Created & Modified tabs:\n%s", txt)
	}
	if !strings.Contains(txt, "assigned") {
		t.Fatalf("full page detail missing assigned membership badge:\n%s", txt)
	}
	if f := full.Facts(s); f.Focused.ID != "tk-assigned" || f.Extra["todayView"] != domain.TodayViewAssigned {
		t.Fatalf("initial full facts = %+v", f)
	}

	// Clicking the Created & Modified tab switches both full and modal (shared board).
	var tabHit render.HitZone
	for y := range 26 {
		for x := range 110 {
			if hz, ok := sc.HitAt(x, y); ok && hz.Kind == "today_tab" && hz.ID == domain.TodayViewCreatedModified {
				tabHit = hz
				break
			}
		}
	}
	if tabHit.Kind != "today_tab" {
		t.Fatalf("missing today_tab hit zone for created_modified")
	}
	full.Do(page.Click{Kind: tabHit.Kind, ID: tabHit.ID, Index: tabHit.Index}, s)
	if f := full.Facts(s); f.Focused.ID != "tk-activity" || f.Extra["todayView"] != domain.TodayViewCreatedModified {
		t.Fatalf("after clicking created_modified tab, full facts = %+v", f)
	}
	mTxt, _ := renderText(modal)
	if !strings.Contains(mTxt, "[Created & Modified (1)]") || !strings.Contains(mTxt, "Modified Today Task") {
		t.Fatalf("modal did not reflect Created & Modified view:\n%s", mTxt)
	}

	// Both tabs of the modal can be clicked there: the shell takes only the scope "modal".
	for i, id := range []string{domain.TodayViewAssigned, domain.TodayViewCreatedModified} {
		_, sc := renderText(modal)
		var hit render.HitZone
		for y := range 26 {
			for x := range 110 {
				if hz, ok := sc.HitAt(x, y); ok && hz.Kind == "today_tab" && hz.ID == id {
					hit = hz
				}
			}
		}
		if hit.Scope != "modal" || hit.Index != i {
			t.Fatalf("hit zone of the modal tab %s = %+v", id, hit)
		}
		modal.Do(page.Click{Kind: hit.Kind, ID: hit.ID, Index: hit.Index}, s)
		if got := modal.Facts(s).Extra["todayView"]; got != id {
			t.Fatalf("after a click on the modal tab %s the view is %s", id, got)
		}
	}

	// switch_view (alt+y) toggles back to Assigned.
	do(modal, s, "switch_view")
	if f := modal.Facts(s); f.Focused.ID != "tk-assigned" || f.Extra["todayView"] != domain.TodayViewAssigned {
		t.Fatalf("after switch_view, modal facts = %+v", f)
	}

	// Opt-out setting hides the tabs and falls back to Assigned.
	sOff := data{records: s.records, flags: map[string]bool{domain.TodayViewsSetting: false}}
	offTxt, _ := renderText(full)
	_ = offTxt
	scOff := render.NewScreen(110, 26)
	full.Draw(page.Canvas{Screen: scOff, Area: render.Rect{W: 110, H: 26}, Palette: pal, Live: true}, sOff)
	if plain := screenPlain(scOff); strings.Contains(plain, "Created & Modified") || !strings.Contains(plain, "TODAY LIST (1)") {
		t.Fatalf("opt-out did not fall back to TODAY LIST:\n%s", plain)
	}
}
