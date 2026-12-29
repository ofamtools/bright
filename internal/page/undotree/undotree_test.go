package undotree

import (
	"iter"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	tree    domain.UndoTreeSnapshot
	records map[domain.Ref]domain.Record
	search  string
	now     time.Time
}

func (f *fakeSnap) UndoTree() domain.UndoTreeSnapshot { return f.tree }
func (f *fakeSnap) Records(string) iter.Seq[domain.Record] {
	return func(func(domain.Record) bool) {}
}
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := f.records[ref]
	return r, ok
}
func (f *fakeSnap) Latest(string, int) []domain.Record           { return nil }
func (f *fakeSnap) Find(string, string) []domain.Record          { return nil }
func (f *fakeSnap) Schemas() []domain.NounSchema                 { return nil }
func (f *fakeSnap) Count(string) int                             { return 0 }
func (f *fakeSnap) Text(domain.Record, string) string            { return "" }
func (f *fakeSnap) Current(ref domain.Ref) (domain.Record, bool) { return f.Record(ref) }
func (f *fakeSnap) Style(string) (string, string)                { return "◆", "cyan" }
func (f *fakeSnap) LivePanes() iter.Seq[domain.Record]           { return func(func(domain.Record) bool) {} }
func (f *fakeSnap) Workspace(string) []page.Pane                 { return nil }
func (f *fakeSnap) Artifacts(string, string) []domain.Record     { return nil }
func (f *fakeSnap) Starred(domain.Record) bool                   { return false }
func (f *fakeSnap) Now() time.Time                               { return f.now }
func (f *fakeSnap) TaskTitle(string) string                      { return "" }
func (f *fakeSnap) PaneTitle(string) string                      { return "" }
func (f *fakeSnap) ProjectMark(domain.Record) page.ProjectMark   { return page.ProjectMark{} }
func (f *fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (f *fakeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }
func (f *fakeSnap) Pages() iter.Seq2[string, string]   { return func(func(string, string) bool) {} }
func (f *fakeSnap) Search() string                     { return f.search }
func (f *fakeSnap) Flag(string, bool) bool             { return true }
func (f *fakeSnap) Steps(domain.Record) []page.Step    { return nil }
func (f *fakeSnap) Run(domain.Record) page.RunInfo     { return page.RunInfo{} }
func (f *fakeSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.FilterModeSpec{ID: "substring"}
}
func (f *fakeSnap) RecentLines(string, int) []string    { return nil }
func (f *fakeSnap) PaneAlive(string) bool               { return false }
func (f *fakeSnap) LinkedTasks(domain.Ref) []string     { return nil }
func (f *fakeSnap) Relations(string) []domain.Relation  { return nil }
func (f *fakeSnap) TrackedTasks(domain.Ref) []string    { return nil }
func (f *fakeSnap) Replying() (domain.Ref, bool)        { return domain.Ref{}, false }
func (f *fakeSnap) Version() int64                      { return 1 }
func (f *fakeSnap) Epoch() int64                        { return 1 }
func (f *fakeSnap) Graph(domain.Ref, int) page.Graph    { return page.Graph{} }
func (f *fakeSnap) Label(ref domain.Ref) string         { return ref.ID }
func (f *fakeSnap) Projects(domain.Ref) []domain.Record { return nil }
func (f *fakeSnap) MainSize() (int, int, int)           { return 120, 32, 120 }
func (f *fakeSnap) TaskTree() []domain.Record           { return nil }

func sampleSnap() *fakeSnap {
	now := time.Date(2026, 12, 29, 19, 30, 0, 0, time.UTC)
	ref := domain.Ref{Kind: "task", ID: "t-1"}
	rec := domain.Record{Kind: "task", ID: "t-1", Props: map[string]any{"title": "Ship undo tree"}}
	return &fakeSnap{
		now:     now,
		records: map[domain.Ref]domain.Record{ref: rec},
		tree: domain.UndoTreeSnapshot{
			CurrentID:   "un-4",
			BranchCount: 2,
			ForkCount:   1,
			Depth:       3,
			Nodes: []domain.UndoNode{
				{
					ID: "un-1", ParentID: "", Children: []string{"un-2"}, ActiveChildID: "un-2",
					Seq: 1, Kind: "record.created", Ref: ref, RecordTitle: "Start",
					Summary: "Created task: Start", CreatedAt: now.Add(-10 * time.Minute),
					OnActivePath: true, StepsUp: 2, StepsDown: 0,
					Changes: []domain.FieldChange{{Field: "title", After: "Start", Added: true}},
				},
				{
					ID: "un-2", ParentID: "un-1", Children: []string{"un-3", "un-4"}, ActiveChildID: "un-4",
					Seq: 2, Kind: "record.updated", Ref: ref, RecordTitle: "Fork base",
					Summary: "Updated title", CreatedAt: now.Add(-7 * time.Minute),
					OnActivePath: true, StepsUp: 1, StepsDown: 0,
					Changes: []domain.FieldChange{{Field: "title", Before: "Start", After: "Fork base"}},
				},
				{
					ID: "un-3", ParentID: "un-2", Children: nil,
					Seq: 3, Kind: "record.updated", Ref: ref, RecordTitle: "Alt branch",
					Summary: "Updated priority", CreatedAt: now.Add(-4 * time.Minute),
					OnActivePath: false, StepsUp: 1, StepsDown: 1,
					Changes: []domain.FieldChange{{Field: "priority", Before: "low", After: "high"}},
				},
				{
					ID: "un-4", ParentID: "un-2", Children: nil,
					Seq: 4, Kind: "record.updated", Ref: ref, RecordTitle: "Ship undo tree",
					Summary: "Updated title", CreatedAt: now.Add(-1 * time.Minute),
					OnActivePath: true, StepsUp: 0, StepsDown: 0,
					Changes: []domain.FieldChange{{Field: "title", Before: "Fork base", After: "Ship undo tree"}},
				},
			},
		},
	}
}

func renderText(p *Page, s page.Snapshot, w, h int) string {
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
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

func TestUndoTreePageRendersBranchGraphAndInspector(t *testing.T) {
	s := sampleSnap()
	p := newPage()
	out := renderText(p, s, 120, 32)

	for _, want := range []string{
		"Undo Tree",
		"4 nodes · 2 branches · 3 steps from root · 1 forks",
		"All Branches",
		"Active Path",
		"Forks Only",
		"NOW",
		"◉",
		"◆",
		"Fork base",
		"Ship undo tree",
		"Walk Here (Undo/Redo All)",
		"Undo Just This Node",
		"Redo Just This Node",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered screen missing %q:\n%s", want, out)
		}
	}
}

func TestUndoTreePageForkSiblingNavFiltersAndSearch(t *testing.T) {
	s := sampleSnap()
	p := newPage()
	_ = renderText(p, s, 120, 32)

	// Row 0 is un-4 (lane 0, sibling of un-3 on lane 1). Pressing l switches to un-3!
	p.Do(page.Command{Name: "sibling", N: 1}, s)
	f := p.Facts(s)
	if f.Extra["nodeId"] != "un-3" {
		t.Fatalf("after l sibling nav nodeId = %q, want un-3", f.Extra["nodeId"])
	}
	// Pressing h returns to un-4; pressing h again at leftmost focuses side nav!
	p.Do(page.Command{Name: "sibling", N: -1}, s)
	if p.Facts(s).Extra["nodeId"] != "un-4" {
		t.Fatalf("after h back nodeId = %q, want un-4", p.Facts(s).Extra["nodeId"])
	}
	effs := p.Do(page.Command{Name: "sibling", N: -1}, s)
	if len(effs) != 1 {
		t.Fatalf("expected FocusNav effect at leftmost branch, got %#v", effs)
	}
	if _, ok := effs[0].(page.FocusNav); !ok {
		t.Fatalf("expected FocusNav, got %T", effs[0])
	}

	// Pressing } jumps to fork node un-2, then next } jumps to Root ("")!
	p.Do(page.Command{Name: "fork", N: 1}, s)
	if p.Facts(s).Extra["nodeId"] != "un-2" {
		t.Fatalf("after } fork jump nodeId = %q, want un-2", p.Facts(s).Extra["nodeId"])
	}
	p.Do(page.Command{Name: "fork", N: 1}, s)
	if p.Facts(s).Extra["nodeId"] != "" {
		t.Fatalf("after second } fork jump nodeId = %q, want root \"\"", p.Facts(s).Extra["nodeId"])
	}

	// Filter chips via Click: Active Path hides un-3 (alt branch).
	p.Do(page.Click{Kind: "filter", ID: "active"}, s)
	_ = renderText(p, s, 120, 32)
	for _, r := range p.rows {
		if r.node.ID == "un-3" {
			t.Fatalf("Active Path filter should hide alternate branch node un-3")
		}
	}

	// Back to All + live search narrows to priority node un-3.
	p.Do(page.Click{Kind: "filter", ID: "all"}, s)
	s.search = "priority"
	_ = renderText(p, s, 120, 32)
	if len(p.rows) != 1 || p.rows[0].node.ID != "un-3" {
		t.Fatalf("search 'priority' rows = %d (%+v), want only un-3", len(p.rows), p.rows)
	}
}

func TestUndoTreePageDualModeActionEffects(t *testing.T) {
	s := sampleSnap()
	p := newPage()
	_ = renderText(p, s, 120, 32)

	// Walk Here (enter) emits record.undo_goto.
	effs := p.Do(page.Command{Name: "walk"}, s)
	run, ok := effs[0].(page.Run)
	if !ok || run.Action != "record.undo_goto" || run.Args["nodeId"] != "un-4" {
		t.Fatalf("walk effect = %#v, want record.undo_goto un-4", effs)
	}

	// Undo single node (x) emits record.undo_node.
	effs = p.Do(page.Command{Name: "undo_node"}, s)
	run, ok = effs[0].(page.Run)
	if !ok || run.Action != "record.undo_node" || run.Args["nodeId"] != "un-4" {
		t.Fatalf("undo_node effect = %#v, want record.undo_node un-4", effs)
	}

	// Redo single node (a) emits record.redo_node.
	effs = p.Do(page.Command{Name: "redo_node"}, s)
	run, ok = effs[0].(page.Run)
	if !ok || run.Action != "record.redo_node" || run.Args["nodeId"] != "un-4" {
		t.Fatalf("redo_node effect = %#v, want record.redo_node un-4", effs)
	}

	// Clicking step_undo / step_redo emits record.undo / record.redo.
	effs = p.Do(page.Click{Kind: "action", ID: "step_undo"}, s)
	if r, ok := effs[0].(page.Run); !ok || r.Action != "record.undo" {
		t.Fatalf("step_undo click = %#v", effs)
	}
	effs = p.Do(page.Click{Kind: "action", ID: "step_redo"}, s)
	if r, ok := effs[0].(page.Run); !ok || r.Action != "record.redo" {
		t.Fatalf("step_redo click = %#v", effs)
	}

	// Open record (o) emits page.Follow for existing record.
	effs = p.Do(page.Command{Name: "open_record"}, s)
	if fl, ok := effs[0].(page.Follow); !ok || fl.Record.ID != "t-1" {
		t.Fatalf("open_record effect = %#v, want Follow t-1", effs)
	}
}

func TestUndoTreePageOfALongTreeSaysWhatItLeavesOut(t *testing.T) {
	// un-1 and un-2 are too old to be here. un-3 and un-4 came after un-2, on two branches.
	tree := sampleSnap().tree
	tree.Nodes, tree.Total = tree.Nodes[2:], 4
	rows := buildGraph(tree)
	if len(rows) != 3 || rows[0].node.ID != "un-4" || rows[0].lane != 0 || rows[1].lane != 1 {
		t.Fatalf("rows = %+v, want un-4 on lane 0 and un-3 on a lane of its own", rows)
	}
	root := rows[2]
	if root.isCurrent || root.node.StepsUp != 3 || !strings.Contains(root.node.Summary, "2 older changes not shown") {
		t.Fatalf("root = %+v", root)
	}
	s := sampleSnap()
	s.tree = tree
	if out := renderText(newPage(), s, 120, 32); !strings.Contains(out, "2 of 4 nodes") {
		t.Fatalf("the page does not say how many nodes there are:\n%s", out)
	}
}
