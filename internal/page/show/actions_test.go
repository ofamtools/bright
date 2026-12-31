package show

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestActionBadgesKeyboardNavigationAndMouseClick(t *testing.T) {
	task := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root Task", "status": "todo"}}
	doc := domain.Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "Spec Doc"}}
	w := &world{
		epoch:  1,
		twoHop: true,
		graphs: map[domain.Ref]page.Graph{
			task.Ref(): {
				Root:   task,
				Direct: []page.Neighbor{{Record: doc, Direction: "out", Edge: "references"}},
			},
		},
	}

	p := Spec().New().(*Page)
	p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, w)
	p.Do(page.Settle{W: 120, H: 40}, w)

	// Without dots, spot 0 exposes atActionEdge and atHeadEdge in Guards so minor.page.show handles k/up.
	if f := p.Facts(w); f.Extra["atActionEdge"] != "true" || f.Guards["atHeadEdge"] != "true" || f.Extra["inActionBar"] != "" {
		t.Fatalf("at spot 0 without dots: extra=%v guards=%v", f.Extra, f.Guards)
	}
	// A counted k (N > 0) stays on spot 0; uncounted reach_head enters the action bar.
	p.Do(page.Command{Name: "reach_head", N: 2}, w)
	if f := p.Facts(w); f.Guards["inActionBar"] != "" {
		t.Fatalf("counted reach_head must not enter action bar: %v", f.Guards)
	}
	p.Do(page.Command{Name: "reach_head"}, w)
	if f := p.Facts(w); f.Extra["inActionBar"] != "true" || f.Guards["inActionBar"] != "true" || f.Focused.Ref() != task.Ref() {
		t.Fatalf("in action bar: extra=%v guards=%v focused=%v", f.Extra, f.Guards, f.Focused)
	}
	if prop, ok := p.Facts(w).Extra["property"]; ok {
		t.Fatalf("action bar must clear focused property, got %q", prop)
	}

	// l steps to the second badge (project.assign), enter/activate runs it as page.Bound.
	p.Do(page.Column{Step: 1}, w)
	if at := p.Facts(w).Extra["across"]; at != "1" {
		t.Fatalf("the shell must see the step to badge 1, got across=%q", at)
	}
	got := p.Do(page.Command{Name: "activate"}, w)
	if len(got) != 1 {
		t.Fatalf("activate action badge = %#v, want 1 Bound effect", got)
	}
	if bnd, ok := got[0].(page.Bound); !ok || bnd.Action != "project.assign" {
		t.Fatalf("activate badge 1 = %#v, want Bound{Action: project.assign}", got[0])
	}

	// esc leaves the action bar cleanly back to spots.
	p.Do(page.Command{Name: "esc"}, w)
	if f := p.Facts(w); f.Extra["inActionBar"] != "" {
		t.Fatalf("esc must leave action bar: %v", f.Extra)
	}

	// Mouse click on an action badge while cursor is on a linked record focuses the action bar
	// (so Focused == root task) and immediately returns page.Bound for the clicked badge.
	p.Do(page.Show{Record: doc}, w)
	if p.Facts(w).Focused.Ref() != doc.Ref() {
		t.Fatalf("expected cursor on linked doc before click")
	}
	scr := render.NewScreen(120, 40)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 40}, Palette: pal, Live: true}, w)

	hz, ok := scr.FindHit("page", "action", "tag.set", 3)
	if !ok {
		t.Fatalf("expected clickable HitZone for tag.set action badge")
	}
	clicked := p.Do(page.Click{Kind: hz.Kind, ID: hz.ID, Index: hz.Index}, w)
	if len(clicked) == 0 {
		t.Fatalf("clicking action badge returned no effects")
	}
	if bnd, ok := clicked[len(clicked)-1].(page.Bound); !ok || bnd.Action != "tag.set" {
		t.Fatalf("clicked badge effect = %#v, want Bound{Action: tag.set}", clicked)
	}
	if f := p.Facts(w); f.Extra["inActionBar"] != "true" || f.Focused.Ref() != task.Ref() {
		t.Fatalf("after clicking action badge: extra=%v focused=%v, want root task", f.Extra, f.Focused.Ref())
	}
}

func TestActionBarStacksAboveDotBar(t *testing.T) {
	p, w := containerPage(t, "")
	// Spot 0 -> reach_dots -> dot bar -> k (stay_in_dots) -> action bar -> j (leave_actions) -> dot bar.
	p.Do(page.Command{Name: "reach_dots"}, w)
	if p.Facts(w).Extra["inDotBar"] != "true" {
		t.Fatalf("expected inDotBar after reach_dots")
	}
	p.Do(page.Command{Name: "stay_in_dots"}, w)
	if f := p.Facts(w); f.Extra["inActionBar"] != "true" || f.Extra["inDotBar"] != "" {
		t.Fatalf("k from dot bar must climb into action bar: %v", f.Extra)
	}
	p.Do(page.Command{Name: "leave_actions"}, w)
	if f := p.Facts(w); f.Extra["inDotBar"] != "true" || f.Extra["inActionBar"] != "" {
		t.Fatalf("j from action bar must step back down into dot bar: %v", f.Extra)
	}
}
