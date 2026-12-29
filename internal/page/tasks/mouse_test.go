package tasks

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func drawMouseScreen(p page.Page, s page.Snapshot, w, h int) *render.Screen {
	sc := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{
		Screen:  sc,
		Area:    render.Rect{W: w, H: h},
		Palette: pal,
		Live:    true,
	}, s)
	return sc
}

func findTaskHit(sc *render.Screen, scope, kind, id string, index int) (render.HitZone, int, int, bool) {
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

func clickTaskZone(p page.Page, s page.Snapshot, z render.HitZone, x, y int) []page.Effect {
	return p.Do(page.Click{Kind: z.Kind, ID: z.ID, Index: z.Index, Sub: z.Sub, X: x, Y: y}, s)
}

func TestClickTasksRegionsTabsRowsDockAndTerm(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()

	t1 := rec("task", "t1", map[string]any{"title": "First task", "status": "in_progress", "priority": "p1", "level": 1})
	t2 := rec("task", "t2", map[string]any{"title": "Second task", "status": "todo", "priority": "p2", "level": 1})
	t3 := rec("task", "t3", map[string]any{"title": "Third task", "status": "todo", "priority": "p2", "level": 1})
	p1 := rec("pane", "p1", map[string]any{"title": "Builder", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t1"})
	p2 := rec("pane", "p2", map[string]any{"title": "Reviewer", "harness": "codex", "runStatus": "idle", "alive": true, "taskId": "t2"})
	d1 := rec("document", "d1", map[string]any{"title": "Spec", "taskId": "t1"})
	q1 := rec("decision", "q1", map[string]any{"title": "Approve?", "status": "open", "taskId": "t1"})
	tr1 := rec("turn", "tr1", map[string]any{"title": "Turn 1", "prompt": "Build it", "response": "Done", "status": "done", "paneId": "p1", "taskId": "t1"})
	tr2 := rec("turn", "tr2", map[string]any{"title": "Turn 2", "prompt": "Test it", "response": "Green", "status": "done", "paneId": "p2", "taskId": "t1"})

	s.records["task"] = []domain.Record{t1, t2, t3}
	s.records["document"] = []domain.Record{d1}
	s.records["decision"] = []domain.Record{q1}
	s.records["turn"] = []domain.Record{tr1, tr2}
	s.live = []domain.Record{p1, p2}
	s.panes = []page.Pane{{Record: p1, Task: "t1"}, {Record: p2, Task: "t2"}}

	sc := drawMouseScreen(p, s, 140, 40)

	// 1. Region fallbacks exist in blank areas of tree, hub, and dock.
	if _, _, _, ok := findTaskHit(sc, "page", "region", "tree", -1); !ok {
		t.Fatal("expected tree region fallback hit zone")
	}
	if _, _, _, ok := findTaskHit(sc, "page", "region", "hub", -1); !ok {
		t.Fatal("expected hub region fallback hit zone")
	}
	if _, _, _, ok := findTaskHit(sc, "page", "region", "dock", -1); !ok {
		t.Fatal("expected dock region fallback hit zone")
	}

	// 2. Click Hub tab "thread" -> focuses hub and switches to Thread tab.
	z, x, y, ok := findTaskHit(sc, "page", "hub_tab", "thread", 4)
	if !ok {
		t.Fatal("expected hub_tab hit zone for thread")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["threads"] != "true" || f.Extra["dockFocus"] != "" {
		t.Fatalf("after clicking thread tab: got %+v", f.Extra)
	}

	// 3. Click second Thread card (hub_row Index 1) -> focuses hub and moves hub cursor to 1.
	sc = drawMouseScreen(p, s, 140, 40)
	z, x, y, ok = findTaskHit(sc, "page", "hub_row", "", 1)
	if !ok {
		t.Fatal("expected hub_row hit zone for thread card 1")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Cursor.At != 1 {
		t.Fatalf("after clicking thread card 1: got cursor=%d extra=%+v", f.Cursor.At, f.Extra)
	}

	// 4. Switch to Overview tab and click hub_row Index 1.
	z, x, y, ok = findTaskHit(sc, "page", "hub_tab", "overview", 0)
	if !ok {
		t.Fatal("expected hub_tab hit zone for overview")
	}
	clickTaskZone(p, s, z, x, y)
	sc = drawMouseScreen(p, s, 140, 40)
	z, x, y, ok = findTaskHit(sc, "page", "hub_row", "", 1)
	if !ok {
		t.Fatal("expected hub_row hit zone on overview row 1")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Cursor.At != 1 {
		t.Fatalf("after clicking overview row 1: got cursor=%d extra=%+v", f.Cursor.At, f.Extra)
	}

	// 5. Click Active Panes dock row 1 -> focuses dock and selects dock row 1.
	z, x, y, ok = findTaskHit(sc, "page", "dock_row", "", 1)
	if !ok {
		t.Fatal("expected dock_row hit zone for index 1")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["dockFocus"] != "true" || f.Extra["hubFocus"] != "" || f.Cursor.At != 1 {
		t.Fatalf("after clicking dock row 1: got cursor=%d extra=%+v", f.Cursor.At, f.Extra)
	}

	// 6. Click region fallback "hub" -> focuses hub and leaves dock.
	z, x, y, ok = findTaskHit(sc, "page", "region", "hub", -1)
	if !ok {
		t.Fatal("expected hub region hit zone")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["dockFocus"] != "" {
		t.Fatalf("after clicking hub region: got %+v", f.Extra)
	}

	// 7. Click task_row 2 (t3) -> exits hub focus and moves task cursor to 2.
	z, x, y, ok = findTaskHit(sc, "page", "task_row", "t3", 2)
	if !ok {
		t.Fatal("expected task_row hit zone for t3")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["hubFocus"] != "" || f.Extra["dockFocus"] != "" || f.Focused.ID != "t3" || f.Extra["taskIdx"] != "2" {
		t.Fatalf("after clicking task_row t3: got focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}

	// 8. Click task_row while inline editing -> commits edit cleanly and moves cursor.
	p.Do(page.Command{Name: "edit", Arg: "A"}, s)
	p.Do(page.Type{Rune: '!'}, s)
	if !p.Facts(s).Editing {
		t.Fatal("expected task inline edit active")
	}
	z, x, y, ok = findTaskHit(sc, "page", "task_row", "t1", 0)
	if !ok {
		t.Fatal("expected task_row hit zone for t1")
	}
	effs := clickTaskZone(p, s, z, x, y)
	if p.Facts(s).Editing || p.Facts(s).Focused.ID != "t1" {
		t.Fatalf("click task_row should exit edit and select t1, got editing=%v focused=%s", p.Facts(s).Editing, p.Facts(s).Focused.ID)
	}
	if len(effs) < 2 || effs[0] != (page.Mode{Insert: false}) {
		t.Fatalf("expected commit Mode{false}+Patch effects, got %#v", effs)
	}

	// 9. Click Kind: "term" for p1 (linked to t1) -> focuses hub on p1.
	p.Do(page.Click{Kind: "term", ID: "p1"}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || hubPaneID(f.Focused) != "p1" {
		t.Fatalf("term click p1 should focus hub on p1, got focused=%+v extra=%+v", f.Focused, f.Extra)
	}

	// 10. Click Kind: "term" for p2 when on t3 (not linked to t3, present in dock) -> selects p2 in dock.
	p.Do(page.Click{Kind: "task_row", Index: 2}, s)
	p.Do(page.Click{Kind: "term", ID: "p2"}, s)
	if f := p.Facts(s); f.Extra["dockFocus"] != "true" || f.Focused.ID != "p2" {
		t.Fatalf("term click p2 from t3 should focus p2 in dock, got focused=%+v extra=%+v", f.Focused, f.Extra)
	}
}

func TestClickTasksModalRow(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Alpha", "status": "todo", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Beta", "status": "todo", "level": 1}),
		rec("task", "t3", map[string]any{"title": "Gamma", "status": "todo", "level": 1}),
	}

	sc := drawMouseScreen(modal, s, 80, 20)
	z, x, y, ok := findTaskHit(sc, "modal", "task_row", "t3", 2)
	if !ok {
		t.Fatal("expected modal task_row hit zone for t3")
	}
	clickTaskZone(modal, s, z, x, y)
	if f := modal.Facts(s); f.Focused.ID != "t3" || f.Extra["taskIdx"] != "2" {
		t.Fatalf("after clicking modal task_row t3: got focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}
}
