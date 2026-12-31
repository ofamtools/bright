package lanes

import (
	"encoding/json"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	lanes      []domain.Record
	docs       []domain.Record
	paneTitles map[string]string
}

func (fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (fakeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (f *fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	switch kind {
	case "lane":
		return slices.Values(f.lanes)
	case "document":
		return slices.Values(f.docs)
	default:
		return slices.Values([]domain.Record(nil))
	}
}
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range f.lanes {
		if r.Ref() == ref {
			return r, true
		}
	}
	for _, r := range f.docs {
		if r.Ref() == ref {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (f *fakeSnap) Graph(domain.Ref, int) page.Graph { return page.Graph{} }
func (f *fakeSnap) Starred(domain.Record) bool       { return false }
func (f *fakeSnap) Search() string                   { return "" }
func (f *fakeSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.DefaultFilterModes()[0]
}
func (f *fakeSnap) PaneTitle(id string) string { return f.paneTitles[id] }
func (f *fakeSnap) Flag(string, bool) bool     { return true }

func renderText(p *Page, s page.Snapshot, w, h int) string {
	scr := render.NewScreen(w, h)
	scr.BeginFrame(render.DefaultPalette().Bg)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette()}, s)
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestStandaloneLanesAccordionExpandRevealAndKeep(t *testing.T) {
	s := &fakeSnap{
		lanes: []domain.Record{
			{Kind: "lane", ID: "root-1", Props: map[string]any{"title": "Rename to Mabuchii", "laneStatus": "running", "summary": "Cut over branding and binaries"}},
			{Kind: "lane", ID: "child-1", Props: map[string]any{"title": "Phase 5 Cutover", "parentId": "root-1", "laneStatus": "merged", "paneId": "pane-1"}},
			{Kind: "lane", ID: "root-2", Props: map[string]any{"title": "Merged Tree", "laneStatus": "merged"}},
		},
		paneTitles: map[string]string{"pane-1": "Antigravity"},
	}
	p := Spec().New().(*Page)
	out := renderText(p, s, 120, 24)
	if !strings.Contains(out, "Rename to Mabuchii") || !strings.Contains(out, "1 merged ready (A)") {
		t.Fatalf("missing root or merged ready badge:\n%s", out)
	}
	if strings.Contains(out, "Phase 5 Cutover") {
		t.Fatalf("child should start collapsed:\n%s", out)
	}

	// The binding of enter reads the guard, and only a lane with others below it has it.
	for i, want := range []string{"true", ""} {
		p.Do(page.Select{Index: i}, s)
		if got := p.Facts(s).Guards["laneHasChildren"]; got != want {
			t.Errorf("lane %d: laneHasChildren = %q, want %q", i, got, want)
		}
	}
	p.Do(page.Select{Index: 0}, s)

	// Expand with Column(+1) / l and check child + pane title appear.
	p.Do(page.Column{Step: 1}, s)
	out = renderText(p, s, 120, 24)
	if !strings.Contains(out, "Phase 5 Cutover") || !strings.Contains(out, "Antigravity") {
		t.Fatalf("expected expanded child and pane title:\n%s", out)
	}

	// Keep & Resume preserve expanded state.
	raw, err := json.Marshal(p.Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	p2 := Spec().New().(*Page)
	p2.Resume(raw, s)
	if !p2.expanded["root-1"] {
		t.Fatalf("expected Resume to restore expanded root-1")
	}

	// Reveal expands ancestor and focuses child.
	p3 := Spec().New().(*Page)
	p3.Do(page.Reveal{Record: s.lanes[1]}, s)
	if f := p3.Facts(s); !f.HasFocused || f.Focused.ID != "child-1" {
		t.Fatalf("Reveal focused = %+v, want child-1", f.Focused)
	}
}

func TestJumpRootCountsAndStaysOnARoot(t *testing.T) {
	roots := []bool{true, false, true, true, false}
	for _, c := range []struct{ cur, delta, want int }{{0, 1, 2}, {0, 2, 3}, {3, 1, 3}, {0, 9, 3}, {4, -2, 2}, {0, -1, 0}} {
		if got := jumpRoot(c.cur, len(roots), c.delta, func(i int) bool { return roots[i] }); got != c.want {
			t.Errorf("from %d by %d: %d, want %d", c.cur, c.delta, got, c.want)
		}
	}
}

func TestArchiveKeepsLaneIndexAndViewport(t *testing.T) {
	for _, index := range []int{15, 29} {
		s := &fakeSnap{}
		for i := range 30 {
			id := fmt.Sprintf("lane-%02d", i)
			s.lanes = append(s.lanes, domain.Record{Kind: "lane", ID: id, Props: map[string]any{"title": id, "laneStatus": "merged"}})
		}
		p := Spec().New()
		room := page.Settle{W: 120, H: 10}
		p.Do(room, s)
		p.Do(page.Select{Index: index}, s)
		before := p.Facts(s)
		if before.Focused.ID != s.lanes[index].ID || before.Cursor.ViewTop <= 0 {
			t.Fatalf("expected lane %d in a scrolled view, got %s at %+v", index, before.Focused.ID, before.Cursor)
		}
		s.lanes[index] = domain.Record{Kind: "lane", ID: before.Focused.ID, Props: map[string]any{"laneStatus": "merged", "archived": true}}
		p.Do(room, s)
		got := p.Facts(s)
		wantID := s.lanes[min(index+1, 28)].ID
		if got.Cursor.At != min(index, 28) || got.Cursor.ViewTop != before.Cursor.ViewTop || got.Focused.ID != wantID {
			t.Errorf("after archiving %d: got %s at %+v, want %s at %d with top %d", index, got.Focused.ID, got.Cursor, wantID, min(index, 28), before.Cursor.ViewTop)
		}
	}
}
