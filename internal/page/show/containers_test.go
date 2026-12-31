package show

import (
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// containerWorld is a world with dots, and with record.nav as a view of the template nav.
type containerWorld struct {
	*world
	dot    int
	noDots bool
}

func (w *containerWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	if w.noDots {
		return nil, render.DotRenderOptions{FocusIdx: -1, MaxDots: 8}
	}
	return []domain.DotSpec{{Kind: "document", Label: "Spec", Glyph: "▤", Color: "cyan"}}, render.DotRenderOptions{FocusIdx: w.dot, MaxDots: 8}
}
func (w *containerWorld) FilterMode(string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(nil, "")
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
	if got := p.Do(page.Command{Name: "activate"}, w); len(got) == 0 || !reflect.DeepEqual(got[0], page.Bound{Action: "dot.next"}) {
		t.Fatalf("enter must go into the dots, got %v", got)
	}
	if prop, ok := p.Facts(w).Extra["property"]; ok {
		t.Errorf("e on the dots is for the record, not for its property %q", prop)
	}
	w.dot = 0
	if got := p.Do(page.Column{Step: 1}, w); len(got) != 1 || !reflect.DeepEqual(got[0], page.Bound{Action: "dot.next"}) {
		t.Fatalf("l must step, got %v", got)
	}
	if got := p.Do(page.Column{Step: -3}, w); len(got) != 1 || got[0] != (page.StepDots{Delta: -3}) {
		t.Fatalf("counted motion must step once by the full count, got %v", got)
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
	if prop, ok := f.Extra["property"]; ok {
		t.Errorf("e on the list is for the record, not for its property %q", prop)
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

func TestDotsThatAreGoneGiveTheKeysBack(t *testing.T) {
	for name, key := range map[string]page.Intent{
		"enter": page.Command{Name: "activate"}, "h": page.Column{Step: -1}, "restore": page.OpenRecord{Restore: true},
	} {
		p, w := containerPage(t, "")
		p.Do(page.Command{Name: "reach_dots"}, w)
		w.noDots = true
		got := p.Do(key, w)
		if slices.ContainsFunc(got, func(e page.Effect) bool {
			b, ok := e.(page.Bound)
			return ok && strings.HasPrefix(b.Action, "dot.")
		}) || name == "enter" && len(got) == 0 {
			t.Errorf("%s must not go to the dots that are gone, and enter must work on the spot: %v", name, got)
		}
		w.noDots = false
		if p.Facts(w).Extra["inDotBar"] != "" {
			t.Errorf("after %s, dots that come back must not have the focus", name)
		}
	}
}

func TestTheNavTemplateWithoutSpotsIsOneColumn(t *testing.T) {
	p, w := containerPage(t, "record.nav")
	p.Do(page.Search{Paste: "zzzqqqxx"}, w)
	p.Do(page.Settle{W: 120, H: 40}, w)
	f := p.Facts(w)
	if f.Cursor.Size != 0 {
		t.Fatalf("the filter must leave no spots, got %d", f.Cursor.Size)
	}
	if f.Extra["inNav"]+f.Extra["hubFocus"] != "" || p.rail.Shown() {
		t.Errorf("a list without sections must be gone: %v", f.Extra)
	}
}

// While the list of sections has the focus, a search goes from section to section.
func TestASearchInTheNavFindsSections(t *testing.T) {
	p, w := containerPage(t, "record.nav")
	size := p.Facts(w).Cursor.Size
	everything := domain.CompileFilterMode(domain.FilterModeSpec{ID: "regex", MatchType: "regex"}, ".")
	if rows, ok := p.Found(w, everything); !ok || len(rows) != size || rows[size-1] != size-1 {
		t.Fatalf("found %v, want each of the %d sections once", rows, size)
	}
	p.Do(page.Command{Name: "activate"}, w)
	if rows, _ := p.Found(w, everything); len(rows) <= size {
		t.Fatalf("among the spots it finds %v, want every spot", rows)
	}
}
