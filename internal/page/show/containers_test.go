package show

import (
	"iter"
	"maps"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

// containerWorld is a world with dots, and with record.nav as a view of the template nav.
type containerWorld struct {
	*world
	dot int
}

func (w *containerWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return []domain.DotSpec{{Kind: "document", Label: "Spec", Glyph: "▤", Color: "cyan"}}, render.DotRenderOptions{FocusIdx: w.dot, MaxDots: 8}
}
func (w *containerWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, w.dot >= 0 }
func (w *containerWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind != "view" {
		return slices.Values([]domain.Record(nil))
	}
	return slices.Values([]domain.Record{{Kind: "view", ID: "record.nav", Props: map[string]any{
		"title": "Nav", "shape": "show", "template": "nav",
		"layout": map[string]any{"show": "stack", "parts": []any{map[string]any{"use": "record.hero"}, map[string]any{"use": "record.details"}}},
	}}})
}

func containerPage(t *testing.T, view string) (*Page, *containerWorld) {
	t.Helper()
	task := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root", "status": "todo"}}
	doc := domain.Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "Spec"}}
	w := &containerWorld{dot: -1, world: &world{epoch: 1, graphs: map[domain.Ref]page.Graph{
		task.Ref(): {Root: task, Direct: []page.Neighbor{{Record: doc, Direction: "out", Edge: "references"}}},
	}}}
	p := Spec().New().(*Page)
	p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, w)
	p.Do(SetViewOverride(view), w)
	p.Do(page.Settle{W: 120, H: 40}, w)
	return p, w
}

func TestADirectionReachesTheDotsOfTheRecordPage(t *testing.T) {
	p, w := containerPage(t, "")
	if f := p.Facts(w); f.Extra["atDotEdge"] != "true" || f.Extra["inDotBar"] != "" {
		t.Fatalf("at the first spot: %v", f.Extra)
	}
	p.Do(page.Command{Name: "reach_dots"}, w)
	if f := p.Facts(w); f.Extra["inDotBar"] != "true" || f.Focused.ID != "t1" {
		t.Fatalf("on the dots: %v, focused %v", f.Extra, f.Focused.Ref())
	}
	if got := p.Do(page.Command{Name: "activate"}, w); len(got) == 0 || got[0] != (page.StepDots{Delta: 1}) {
		t.Fatalf("enter must go into the dots, got %v", got)
	}
	w.dot = 0
	if got := p.Do(page.Column{Step: 1}, w); len(got) != 1 || got[0] != (page.StepDots{Delta: 1}) {
		t.Fatalf("l must step, got %v", got)
	}
	w.dot = -1
	p.Do(page.Command{Name: "esc"}, w)
	if f := p.Facts(w); f.Extra["inDotBar"] != "" || f.Cursor.At != 0 {
		t.Fatalf("esc must go back to the spots: %v", f.Extra)
	}
}

func TestTheNavTemplateListsTheSections(t *testing.T) {
	p, w := containerPage(t, "record.nav")
	f := p.Facts(w)
	if f.Extra["inNav"] != "true" || f.Cursor.Size < 2 {
		t.Fatalf("the list must have the focus: %v %+v", f.Extra, f.Cursor)
	}
	sections := f.Cursor.Size
	p.Do(page.Select{Index: 1}, w)
	if at := p.Facts(w).Cursor.At; at != 1 {
		t.Fatalf("j goes to section %d, want 1", at)
	}
	scr := render.NewScreen(120, 40)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 40}, Palette: render.DefaultPalette(), Live: true}, w)
	navs := 0
	for y := range 40 {
		navs += len(slices.DeleteFunc(scr.HitsAt(3, y), func(z render.HitZone) bool { return z.Kind != "nav" }))
	}
	if navs != sections {
		t.Errorf("drew %d sections, want %d", navs, sections)
	}
	p.Do(page.Command{Name: "activate"}, w)
	if f = p.Facts(w); f.Extra["inNav"] != "" || f.Extra["hubFocus"] != "true" || f.Cursor.At == 0 {
		t.Fatalf("enter must go into the section: %v %+v", f.Extra, f.Cursor)
	}
	p.Do(page.Command{Name: "esc"}, w)
	if p.Facts(w).Extra["inNav"] != "true" {
		t.Error("esc must go back to the list")
	}
	p.Do(page.Settle{W: 60, H: 40}, w)
	if extra := p.Facts(w).Extra; extra["inNav"]+extra["hubFocus"] != "" {
		t.Errorf("a narrow page is one column: %s", strings.Join(slices.Sorted(maps.Keys(extra)), " "))
	}
}
