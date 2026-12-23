package feed

import (
	"iter"
	"slices"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/composer"
	"bright/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	records  map[string][]domain.Record
	live     []domain.Record
	children map[string][]domain.Record
	alive    map[string]bool
	latest   map[string]time.Time
	recent   map[string][]string
	reply    domain.Ref
	replying bool
	dots     []domain.DotSpec
	dotFocus int
}

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] { return slices.Values(f.records[kind]) }
func (f fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range f.records[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (f fakeSnap) Current(ref domain.Ref) (domain.Record, bool) { return f.Record(ref) }
func (f fakeSnap) LivePanes() iter.Seq[domain.Record]           { return slices.Values(f.live) }
func (f fakeSnap) ChildPanes(id string) []domain.Record         { return f.children[id] }
func (f fakeSnap) PaneAlive(id string) bool                     { return f.alive[id] }
func (f fakeSnap) PaneLatestTurn(id string) time.Time           { return f.latest[id] }
func (f fakeSnap) RecentLines(id string, _ int) []string        { return f.recent[id] }
func (f fakeSnap) LinkedTasks(domain.Ref) []string              { return nil }
func (f fakeSnap) Replying() (domain.Ref, bool)                 { return f.reply, f.replying }
func (f fakeSnap) TaskTitle(id string) string                   { return id }
func (f fakeSnap) PaneTitle(id string) string                   { return id }
func (f fakeSnap) Search() string                               { return "" }
func (f fakeSnap) Flag(string, bool) bool                       { return false }
func (f fakeSnap) Starred(r domain.Record) bool                 { return r.BoolProp("starred") }
func (f fakeSnap) Style(string) (string, string)                { return "◆", "cyan" }
func (f fakeSnap) Artifacts(string, string) []domain.Record     { return nil }
func (f fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return f.dots, render.DotRenderOptions{FocusIdx: f.dotFocus}
}
func (f fakeSnap) FocusedDot() (domain.DotSpec, bool) {
	if f.dotFocus >= 0 && f.dotFocus < len(f.dots) {
		return f.dots[f.dotFocus], true
	}
	return domain.DotSpec{}, false
}

func TestComputeRowCols(t *testing.T) {
	cols := ComputeRowCols(3, 10, 140, 8)
	if cols.Gutter.W != gutterWidth || cols.Card.W != 56 {
		t.Fatalf("unexpected row cols: %+v", cols)
	}
	if cols.Shell.W < 40 || cols.Extra.W < 8 {
		t.Fatalf("missing side shell or extra dots area: %+v", cols)
	}
}

func TestFeedFilteringPagingAndCardModalPTY(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	trA1 := domain.Record{ID: "tr-a1", Kind: "turn", CreatedAt: t0, Props: map[string]any{"prompt": "A1", "paneId": "p-a", "status": "done", "starred": true}}
	trA2 := domain.Record{ID: "tr-a2", Kind: "turn", CreatedAt: t0.Add(time.Minute), Props: map[string]any{"prompt": "A2", "paneId": "p-a", "status": "working", "unread": true}}
	trB1 := domain.Record{ID: "tr-b1", Kind: "turn", CreatedAt: t0.Add(30 * time.Second), Props: map[string]any{"prompt": "B1", "paneId": "p-b", "status": "done"}}
	sh := domain.Record{ID: "p-sh", Kind: "pane", Props: map[string]any{"title": "Shell", "harness": "shell", "runStatus": "idle"}}

	s := fakeSnap{
		records: map[string][]domain.Record{
			"turn":     {trA1, trA2, trB1},
			"question": {{ID: "q-1", Kind: "question", Props: map[string]any{"title": "Q1", "status": "open"}}},
		},
		children: map[string][]domain.Record{"p-a": {sh}},
		alive:    map[string]bool{"p-a": true, "p-sh": true},
		latest:   map[string]time.Time{"p-a": trA2.CreatedAt, "p-b": trB1.CreatedAt},
		dotFocus: -1,
	}

	comp := composer.New()
	fullSpec, modalSpec := Specs(comp)
	p, m := fullSpec.New(), modalSpec.New()

	// Newest pane first; h/l pages pane turns.
	if got := p.Facts(s).Focused.ID; got != "tr-a2" {
		t.Fatalf("focused = %q, want tr-a2", got)
	}
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Focused.ID; got != "tr-a1" {
		t.Fatalf("after h: focused = %q, want tr-a1", got)
	}
	p.Do(page.Column{Step: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "tr-a2" {
		t.Fatalf("after l: focused = %q, want tr-a2", got)
	}

	// Live filter hides dead pane p-b; signals view switches to questions.
	p.Do(Filter("live"), s)
	if sz := p.Facts(s).Cursor.Size; sz != 1 {
		t.Fatalf("live filter size = %d, want 1", sz)
	}
	p.Do(Filter("signals"), s)
	if got := p.Facts(s).Focused.Kind; got != "question" {
		t.Fatalf("signals focused kind = %q, want question", got)
	}
	p.Do(Filter("reset"), s)

	// Card modal cycles 3 views independently and requests primary + side-shell terminals via Canvas.Terminal.
	m.Do(page.Show{Record: trA2}, s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	if p.Facts(s).Extra["view"] != "0" || m.Facts(s).Extra["view"] != "2" {
		t.Fatalf("expected inline view 0 and modal view 2, got inline=%s modal=%s", p.Facts(s).Extra["view"], m.Facts(s).Extra["view"])
	}
	var terms []page.Terminal
	m.Draw(page.Canvas{
		Screen:   render.NewScreen(120, 36),
		Area:     render.Rect{X: 10, Y: 4, W: 100, H: 28},
		Palette:  render.DefaultPalette(),
		Live:     true,
		Terminal: func(tm page.Terminal) { terms = append(terms, tm) },
	}, s)
	if len(terms) != 2 || terms[0].Pane != "p-a" || !terms[0].Focused || terms[1].Pane != "p-sh" || terms[1].Focused {
		t.Fatalf("modal PTY terminals = %+v", terms)
	}

	// Tab focuses side shell; attach emits Attach for side shell.
	m.Do(page.Command{Name: "tab"}, s)
	effs := m.Do(page.Command{Name: "attach"}, s)
	if len(effs) != 1 || effs[0] != (page.Attach{Pane: "p-sh"}) {
		t.Fatalf("attach effects = %+v, want Attach{p-sh}", effs)
	}
}
