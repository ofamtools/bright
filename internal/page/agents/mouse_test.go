package agents

import (
	"testing"

	"bright/internal/page"
	"bright/internal/render"
)

func findHit(sc *render.Screen, scope, kind, id string, index int) (render.HitZone, int, int, bool) {
	w, h := sc.Size()
	for y := range h {
		for x := range w {
			z, ok := sc.HitAt(x, y)
			if !ok {
				continue
			}
			if z.Scope == scope && z.Kind == kind && (id == "" || z.ID == id) && (index < 0 || z.Index == index) {
				return z, x, y, true
			}
		}
	}
	return render.HitZone{}, 0, 0, false
}

func clickZone(p page.Page, s page.Snapshot, z render.HitZone, x, y int) []page.Effect {
	return p.Do(page.Click{Kind: z.Kind, ID: z.ID, Index: z.Index, Sub: z.Sub, X: x, Y: y}, s)
}

func TestClickPaneSlotSidebarArtifactsAndTerm(t *testing.T) {
	const w, h = 120, 30
	s, p := world{layout: "grid", artifacts: 4}, Spec().New()
	sc, _ := draw(p, s, w, h)

	// 1. Click tiled pane slot p1 (index 1).
	z, x, y, ok := findHit(sc, "page", "pane_slot", "p1", 1)
	if !ok {
		t.Fatal("expected pane_slot hit zone for p1")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["focus"] != "terminals" || f.Pane != 1 || f.Focused.ID != "p1" {
		t.Fatalf("after clicking p1 slot: got %+v", f)
	}

	// Re-draw so sidebar shows p1's artifacts.
	sc, _ = draw(p, s, w, h)

	// 2. Click sidebar blank/header region -> focuses sidebar.
	z, x, y, ok = findHit(sc, "page", "region", "sidebar", -1)
	if !ok {
		t.Fatal("expected sidebar region hit zone")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["focus"] != "sidebar" || f.Pane != 1 {
		t.Fatalf("after clicking sidebar region: got %+v", f)
	}

	// 3. Click artifact row 2 -> stays in sidebar and selects artifact 2.
	z, x, y, ok = findHit(sc, "page", "artifact", "p1-link2", 2)
	if !ok {
		t.Fatal("expected artifact hit zone for p1-link2")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["focus"] != "sidebar" || f.Focused.ID != "p1-link2" || f.Cursor.At != 2 {
		t.Fatalf("after clicking artifact 2: got %+v", f)
	}

	// 4. Click live terminal viewport (Kind: "term", ID: "p3") -> leaves sidebar and selects p3.
	p.Do(page.Click{Kind: "term", ID: "p3"}, s)
	if f := p.Facts(s); f.Extra["focus"] != "terminals" || f.Pane != 3 || f.Focused.ID != "p3" {
		t.Fatalf("after clicking term p3: got %+v", f)
	}

	// 5. Click docked pane p4 in bottom dock -> selects p4.
	sc, _ = draw(p, s, w, h)
	z, x, y, ok = findHit(sc, "page", "pane_slot", "p4", 4)
	if !ok {
		t.Fatal("expected pane_slot hit zone in dock for p4")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["focus"] != "terminals" || f.Pane != 4 || f.Focused.ID != "p4" {
		t.Fatalf("after clicking dock pane p4: got %+v", f)
	}
}

func TestClickEmptySlotAndScopedTerm(t *testing.T) {
	const w, h = 120, 30

	// 1. Empty workspace: empty_slot at index 0.
	empty := countWorld{world: world{layout: "grid"}, count: 0}
	p := Spec().New()
	p.Do(Sidebar(), empty)
	sc, _ := draw(p, empty, w, h)
	z, x, y, ok := findHit(sc, "page", "empty_slot", "", 0)
	if !ok {
		t.Fatal("expected empty_slot hit zone when workspace is empty")
	}
	clickZone(p, empty, z, x, y)
	if f := p.Facts(empty); f.Extra["focus"] != "terminals" || f.Extra["emptySlot"] != "true" || f.Pane != 0 {
		t.Fatalf("after clicking empty workspace slot: got %+v", f)
	}

	// 2. 3-pane grid: 4th quadrant exposes empty_slot at index 3.
	three := countWorld{world: world{layout: "grid"}, count: 3}
	p3 := Spec().New()
	p3.Do(Sidebar(), three)
	sc, _ = draw(p3, three, w, h)
	z, x, y, ok = findHit(sc, "page", "empty_slot", "", 3)
	if !ok {
		t.Fatal("expected empty_slot hit zone at index 3 in 3-pane grid")
	}
	clickZone(p3, three, z, x, y)
	if f := p3.Facts(three); f.Extra["focus"] != "terminals" || f.Extra["emptySlot"] != "true" || f.Pane != 3 {
		t.Fatalf("after clicking 4th empty_slot: got %+v", f)
	}

	// 3. Scoped workspace ("b" has p1=0, p3=1, p5=2): term click resolves index in workspace.
	s := world{layout: "grid"}
	ps := Spec().New()
	ps.Do(Workspace("b"), s)
	ps.Do(Sidebar(), s)
	ps.Do(page.Click{Kind: "term", ID: "p5"}, s)
	if f := ps.Facts(s); f.Extra["focus"] != "terminals" || f.Pane != 2 || f.Focused.ID != "p5" {
		t.Fatalf("scoped term click p5: got %+v", f)
	}
}
