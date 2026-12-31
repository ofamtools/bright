package undotree

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	tree   domain.UndoTreeSnapshot
	recs   map[domain.Ref]domain.Record
	now    time.Time
	search string
}

func (f fakeSnap) UndoTree() domain.UndoTreeSnapshot           { return f.tree }
func (f fakeSnap) Record(ref domain.Ref) (domain.Record, bool) { r, ok := f.recs[ref]; return r, ok }
func (f fakeSnap) Label(ref domain.Ref) string                 { return ref.ID }
func (f fakeSnap) Now() time.Time                              { return f.now }
func (f fakeSnap) Search() string                              { return f.search }
func (fakeSnap) FilterMode(string) domain.FilterModeSpec       { return domain.ResolveFilterMode(nil, "") }
func (f fakeSnap) Flag(key string, fallback bool) bool         { return fallback }
func (f fakeSnap) KeyForMode(action, mode string) string       { return "" }
func (f fakeSnap) ShowHints() bool                             { return true }

func sampleBranchingTree() domain.UndoTreeSnapshot {
	t0 := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	ref := domain.Ref{Kind: "task", ID: "task-1"}
	return domain.UndoTreeSnapshot{
		CurrentID:         "n3",
		RootActiveChildID: "n1",
		Total:             4,
		BranchCount:       2,
		ForkCount:         1,
		Depth:             3,
		Nodes: []domain.UndoNode{
			{
				ID: "n1", ParentID: "", ActiveChildID: "n2", Seq: 1, Kind: "record.created",
				Ref: ref, RecordTitle: "Ship Compare Undo", Summary: "Created task: Ship Compare Undo",
				CreatedAt: t0, OnActivePath: true, Children: []string{"n2"},
				Changes: []domain.FieldChange{{Field: "title", After: "Ship Compare Undo", Added: true}},
			},
			{
				ID: "n2", ParentID: "n1", ActiveChildID: "n3", Seq: 2, Kind: "record.updated",
				Ref: ref, RecordTitle: "Ship Compare Undo", Summary: "Updated status: todo -> doing",
				CreatedAt: t0.Add(2 * time.Minute), OnActivePath: true, Children: []string{"n3", "n4"},
				Changes: []domain.FieldChange{{Field: "status", Before: "todo", After: "doing"}},
			},
			{
				ID: "n3", ParentID: "n2", Seq: 3, Kind: "record.updated",
				Ref: ref, RecordTitle: "Ship Compare Undo", Summary: "Updated status: doing -> done",
				CreatedAt: t0.Add(5 * time.Minute), OnActivePath: true,
				Changes: []domain.FieldChange{{Field: "status", Before: "doing", After: "done"}},
			},
			{
				ID: "n4", ParentID: "n2", Seq: 4, Kind: "record.updated",
				Ref: ref, RecordTitle: "Ship Compare Undo", Summary: "Updated priority: high",
				CreatedAt: t0.Add(4 * time.Minute), OnActivePath: false,
				Changes: []domain.FieldChange{{Field: "priority", Before: "med", After: "high"}},
			},
		},
	}
}

func renderFrame(p page.Page, s page.Snapshot, w, h int) string {
	scr := render.NewScreen(w, h)
	area := render.Rect{W: w, H: h}
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: scr, Area: area, Palette: render.DefaultPalette(), Live: true}, s)
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			b.WriteRune(scr.CellAt(x, y).Rune)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestUndoTreeRendersHorizontalCompareGraphAndWalksBranches(t *testing.T) {
	tree := sampleBranchingTree()
	s := fakeSnap{
		tree: tree,
		recs: map[domain.Ref]domain.Record{
			{Kind: "task", ID: "task-1"}: {Kind: "task", ID: "task-1", Props: map[string]any{"title": "Ship Compare Undo"}},
		},
		now: time.Date(2026, 12, 29, 15, 10, 0, 0, time.UTC),
	}
	p := Spec().New()
	frame := renderFrame(p, s, 140, 36)

	// Horizontal Compare graph elements: active branch rail, sibling branch rail, HEAD marker, bottom diff split.
	for _, want := range []string{"Undo tree", "active", "branch-1/task", "PROPERTY DIFF", "Walk Here", "Undo Node", "Redo Node"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("horizontal Undo tree missing %q:\n%s", want, frame)
		}
	}
	if !strings.Contains(frame, "─") {
		t.Fatalf("expected horizontal timeline rails (─) like Compare:\n%s", frame)
	}

	// Moving left (`h`) walks backward along time from n3 -> n2 (fork point).
	p.Do(page.Command{Name: "left"}, s)
	if got := p.Facts(s).Extra["nodeId"]; got != "n2" {
		t.Fatalf("after h/left from n3, nodeId = %q, want n2", got)
	}

	// Pressing enter on n2 emits record.undo_goto for Walk Here (Undo/Redo All).
	eff := p.Do(page.Command{Name: "walk"}, s)
	if len(eff) != 1 {
		t.Fatalf("walk effects = %#v, want 1 Run", eff)
	}
	run, ok := eff[0].(page.Run)
	if !ok || run.Action != "record.undo_goto" || run.Args["nodeId"] != "n2" {
		t.Fatalf("walk effect = %#v, want record.undo_goto n2", eff[0])
	}

	// Moving down (`j`) hops onto the forked branch (branch-1/task -> n4).
	p.Do(page.Command{Name: "down"}, s)
	if got := p.Facts(s).Extra["nodeId"]; got != "n4" {
		t.Fatalf("after j/down to forked branch, nodeId = %q, want n4", got)
	}

	// Single-node cherry undo (`x`) and cherry redo (`a`) target n4 cleanly.
	if effX := p.Do(page.Command{Name: "undo_node"}, s); len(effX) != 1 || effX[0].(page.Run).Action != "record.undo_node" || effX[0].(page.Run).Args["nodeId"] != "n4" {
		t.Fatalf("x effect = %#v, want record.undo_node n4", effX)
	}
	if effA := p.Do(page.Command{Name: "redo_node"}, s); len(effA) != 1 || effA[0].(page.Run).Action != "record.redo_node" || effA[0].(page.Run).Args["nodeId"] != "n4" {
		t.Fatalf("a effect = %#v, want record.redo_node n4", effA)
	}
}

func TestUndoTreeUserAndOtherFiltersUseRealOrigin(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	tree := domain.UndoTreeSnapshot{
		CurrentID:         "n3",
		RootActiveChildID: "n1",
		Total:             3,
		BranchCount:       1,
		Depth:             3,
		Nodes: []domain.UndoNode{
			{
				ID: "n1", ParentID: "", ActiveChildID: "n2", Seq: 1, Kind: "record.updated",
				Ref: domain.Ref{Kind: "task", ID: "task-1"}, Summary: "Edited task title",
				Origin: domain.MutationOriginUser, OriginDetail: "tui",
				CreatedAt: t0, OnActivePath: true, Children: []string{"n2"},
				Changes: []domain.FieldChange{{Field: "title", Before: "Old", After: "New"}},
			},
			{
				ID: "n2", ParentID: "n1", ActiveChildID: "n3", Seq: 2, Kind: "record.updated",
				Ref: domain.Ref{Kind: "task", ID: "task-1"}, Summary: "Agent updated status",
				Origin: domain.MutationOriginAgent, OriginDetail: "pane-77",
				CreatedAt: t0.Add(time.Minute), OnActivePath: true, Children: []string{"n3"},
				Changes: []domain.FieldChange{{Field: "status", Before: "todo", After: "doing"}},
			},
			{
				ID: "n3", ParentID: "n2", Seq: 3, Kind: "record.updated",
				Ref: domain.Ref{Kind: "task", ID: "task-1"}, Summary: "Edited task status",
				Origin: domain.MutationOriginUser, OriginDetail: "web",
				CreatedAt: t0.Add(2 * time.Minute), OnActivePath: true,
				Changes: []domain.FieldChange{{Field: "status", Before: "doing", After: "done"}},
			},
		},
	}

	userIdx := buildUndoGraph(tree, filterUser)
	if userIdx.shownNodes != 2 || userIdx.userCount != 2 || userIdx.otherCount != 1 {
		t.Fatalf("User filter counts: shown=%d user=%d other=%d, want 2/2/1", userIdx.shownNodes, userIdx.userCount, userIdx.otherCount)
	}
	if _, hasAgent := userIdx.byHash["n2"]; hasAgent {
		t.Fatal("agent node n2 should be filtered out in User mode")
	}
	if userIdx.parentOf["n3"] != "n1" {
		t.Fatalf("n3 parent after compressing n2 = %q, want n1", userIdx.parentOf["n3"])
	}

	otherIdx := buildUndoGraph(tree, filterOther)
	if _, hasAgent := otherIdx.byHash["n2"]; !hasAgent {
		t.Fatal("agent node n2 must be visible in Other mode")
	}
	if _, hasOldUser := otherIdx.byHash["n1"]; hasOldUser {
		t.Fatal("non-current user node n1 should be filtered out in Other mode")
	}

	p := Spec().New()
	s := fakeSnap{tree: tree, now: t0.Add(5 * time.Minute)}
	frame := renderFrame(p, s, 140, 36)
	for _, want := range []string{"User", "Other", "user", "Origin", "user (web)", "Undo Other"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Undo tree missing %q:\n%s", want, frame)
		}
	}
	// Move left onto agent node n2 and verify agent badge + detail.
	p.Do(page.Command{Name: "left"}, s)
	frameAgent := renderFrame(p, s, 140, 36)
	for _, want := range []string{"agent", "agent (pane-77)"} {
		if !strings.Contains(frameAgent, want) {
			t.Fatalf("Undo tree focused on agent node missing %q:\n%s", want, frameAgent)
		}
	}
}

func TestRetentionClicksUseCatalogFormAndConfirmation(t *testing.T) {
	p := Spec().New()
	s := fakeSnap{tree: sampleBranchingTree()}
	prune := p.Do(page.Click{Kind: "action", ID: "prune"}, s)
	if len(prune) != 1 || prune[0].(page.Ask).Action != "undo.prune" {
		t.Fatalf("prune: %#v", prune)
	}
	clear := p.Do(page.Click{Kind: "action", ID: "clear"}, s)
	if len(clear) != 1 || clear[0].(page.Bound).Action != "undo.clear" {
		t.Fatalf("clear: %#v", clear)
	}
}

func TestMinorModeGuardsAndNoKeysFirst(t *testing.T) {
	if Spec().KeysFirst {
		t.Fatal("undotree Spec must not set KeysFirst")
	}
	p := Spec().New()
	s := fakeSnap{tree: sampleBranchingTree()}
	if got := p.Facts(s).Guards["graph"]; got != "true" {
		t.Fatalf("Guards[graph] = %q, want true", got)
	}
}

func TestUndoTreeLiveSearchFiltersGraph(t *testing.T) {
	p := Spec().New().(*Page)
	s := fakeSnap{tree: sampleBranchingTree()}
	f := p.Facts(s)
	if f.ModeFor != "*" {
		t.Fatalf("ModeFor = %q, want *", f.ModeFor)
	}
	unfiltered := len(p.idx.byHash)
	s.search = "Ship Compare"
	p.Facts(s)
	if len(p.idx.byHash) >= unfiltered {
		t.Fatalf("search should narrow graph nodes: got %d, unfiltered %d", len(p.idx.byHash), unfiltered)
	}
	if _, ok := p.idx.byHash["n1"]; !ok {
		t.Fatalf("matching node n1 missing after search: %+v", p.idx.byHash)
	}
}

func TestUndoTreeShowsLoadingBeforeFirstSnapshotCompletes(t *testing.T) {
	p := Spec().New()
	loadingFrame := renderFrame(p, fakeSnap{tree: domain.UndoTreeSnapshot{Loading: true}}, 140, 36)
	if !strings.Contains(loadingFrame, "Reading the undo tree") {
		t.Fatalf("expected loading placeholder while initial snapshot is pending:\n%s", loadingFrame)
	}
	emptyFrame := renderFrame(p, fakeSnap{tree: domain.UndoTreeSnapshot{Loading: false}}, 140, 36)
	if !strings.Contains(emptyFrame, "No recorded mutations yet") {
		t.Fatalf("expected empty-state copy once initial load finishes with 0 nodes:\n%s", emptyFrame)
	}
}
