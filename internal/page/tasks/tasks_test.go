package tasks

import (
	"cmp"
	"errors"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type fakeSnap struct {
	page.Snapshot
	records    map[string][]domain.Record
	live       []domain.Record
	panes      []page.Pane
	tails      map[string][]string
	links      map[domain.Ref][]string
	tracks     map[domain.Ref][]string
	relations  []domain.Relation
	projects   map[domain.Ref][]domain.Record
	taskTree   []domain.Record
	filterMode string
	flags      map[string]bool
	layout     string // ui.tasks_layout; the older tests describe "split"
	w, h, fw   int
	version    int64
	reads      int // of the turns
	now        time.Time
}

func newFakeSnap() *fakeSnap {
	return &fakeSnap{
		records:  map[string][]domain.Record{},
		tails:    map[string][]string{},
		links:    map[domain.Ref][]string{},
		tracks:   map[domain.Ref][]string{},
		projects: map[domain.Ref][]domain.Record{},
		flags:    map[string]bool{"ui.tasks_hub_split": true, "ui.tasks_lane_strip": true},
		layout:   "split",
		w:        140, h: 40, fw: 140,
		now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
	}
}

func (f *fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	if kind == "turn" {
		f.reads++
	}
	if kind == "setting" && f.layout != "" {
		layout := domain.Record{Kind: "setting", ID: "ui.tasks_layout", Props: map[string]any{"value": f.layout}}
		return slices.Values(append(slices.Clone(f.records[kind]), layout))
	}
	return slices.Values(f.records[kind])
}
func (f *fakeSnap) LivePanes() iter.Seq[domain.Record] { return slices.Values(f.live) }
func (f *fakeSnap) Workspace(string) []page.Pane       { return f.panes }
func (f *fakeSnap) TaskTree() []domain.Record {
	if len(f.taskTree) > 0 {
		return f.taskTree
	}
	return f.records["task"]
}
func (f *fakeSnap) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), cmp.Or(f.filterMode, "substring"))
}
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range f.records[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (f *fakeSnap) Latest(kind string, limit int) []domain.Record {
	recs := f.records[kind]
	if limit > 0 && len(recs) > limit {
		return recs[:limit]
	}
	return recs
}
func (f *fakeSnap) Projects(ref domain.Ref) []domain.Record { return f.projects[ref] }
func (f *fakeSnap) ProjectMark(r domain.Record) page.ProjectMark {
	for cur, own := r, true; cur.ID != ""; own = false {
		if ps := f.projects[cur.Ref()]; len(ps) > 0 {
			return page.ProjectMark{Title: ps[0].Title(), Color: render.DefaultPalette().Violet, Inherited: !own, Assigned: true}
		}
		cur, _ = f.Record(domain.Ref{Kind: "task", ID: cur.StringProp("parentId")})
	}
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}
func (f *fakeSnap) Replying() (domain.Ref, bool)          { return domain.Ref{}, false }
func (f *fakeSnap) Schemas() []domain.NounSchema          { return nil }
func (f *fakeSnap) Find(string, string) []domain.Record   { return nil }
func (f *fakeSnap) MainSize() (int, int, int)             { return f.w, f.h, f.fw }
func (f *fakeSnap) RecentLines(id string, _ int) []string { return f.tails[id] }
func (f *fakeSnap) Now() time.Time                        { return f.now }
func (f *fakeSnap) Search() string                        { return "" }
func (f *fakeSnap) Starred(r domain.Record) bool          { return r.BoolProp("starred") }
func (f *fakeSnap) PaneTitle(id string) string            { return "Pane " + id }
func (f *fakeSnap) TaskTitle(id string) string            { return "Task " + id }
func (f *fakeSnap) Style(string) (string, string)         { return "◆", "cyan" }
func (f *fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff}
}
func (f *fakeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }
func (f *fakeSnap) Flag(k string, fallback bool) bool {
	if v, ok := f.flags[k]; ok {
		return v
	}
	return fallback
}
func (f *fakeSnap) LinkedTasks(ref domain.Ref) []string { return f.links[ref] }
func (f *fakeSnap) Relations(edge string) []domain.Relation {
	if edge == "" {
		return f.relations
	}
	var out []domain.Relation
	for _, r := range f.relations {
		if r.Edge == edge {
			out = append(out, r)
		}
	}
	return out
}
func (f *fakeSnap) Version() int64                       { return f.version }
func (f *fakeSnap) Epoch() int64                         { return f.version }
func (f *fakeSnap) TrackedTasks(ref domain.Ref) []string { return f.tracks[ref] }

func rec(kind, id string, props map[string]any) domain.Record {
	return domain.Record{Kind: kind, ID: id, Props: props}
}

func screenPlain(scr *render.Screen) string {
	w, h := scr.Size()
	var sb strings.Builder
	for y := range h {
		for x := range w {
			c := scr.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestOutlinerViewsTodayFilterAndSharedModalEdit(t *testing.T) {
	fullSpec, modalSpec := Specs()
	full := fullSpec.New()
	modal := modalSpec.New()
	s := newFakeSnap()
	today := s.now.Local().Format(domain.DateISO)
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Active task", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Blocked today", "status": "blocked", "priority": "p0", "level": 1, "todayDate": today, "todayHistory": []string{today}}),
		rec("task", "t3", map[string]any{"title": "Done task", "status": "done", "priority": "p2", "level": 1}),
	}

	// Cycle view to needs_you -> only blocked task t2.
	full.Do(HubAction("task.hub_cycle_view", "needs_you"), s)
	if f := full.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "t2" {
		t.Fatalf("needs_you view = size %d focused %s, want t2", f.Cursor.Size, f.Focused.ID)
	}
	// Modal always sees all tasks unfiltered.
	if mf := modal.Facts(s); mf.Cursor.Size != 3 {
		t.Fatalf("modal size = %d, want 3", mf.Cursor.Size)
	}

	// Reset view and filter to Today.
	full.Do(HubAction("task.hub_cycle_view", "all"), s)
	full.Do(page.Command{Name: "toggle_today"}, s)
	if f := full.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "t2" || f.Extra["todayDate"] != today {
		t.Fatalf("today filter = size %d focused %s date %q", f.Cursor.Size, f.Focused.ID, f.Extra["todayDate"])
	}
	full.Do(page.Command{Name: "toggle_today"}, s)

	// Start editing in modal, type text, close modal -> commits Patch + Mode{false} + Close.
	modal.Do(page.Select{Index: 0}, s)
	eff := modal.Do(page.Command{Name: "edit", Arg: "A"}, s)
	if len(eff) != 1 || eff[0] != (page.Mode{Insert: true}) {
		t.Fatalf("start edit effects = %#v", eff)
	}
	modal.Do(page.Type{Rune: '!'}, s)
	if !full.Facts(s).Editing || full.Facts(s).Extra["editText"] != "Active task!" {
		t.Fatalf("shared edit state not visible on full page: %+v", full.Facts(s).Extra)
	}
	closeEff := modal.Do(CloseModal(), s)
	if len(closeEff) != 3 {
		t.Fatalf("close modal while editing effects = %#v, want Mode+Patch+Close", closeEff)
	}
	patch, ok := closeEff[1].(page.Patch)
	if !ok || patch.Ref.ID != "t1" || patch.Props["title"] != "Active task!" {
		t.Fatalf("commit patch = %#v", closeEff[1])
	}
	if _, ok := closeEff[2].(page.Close); !ok {
		t.Fatalf("expected Close effect last, got %#v", closeEff[2])
	}

	// Insert relative -> Created enters edit mode -> backspace on empty merges into previous task.
	insEff := full.Do(page.Command{Name: "insert_below"}, s)
	if len(insEff) != 1 {
		t.Fatalf("insert_below effects = %#v", insEff)
	}
	blank := rec("task", "t-new", map[string]any{"title": "", "status": "todo", "level": 1})
	s.records["task"] = []domain.Record{s.records["task"][0], blank, s.records["task"][1], s.records["task"][2]}
	s.version++
	full.Do(page.Created{Record: blank}, s)
	if !full.Facts(s).Editing || full.Facts(s).Extra["editID"] != "t-new" {
		t.Fatalf("expected editing t-new after Created, got %+v", full.Facts(s).Extra)
	}
	mergeEff := full.Do(page.Edit{Op: "backspace"}, s)
	if len(mergeEff) != 2 || mergeEff[0] != (page.Delete{Ref: blank.Ref()}) || mergeEff[1] != (page.Mode{Insert: true}) {
		t.Fatalf("merge blank effects = %#v", mergeEff)
	}
	if full.Facts(s).Extra["editID"] != "t1" || full.Facts(s).Extra["editText"] != "Active task" {
		t.Fatalf("merge should jump to previous task t1, got %+v", full.Facts(s).Extra)
	}
}

func TestHubTabsActivateInsetAndComposer(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	tk := rec("task", "t1", map[string]any{"title": "Ship hub", "status": "in_progress", "priority": "p1", "level": 1})
	live := rec("pane", "p1", map[string]any{"title": "Builder", "harness": "claude", "runStatus": "running", "alive": true, "taskId": "t1"})
	doc := rec("document", "d1", map[string]any{"title": "Spec", "path": "docs/spec.md", "taskId": "t1"})
	q := rec("decision", "q1", map[string]any{"title": "Ship it?", "status": "open", "taskId": "t1"})
	tr := rec("turn", "tr1", map[string]any{"title": "Turn 1", "prompt": "Line one\nLine two", "response": "Done", "status": "done", "paneId": "p1", "taskId": "t1"})
	s.records["task"] = []domain.Record{tk}
	s.records["document"] = []domain.Record{doc}
	s.records["decision"] = []domain.Record{q}
	s.records["turn"] = []domain.Record{tr}
	s.live = []domain.Record{live}
	s.panes = []page.Pane{{Record: live, Task: "t1"}}
	s.tails["p1"] = []string{"running tests..."}

	// Move focus to hub and verify Facts.Insets + row activation.
	p.Do(page.Column{Step: 1}, s)
	if f := p.Facts(s); !f.Insets || f.Extra["hubFocus"] != "true" {
		t.Fatalf("expected hub focus with Insets, got %+v", f)
	}
	// Overview has q1 (NEEDS YOU), p1, d1, tr1 -> activating p1 emits Attach{OnAgents: true}.
	if f := p.Facts(s); f.Focused.ID != "q1" {
		t.Fatalf("the open question must come first, got %s", f.Focused.ID)
	}
	p.Do(page.Show{Record: live}, s)
	if eff := p.Do(page.Command{Name: "hub_activate"}, s); len(eff) != 1 || eff[0] != (page.Attach{Pane: "p1", OnAgents: true}) {
		t.Fatalf("activate live pane = %#v", eff)
	}
	// Show moves hub cursor to turn tr1; activating expands it in place.
	p.Do(page.Show{Record: tr}, s)
	if f := p.Facts(s); f.Focused.ID != "tr1" {
		t.Fatalf("Show(tr1) focused %s", f.Focused.ID)
	}
	if eff := p.Do(page.Command{Name: "hub_activate"}, s); len(eff) != 1 {
		t.Fatalf("activate turn = %#v", eff)
	}
	// Show moves to either record. Opening it skips history.
	p.Do(page.Show{Record: q}, s)
	if eff := p.Do(page.Command{Name: "hub_activate"}, s); len(eff) != 1 {
		t.Fatalf("activate question = %#v", eff)
	} else if f, ok := eff[0].(page.Open); !ok || f.Ref != q.Ref() || !f.NoHistory {
		t.Fatalf("activate question = %#v", eff[0])
	}
	p.Do(page.Show{Record: doc}, s)
	if eff := p.Do(page.Command{Name: "hub_activate"}, s); len(eff) != 1 {
		t.Fatalf("activate doc = %#v", eff)
	} else if o, ok := eff[0].(page.Open); !ok || o.Ref != doc.Ref() || !o.NoHistory {
		t.Fatalf("activate doc = %#v", eff[0])
	}

	// Render with a reply inset below tr1 and verify inset callback is invoked.
	p.Do(FocusHub(4), s) // Thread tab
	p.Do(page.Settle{W: 140, H: 36}, s)
	scr := render.NewScreen(140, 36)
	pal := render.DefaultPalette()
	insetDrawn := false
	inset := page.NewInset(tr.Ref(),
		func(w, room int) (int, int) { return 3, 3 },
		func(r render.Rect) {
			insetDrawn = true
			scr.DrawText(r.X, r.Y, r.W, "REPLY BOX", pal.Focus, pal.Surface, 0)
		},
	)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 36}, Palette: pal, Live: true, Inset: inset}, s)
	if !insetDrawn || !strings.Contains(screenPlain(scr), "REPLY BOX") {
		t.Fatalf("expected reply inset drawn inside Hub thread:\n%s", screenPlain(scr))
	}

	// Compose, save draft, fail send (keeps draft), then succeed (clears draft & appends history).
	p.Do(HubAction("task.hub_compose", ""), s)
	for _, r := range "hello" {
		p.Do(page.Type{Rune: r}, s)
	}
	sendEff := p.Do(page.Command{Name: "hub_send"}, s)
	if len(sendEff) != 2 {
		t.Fatalf("hub_send effects = %#v", sendEff)
	}
	runEff, ok := sendEff[1].(page.Run)
	if !ok || runEff.Action != "task.send_prompt" || runEff.Args["text"] != "hello" {
		t.Fatalf("hub_send Run = %#v", sendEff[1])
	}
	// Failure keeps draft.
	p.Do(page.Finished{Action: "task.send_prompt", Err: errors.New("boom")}, s)
	p.Do(HubAction("task.hub_compose", ""), s)
	if got := p.Facts(s).Extra["editText"]; got != "hello" {
		t.Fatalf("failed send lost draft: %q", got)
	}
	// Success clears draft and records history.
	p.Do(page.Command{Name: "hub_send"}, s)
	p.Do(page.Finished{Action: "task.send_prompt"}, s)
	p.Do(HubAction("task.hub_compose", ""), s)
	if got := p.Facts(s).Extra["editText"]; got != "" {
		t.Fatalf("successful send kept draft: %q", got)
	}
	p.Do(page.Edit{Op: "previous"}, s)
	if got := p.Facts(s).Extra["editText"]; got != "hello" {
		t.Fatalf("history previous = %q, want hello", got)
	}

	// Target picker emits Pick and applying set_target updates target display.
	p.Do(page.Command{Name: "hub_stop"}, s)
	pickEff := p.Do(HubAction("task.hub_pick_target", ""), s)
	if len(pickEff) != 1 {
		t.Fatalf("pick target effects = %#v", pickEff)
	}
	pk, ok := pickEff[0].(page.Pick)
	if !ok || pk.Arg != "set_target:t1" || len(pk.Choices) < 2 {
		t.Fatalf("pick target = %#v", pickEff[0])
	}
	p.Do(page.Command{Name: pk.Arg, Arg: "__new__"}, s)
	scr2 := render.NewScreen(140, 36)
	p.Draw(page.Canvas{Screen: scr2, Area: render.Rect{W: 140, H: 36}, Palette: pal, Live: true}, s)
	if !strings.Contains(screenPlain(scr2), "Target: New claude pane") {
		t.Fatalf("expected explicit New target rendered:\n%s", screenPlain(scr2))
	}
}

func TestTheHubReadsRecordsOnlyWhenSomethingChanged(t *testing.T) {
	s := newFakeSnap()
	s.records["task"] = []domain.Record{rec("task", "t1", map[string]any{"title": "One"})}
	for _, id := range []string{"a", "b", "c"} {
		s.records["turn"] = append(s.records["turn"], rec("turn", id, map[string]any{"taskId": "t1", "prompt": id}))
	}
	full, _ := Specs()
	p := full.New()
	p.Do(FocusHub(threadTab), s)
	p.Facts(s)
	before := s.reads
	for i := range 20 {
		p.Do(page.Select{Index: i % 3}, s)
		p.Facts(s)
	}
	if s.reads != before {
		t.Errorf("20 moves read every thread %d more times, want 0", s.reads-before)
	}

	s.records["turn"] = append(s.records["turn"], rec("turn", "d", map[string]any{"taskId": "t1"}))
	s.version++
	if n := p.Facts(s).Cursor.Size; n != 4 {
		t.Errorf("after a new thread the hub has %d rows, want 4", n)
	}
	s.panes = []page.Pane{{Record: rec("pane", "live", map[string]any{"taskId": "t1", "title": "Live"})}}
	p.Do(FocusHub(2), s)
	if n := p.Facts(s).Cursor.Size; n != 1 {
		t.Errorf("after a pane started the Panes tab has %d rows, want 1", n)
	}
}

func TestFixedLaneSpotsEdgeCases(t *testing.T) {
	s := newFakeSnap()
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	mkLane := func(id string, at time.Time, props map[string]any) domain.Record {
		r := rec("lane", id, props)
		r.CreatedAt = at
		return r
	}
	s.records["task"] = []domain.Record{
		rec("task", "t-both", map[string]any{"title": "Both"}),
		rec("task", "t-grand", map[string]any{"title": "Grand"}),
		rec("task", "t-cyc", map[string]any{"title": "Cycle"}),
	}
	s.records["lane"] = []domain.Record{
		// Same CreatedAt -> tie-break by ID (sub-1 before sub-2).
		mkLane("sub-2", t0.Add(time.Second), map[string]any{"title": "Sub 2", "laneStatus": "blocked", "parentId": "root"}),
		mkLane("root", t0, map[string]any{"title": "Root", "laneStatus": "running", "taskId": "t-both"}),
		mkLane("sub-1", t0.Add(time.Second), map[string]any{"title": "Sub 1", "laneStatus": "done", "parentId": "root", "taskId": "t-both"}),
		mkLane("grand", t0.Add(2*time.Second), map[string]any{"title": "Grand", "laneStatus": "review", "parentId": "sub-1"}),
		// Missing parent -> root itself.
		mkLane("orphan", t0.Add(3*time.Second), map[string]any{"title": "Orphan", "laneStatus": "done", "parentId": "gone"}),
		// Tail feeding into a cycle: tail -> c1 <-> c2.
		mkLane("tail", t0.Add(4*time.Second), map[string]any{"title": "Tail", "laneStatus": "planned", "parentId": "c1", "taskId": "t-cyc"}),
		mkLane("c1", t0.Add(5*time.Second), map[string]any{"title": "C1", "laneStatus": "running", "parentId": "c2"}),
		mkLane("c2", t0.Add(6*time.Second), map[string]any{"title": "C2", "laneStatus": "done", "parentId": "c1"}),
	}
	s.links[domain.Ref{Kind: "lane", ID: "grand"}] = []string{"t-grand"}
	s.tracks[domain.Ref{Kind: "lane", ID: "orphan"}] = []string{"t-grand"}

	var memo hubMemo
	pal := render.DefaultPalette()
	renderStrip := func(task domain.Record) (string, []vt.Color) {
		b, ok := memo.laneStrip(task, s)
		if !ok {
			return "", nil
		}
		scr := render.NewScreen(40, 1)
		scr.BeginFrame(pal.Bg)
		b.DrawInline(scr, 0, 0, 40, pal, pal.Bg)
		var marks strings.Builder
		var cols []vt.Color
		for x := range 40 {
			c := scr.CellAt(x, 0)
			if c.Rune == '▪' || c.Rune == '▫' {
				marks.WriteRune(c.Rune)
				cols = append(cols, c.FG)
			} else if marks.Len() > 0 && x+1 < 40 && (scr.CellAt(x+1, 0).Rune == '▪' || scr.CellAt(x+1, 0).Rune == '▫' || scr.CellAt(x+1, 0).Rune == ' ') {
				marks.WriteByte(' ')
			}
		}
		return strings.TrimRight(marks.String(), " "), cols
	}

	// Linked to both root and sub-1 -> one chip, all spots own, in (CreatedAt, ID) order.
	if marks, cols := renderStrip(s.records["task"][0]); marks != "▪▪▪" || !slices.Equal(cols, []vt.Color{pal.Amber, pal.Emerald, pal.Rose}) {
		t.Fatalf("t-both strip = %q %v, want ▪▪▪ [Amber Emerald Rose]", marks, cols)
	}

	// Linked via LinkedTasks to sub-sub-lane -> lights up sub-1's spot only; plus orphan root via TrackedTasks.
	if marks, cols := renderStrip(s.records["task"][1]); marks != "▪▪▪  ▪" || !slices.Equal(cols, []vt.Color{pal.Border, pal.Emerald, pal.Border, pal.Emerald}) {
		t.Fatalf("t-grand strip = %q %v, want %q [Border Emerald Border Emerald]", marks, cols, "▪▪▪  ▪")
	}

	// Tail into cycle resolves cleanly with c1 as root and tail + c2 as its sub-lanes.
	if marks, cols := renderStrip(s.records["task"][2]); len(cols) != 3 || strings.Contains(marks, " ") {
		t.Fatalf("t-cyc strip = %q (%d spots), want 1 chip of 3 spots", marks, len(cols))
	}

	// Setting turns strips off.
	s.flags["ui.tasks_lane_strip"] = false
	if _, ok := memo.laneStrip(s.records["task"][0], s); ok {
		t.Fatal("opt-out strip must be empty")
	}
}

func TestTasksOutlinerAndModalJumpRootAndViewport(t *testing.T) {
	fullSpec, modalSpec := Specs()
	full := fullSpec.New()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_tree_folding"] = true
	s.records["task"] = []domain.Record{
		rec("task", "root1", map[string]any{"title": "Root 1", "status": "todo", "level": 1}),
		rec("task", "child1", map[string]any{"title": "Child 1", "status": "todo", "level": 2, "parentId": "root1"}),
		rec("task", "grand1", map[string]any{"title": "Grand 1", "status": "todo", "level": 3, "parentId": "child1"}),
		rec("task", "root2", map[string]any{"title": "Root 2", "status": "todo", "level": 1}),
		rec("task", "child2", map[string]any{"title": "Child 2", "status": "todo", "level": 2, "parentId": "root2"}),
		rec("task", "root3", map[string]any{"title": "Root 3", "status": "todo", "level": 1}),
	}

	// Expanded tree: } from root1 -> root2; 2} from root1 -> root3; clamps at root3.
	full.Do(page.JumpRoot{Delta: 1}, s)
	if got := full.Facts(s).Focused.ID; got != "root2" {
		t.Fatalf("} from root1 = %s, want root2", got)
	}
	full.Do(page.JumpRoot{Delta: 5}, s)
	if got := full.Facts(s).Focused.ID; got != "root3" {
		t.Fatalf("5} = %s, want root3", got)
	}
	full.Do(page.JumpRoot{Delta: -2}, s)
	if got := full.Facts(s).Focused.ID; got != "root1" {
		t.Fatalf("2{ from root3 = %s, want root1", got)
	}
	full.Do(page.JumpRoot{Delta: -1}, s)
	if got := full.Facts(s).Focused.ID; got != "root1" {
		t.Fatalf("{ at root1 = %s, want root1", got)
	}

	// From nested grandchild grand1 (index 2): { -> root1, } -> root2.
	full.Do(page.Select{Index: 2}, s)
	full.Do(page.JumpRoot{Delta: -1}, s)
	if got := full.Facts(s).Focused.ID; got != "root1" {
		t.Fatalf("{ from grand1 = %s, want root1", got)
	}
	full.Do(page.Select{Index: 2}, s)
	full.Do(page.JumpRoot{Delta: 1}, s)
	if got := full.Facts(s).Focused.ID; got != "root2" {
		t.Fatalf("} from grand1 = %s, want root2", got)
	}

	// Folded root1: modal JumpRoot also works cleanly.
	full.Do(Fold("collapse", "root1"), s)
	modal.Do(page.Select{Index: 0}, s)
	modal.Do(page.JumpRoot{Delta: 1}, s)
	if got := modal.Facts(s).Focused.ID; got != "root2" {
		t.Fatalf("modal } from folded root1 = %s, want root2", got)
	}
	full.Do(Fold("expand_all", ""), s)

	// Scrolled viewport check on both full outliner and modal (30 tasks, small height).
	s2 := newFakeSnap()
	s2.version = 1
	s2.h = 14
	for i := range 30 {
		s2.records["task"] = append(s2.records["task"], rec("task", "t"+string(rune('A'+i/10))+string(rune('0'+i%10)), map[string]any{"title": "Task", "status": "todo", "level": 1}))
	}
	full.Do(page.Select{Index: 25}, s2)
	full.Do(page.Settle{W: 120, H: 14}, s2)
	ff := full.Facts(s2)
	if !ff.Cursor.HasViewport || ff.Cursor.ViewTop <= 0 || ff.Cursor.ViewTop > 25 || ff.Cursor.ViewBottom < 25 {
		t.Fatalf("outliner viewport = (%d..%d at=%d has=%v)", ff.Cursor.ViewTop, ff.Cursor.ViewBottom, ff.Cursor.At, ff.Cursor.HasViewport)
	}
	modal.Do(page.Select{Index: 25}, s2)
	modal.Do(page.Settle{W: 80, H: 15}, s2) // listAvail = 10 -> rows 16..25
	mf := modal.Facts(s2)
	if !mf.Cursor.HasViewport || mf.Cursor.ViewTop != 16 || mf.Cursor.ViewBottom != 25 {
		t.Fatalf("modal viewport = (%d..%d has=%v), want (16..25, true)", mf.Cursor.ViewTop, mf.Cursor.ViewBottom, mf.Cursor.HasViewport)
	}
}

func TestTasksHubViewportPagedAndScrolledAndJumpRoot(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 40, 140
	tk := rec("task", "t1", map[string]any{"title": "Paged Hub", "status": "in_progress", "level": 1})
	s.records["task"] = []domain.Record{tk}

	// 50 turns -> 5 pages of 10 rows each on Thread tab.
	t0 := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	for i := range 50 {
		tr := rec("turn", "tr-"+string(rune('a'+i/10))+string(rune('0'+i%10)), map[string]any{
			"taskId": "t1",
			"prompt": "Prompt line",
			"status": "done",
		})
		tr.CreatedAt = t0.Add(time.Duration(i) * time.Minute)
		s.records["turn"] = append(s.records["turn"], tr)
	}

	// Go to Thread tab, jump to Page 5 of 5 (10 rows: indices 0..9 of Page 5).
	p.Do(FocusHub(threadTab), s)
	p.Do(HubAction("task.hub_page", "5"), s)

	// Tall viewport where all 10 rows of Page 5 fit -> ViewTop=0, ViewBottom=9 (stays on Page 5).
	p.Do(page.Settle{W: 140, H: 60}, s)
	fTall := p.Facts(s)
	if !fTall.Cursor.HasViewport || fTall.Cursor.Size != 10 || fTall.Cursor.ViewTop != 0 || fTall.Cursor.ViewBottom != 9 {
		t.Fatalf("Page 5 tall hub viewport = (%d..%d size=%d has=%v), want (0..9 size=10 true)",
			fTall.Cursor.ViewTop, fTall.Cursor.ViewBottom, fTall.Cursor.Size, fTall.Cursor.HasViewport)
	}
	page5FirstID := fTall.Focused.ID

	// Short viewport on Page 5: select row 8 and settle -> Hub scrolls vertically within Page 5!
	p.Do(page.Select{Index: 8}, s)
	p.Do(page.Settle{W: 140, H: 20}, s)
	fShort := p.Facts(s)
	if !fShort.Cursor.HasViewport || fShort.Cursor.Size != 10 || fShort.Cursor.ViewTop <= 0 || fShort.Cursor.ViewBottom < 8 || fShort.Cursor.ViewTop > 8 {
		t.Fatalf("Page 5 scrolled hub viewport = (%d..%d at=%d size=%d has=%v)",
			fShort.Cursor.ViewTop, fShort.Cursor.ViewBottom, fShort.Cursor.At, fShort.Cursor.Size, fShort.Cursor.HasViewport)
	}
	// Selecting ViewTop (H) keeps us on Page 5 without changing page or shifting scroll.
	p.Do(page.Select{Index: fShort.Cursor.ViewTop}, s)
	p.Do(page.Settle{W: 140, H: 20}, s)
	if fAfterH := p.Facts(s); fAfterH.Cursor.ViewTop != fShort.Cursor.ViewTop || fAfterH.Cursor.ViewBottom != fShort.Cursor.ViewBottom {
		t.Fatalf("H shifted scrolled hub viewport from (%d..%d) to (%d..%d)",
			fShort.Cursor.ViewTop, fShort.Cursor.ViewBottom, fAfterH.Cursor.ViewTop, fAfterH.Cursor.ViewBottom)
	}
	// Selecting row 0 still points to Page 5's first record (never jumped back to Page 1).
	p.Do(page.Select{Index: 0}, s)
	if got := p.Facts(s).Focused.ID; got != page5FirstID {
		t.Fatalf("row 0 on Page 5 focused %s, want %s", got, page5FirstID)
	}

	// Hub JumpRoot on Lanes tab (root lanes + nested child lanes) and Overview sections.
	s3 := newFakeSnap()
	s3.records["task"] = []domain.Record{tk}
	s3.records["lane"] = []domain.Record{
		rec("lane", "l-root1", map[string]any{"title": "Root Lane 1", "laneStatus": "running", "taskId": "t1"}),
		rec("lane", "l-sub1", map[string]any{"title": "Sub Lane 1", "laneStatus": "running", "parentId": "l-root1", "taskId": "t1"}),
		rec("lane", "l-root2", map[string]any{"title": "Root Lane 2", "laneStatus": "done", "taskId": "t1"}),
		rec("lane", "l-sub2", map[string]any{"title": "Sub Lane 2", "laneStatus": "done", "parentId": "l-root2", "taskId": "t1"}),
	}
	s3.records["document"] = []domain.Record{
		rec("document", "d1", map[string]any{"title": "Doc 1", "taskId": "t1"}),
		rec("document", "d2", map[string]any{"title": "Doc 2", "taskId": "t1"}),
	}
	p2 := fullSpec.New()
	p2.Do(FocusHub(1), s3) // Lanes tab: l-root1(0), l-sub1(1), l-root2(2), l-sub2(3)
	p2.Do(page.JumpRoot{Delta: 1}, s3)
	if got := p2.Facts(s3).Focused.ID; got != "l-root2" {
		t.Fatalf("hub Lanes } from l-root1 = %s, want l-root2", got)
	}
	p2.Do(page.Select{Index: 1}, s3) // l-sub1
	p2.Do(page.JumpRoot{Delta: -1}, s3)
	if got := p2.Facts(s3).Focused.ID; got != "l-root1" {
		t.Fatalf("hub Lanes { from l-sub1 = %s, want l-root1", got)
	}
	// Overview tab: Lanes section (l-root1, l-sub1, l-root2) + Documents section (d1, d2).
	p2.Do(FocusHub(0), s3)
	p2.Do(page.JumpRoot{Delta: 1}, s3)
	firstJump := p2.Facts(s3).Focused.ID
	p2.Do(page.JumpRoot{Delta: 1}, s3)
	secondJump := p2.Facts(s3).Focused.ID
	if firstJump == "l-sub1" || secondJump == "l-sub1" || secondJump == "d2" {
		t.Fatalf("hub Overview } landed on non-root/non-section-start: %s -> %s", firstJump, secondJump)
	}
}

func TestJumpRootStaysInFocusedListsAndDock(t *testing.T) {
	s := newFakeSnap()
	s.records["checklist"] = []domain.Record{
		rec("checklist", domain.DefaultTasksChecklistID, map[string]any{"title": "Tasks"}),
		rec("checklist", "pin", map[string]any{"title": "Pinned", "pinned": true}),
		rec("checklist", "other", map[string]any{"title": "Other"}),
	}
	s.records["task"] = []domain.Record{
		rec("task", "one", map[string]any{"title": "One", "status": "todo"}),
		rec("task", "two", map[string]any{"title": "Two", "status": "todo"}),
	}
	for _, id := range []string{"a", "b", "c"} {
		status := "running"
		if id == "c" {
			status = "idle"
		}
		s.panes = append(s.panes, page.Pane{Record: rec("pane", id, map[string]any{"title": id, "alive": true, "harness": "claude", "runStatus": status})})
	}
	full, _ := Specs()
	p := full.New()
	p.Do(FocusLists(), s)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "other" {
		t.Fatalf("lists jump reached %q, want first unpinned", got)
	}
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Focused.ID; got != domain.DefaultTasksChecklistID {
		t.Fatalf("lists jump reached %q, want default", got)
	}
	p.Do(page.Column{Step: 1}, s)
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "c" {
		t.Fatalf("dock jump reached %q, want first idle pane", got)
	}
	p.Do(page.Window{Step: -1, Vertical: true}, s)
	if got := p.Facts(s).Focused.ID; got != "one" {
		t.Fatalf("dock jump moved outline to %q", got)
	}
}
