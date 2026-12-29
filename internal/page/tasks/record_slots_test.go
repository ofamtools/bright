package tasks

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// slotsOf draws the page and returns the record containers it marked.
func slotsOf(p page.Page, s *fakeSnap, w, h int) []render.RecordSlot {
	s.w, s.h, s.fw = w, h, w
	p.Do(page.Settle{W: w, H: h}, s)
	scr, pal := render.NewScreen(w, h), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	return scr.RecordSlots()
}

func TestListRowsEndWhereTheOpenDrawerBegins(t *testing.T) {
	p, s := lanesPage(), lanesSnap()
	p.Do(page.Command{Name: "drawer_enter"}, s)
	edge, rows := 140-drawerWidth(140, s), 0
	for _, sl := range slotsOf(p, s, 140, 30) {
		if sl.Rect.X >= edge {
			continue // a row of the drawer itself
		}
		rows++
		if right := sl.Rect.X + sl.Rect.W; right != edge {
			t.Errorf("%s ends at %d, want %d where the drawer begins", sl.Record.ID, right, edge)
		}
	}
	if rows != len(s.records["task"]) {
		t.Fatalf("%d list rows are marked, want %d", rows, len(s.records["task"]))
	}
}

func TestATaskWithALaneStripIsMarkedOnce(t *testing.T) {
	s := laneStripFixture()
	s.flags["ui.tasks_hub_split"] = false
	seen := map[domain.Ref]int{}
	for _, sl := range slotsOf(lanesPage(), s, 120, 40) {
		if sl.Record.Kind == "task" {
			seen[sl.Record.Ref()]++
		}
	}
	if len(seen) == 0 {
		t.Fatal("no task row is marked")
	}
	for ref, n := range seen {
		if n != 1 {
			t.Errorf("%v is marked %d times, want once", ref, n)
		}
	}
}
