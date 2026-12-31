package agents

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// world has six panes, p0 to p5: the even ones in task a, the others in task b. Each pane
// has the same number of artifacts.
type world struct {
	page.Snapshot // unused methods
	layout        string
	artifacts     int
}

func (world) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (world) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w world) Workspace(taskID string) []page.Pane {
	var out []page.Pane
	for i := range 6 {
		if task := []string{"a", "b"}[i%2]; taskID == "" || taskID == task {
			out = append(out, page.Pane{Record: domain.Record{Kind: "pane", ID: fmt.Sprintf("p%d", i)}, Task: task})
		}
	}
	return out
}

func (w world) Artifacts(paneID, _ string) []domain.Record {
	out := make([]domain.Record, w.artifacts)
	for i := range out {
		out[i] = domain.Record{Kind: "link", ID: fmt.Sprintf("%s-link%d", paneID, i)}
	}
	return out
}

func (w world) PaneLayout() string                     { return w.layout }
func (w world) Records(string) iter.Seq[domain.Record] { return slices.Values([]domain.Record(nil)) }
func (w world) Flag(name string, fallback bool) bool {
	if name == domain.NestedPaneNavSetting {
		return false
	}
	return fallback
}
func (w world) TaskTitle(id string) string    { return id }
func (w world) Search() string                { return "" }
func (w world) Version() int64                { return 0 }
func (w world) Epoch() int64                  { return 0 }
func (w world) Starred(domain.Record) bool    { return false }
func (w world) Style(string) (string, string) { return "L", "cyan" }
func (w world) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}

func focused(p page.Page, s page.Snapshot) string { return p.Facts(s).Focused.ID }

// draw settles and draws a page, and returns its screen and the terminals it asked for.
func draw(p page.Page, s page.Snapshot, w, h int) (*render.Screen, []page.Terminal) {
	var asked []page.Terminal
	sc := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{
		Screen: sc, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true,
		Terminal: func(t page.Terminal) { asked = append(asked, t) },
	}, s)
	return sc, asked
}

func TestWorkspaceAndJump(t *testing.T) {
	s, p := world{}, Spec().New()
	p.Do(Pane(3), s)
	p.Do(Workspace("b"), s)
	if got := focused(p, s); got != "p1" {
		t.Fatalf("a new workspace must start at its first pane, got %s", got)
	}
	p.Do(Jump("p5"), s)
	if f := p.Facts(s); f.Focused.ID != "p5" || f.Extra["workspace"] != "b" {
		t.Fatalf("a pane of the workspace must not leave it, got %+v", f)
	}
	p.Do(Sidebar(), s)
	p.Do(Jump("p4"), s)
	if f := p.Facts(s); f.Focused.ID != "p4" || f.Extra["workspace"] != "" || f.Extra["focus"] != "terminals" {
		t.Fatalf("a pane from elsewhere must show all panes and take the focus, got %+v", f)
	}
}

func TestSidebarHasItsOwnCursor(t *testing.T) {
	s, p := world{artifacts: 3}, Spec().New()
	p.Do(Pane(2), s)
	p.Do(page.Window{Step: 1}, s)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Column{Step: 1}, s) // only moves between terminals
	if f := p.Facts(s); f.Focused.ID != "p2-link1" || f.Pane != 2 || f.Cursor.Size != 3 {
		t.Fatalf("the sidebar must select artifacts and leave the pane, got %+v", f)
	}
	p.Do(page.Window{Step: -1}, s)
	p.Do(page.Column{Step: 1}, s)
	if got := focused(p, s); got != "p3" {
		t.Fatalf("a column motion must select the next pane, got %s", got)
	}
}

func TestSidebarScrollsToItsCursor(t *testing.T) {
	const w, h = 120, 24
	s, p := world{artifacts: 40}, Spec().New()
	p.Do(Sidebar(), s)
	p.Do(page.Select{Index: 39}, s)
	sc, _ := draw(p, s, w, h)
	if last := sc.CellAt(w-sidebarW+1, h-2).Rune; last != '▌' {
		t.Fatalf("the last line must be the focused last artifact, got %q", last)
	}
}

// The terminals decide the size of the real panes.
func TestTerminalsForEachLayout(t *testing.T) {
	at := func(id string, x, y, w, h int, focused bool) page.Terminal {
		return page.Terminal{Pane: id, Area: render.Rect{X: x, Y: y, W: w, H: h}, Focused: focused}
	}
	for layout, want := range map[string][]page.Terminal{
		// Pane p5 is on the second page of four: a dock line holds the others.
		"grid":    {at("p4", 1, 3, 38, 25, false), at("p5", 41, 3, 38, 25, true)},
		"columns": {at("p4", 1, 3, 38, 25, false), at("p5", 41, 3, 38, 25, true)},
		"stack":   {at("p5", 1, 3, 42, 25, true), at("p4", 45, 3, 34, 25, false)},
		"focus":   {at("p5", 1, 3, 78, 26, true)},
	} {
		s, p := world{layout: layout}, Spec().New()
		p.Do(Pane(5), s)
		if _, got := draw(p, s, 80, 30); !reflect.DeepEqual(got, want) {
			t.Errorf("%s asked for %+v, want %+v", layout, got, want)
		}
	}
	s, p := world{layout: "grid"}, Spec().New()
	p.Do(Zoom(), s)
	if _, got := draw(p, s, 120, 30); !reflect.DeepEqual(got, []page.Terminal{at("p0", 1, 3, 118, 26, true)}) {
		t.Errorf("zoom must fill the page with one pane, got %+v", got)
	}
}

type countWorld struct {
	world
	count int
}

func (w countWorld) Workspace(string) []page.Pane {
	out := make([]page.Pane, w.count)
	for i := range w.count {
		out[i] = page.Pane{Record: domain.Record{Kind: "pane", ID: fmt.Sprintf("p%d", i)}}
	}
	return out
}

func TestEmptySlotFocusableWhenEmptyAndIn3PaneGrid(t *testing.T) {
	// 1. Empty workspace: default focus is the "+ New Terminal" slot and Enter spawns a terminal.
	empty := countWorld{world: world{layout: "grid"}, count: 0}
	p := Spec().New()
	f := p.Facts(empty)
	if f.Extra["emptySlot"] != "true" || f.Cursor.Size != 1 {
		t.Fatalf("empty workspace must focus emptySlot with Size=1, got %+v", f)
	}
	effs := p.Do(page.Command{Name: "spawn_terminal"}, empty)
	if len(effs) != 1 {
		t.Fatalf("expected QuickTerminal effect, got %+v", effs)
	}
	if _, ok := effs[0].(page.QuickTerminal); !ok {
		t.Fatalf("expected QuickTerminal effect, got %T", effs[0])
	}
	if _, terms := draw(p, empty, 120, 30); len(terms) != 0 {
		t.Fatalf("empty workspace should ask for 0 terminals, got %d", len(terms))
	}

	// 2. 3-pane 2x2 grid: 4th quadrant (index 3) is focusable and asks for QuickTerminal on Enter.
	three := countWorld{world: world{layout: "grid"}, count: 3}
	p = Spec().New()
	p.Do(Pane(2), three)
	p.Do(page.Column{Step: 1}, three) // step right onto blank 4th quadrant!
	f = p.Facts(three)
	if f.Pane != 3 || f.Extra["emptySlot"] != "true" || f.HasFocused {
		t.Fatalf("expected cursor on blank 4th grid slot (pane=3, emptySlot=true), got %+v", f)
	}
	_, terms := draw(p, three, 120, 30)
	if len(terms) != 3 {
		t.Fatalf("3-pane grid with 4th empty slot must still draw 3 terminals, got %d", len(terms))
	}
	for _, tm := range terms {
		if tm.Focused {
			t.Fatalf("no real terminal should be focused while cursor is on empty 4th slot: %+v", tm)
		}
	}
	effs = p.Do(page.Command{Name: "spawn_terminal"}, three)
	if len(effs) != 1 {
		t.Fatalf("expected QuickTerminal from 4th slot, got %+v", effs)
	}
}

func TestViewportTerminalsAndSidebar(t *testing.T) {
	// 6 panes in grid: page 1 = [0,3], page 2 = [4,5]
	s, p := world{layout: "grid", artifacts: 30}, Spec().New()
	c := p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom != 3 {
		t.Fatalf("page 1 viewport = [%d,%d] has=%v, want [0,3]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
	p.Do(Pane(4), s)
	c = p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 4 || c.ViewBottom != 5 {
		t.Fatalf("page 2 viewport = [%d,%d] has=%v, want [4,5]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
	// Zoomed shows only active pane [4,4]
	p.Do(Zoom(), s)
	c = p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 4 || c.ViewBottom != 4 {
		t.Fatalf("zoomed viewport = [%d,%d] has=%v, want [4,4]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
	p.Do(Unzoom(), s)

	// 3-pane grid includes empty 4th slot -> [0, 3]
	three := countWorld{world: world{layout: "grid"}, count: 3}
	p3 := Spec().New()
	c = p3.Facts(three).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom != 3 {
		t.Fatalf("3-pane grid viewport = [%d,%d] has=%v, want [0,3]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}

	// Sidebar artifacts viewport tracks scrolled window
	p.Do(Sidebar(), s)
	p.Do(page.Settle{W: 120, H: 20}, s)
	c = p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom >= 29 {
		t.Fatalf("sidebar initial viewport = [%d,%d] has=%v", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
	p.Do(page.Select{Index: 29}, s)
	c = p.Facts(s).Cursor
	if c.ViewTop == 0 || c.ViewBottom != 29 {
		t.Fatalf("sidebar scrolled viewport = [%d,%d], want top>0 bottom=29", c.ViewTop, c.ViewBottom)
	}
}
