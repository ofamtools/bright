package agents

import (
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/panestage"
	"ofam.dev/mabuchii/internal/render"
)

type nestedWorld struct {
	page.Snapshot
	layout    string
	panes     []page.Pane
	records   map[string][]domain.Record
	artifacts map[string][]domain.Record
	pages     [][2]string
	flags     map[string]bool
	linked    map[string][]string
	now       time.Time
}

func (nestedWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (nestedWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w nestedWorld) Workspace(taskID string) []page.Pane {
	if taskID == "" {
		return w.panes
	}
	var out []page.Pane
	for _, p := range w.panes {
		if p.Task == taskID {
			out = append(out, p)
		}
	}
	return out
}

func (w nestedWorld) LivePanes() iter.Seq[domain.Record] {
	recs := make([]domain.Record, len(w.panes))
	for i, p := range w.panes {
		recs[i] = p.Record
	}
	return slices.Values(recs)
}

func (w nestedWorld) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(w.records[kind])
}

func (w nestedWorld) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range w.records[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}

func (w nestedWorld) Artifacts(paneID, _ string) []domain.Record {
	return w.artifacts[paneID]
}

func (w nestedWorld) Pages() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, pair := range w.pages {
			if !yield(pair[0], pair[1]) {
				return
			}
		}
	}
}

func (w nestedWorld) Flag(name string, fallback bool) bool {
	if w.flags != nil {
		if v, ok := w.flags[name]; ok {
			return v
		}
	}
	return fallback
}

func (w nestedWorld) PaneLayout() string {
	if w.layout != "" {
		return w.layout
	}
	return "grid"
}

func (w nestedWorld) LinkedTasks(ref domain.Ref) []string { return w.linked[ref.ID] }
func (w nestedWorld) Version() int64                      { return 0 }
func (w nestedWorld) Epoch() int64                        { return 0 }
func (w nestedWorld) Search() string                      { return "" }
func (w nestedWorld) TaskTitle(id string) string          { return "Task " + id }
func (w nestedWorld) Starred(domain.Record) bool          { return false }
func (w nestedWorld) Style(string) (string, string)       { return "◆", "cyan" }
func (w nestedWorld) RecentLines(string, int) []string    { return nil }
func (w nestedWorld) Schemas() []domain.NounSchema        { return nil }
func (w nestedWorld) Now() time.Time {
	if !w.now.IsZero() {
		return w.now
	}
	return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
}
func (w nestedWorld) ProjectMark(rec domain.Record) page.ProjectMark {
	if proj := rec.StringProp("projectId"); proj != "" {
		return page.ProjectMark{Title: proj, Color: render.DefaultPalette().Cyan, Assigned: true}
	}
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}

func TestDispatchedChildPanesDoNotCollapseByDefault(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	parentTask := domain.Record{
		Kind: "task", ID: "t-root",
		Props: map[string]any{"title": "Ship Nested Nav", "dispatchedAt": now.Format(time.RFC3339)},
	}
	subTask := domain.Record{
		Kind: "task", ID: "t-sub",
		Props: map[string]any{"title": "Build Rail", "parentId": "t-root"},
	}

	// Non-pipeline panes: parent pane, manual child pane (parentId), and subtask pane.
	pMain := page.Pane{
		Record: domain.Record{Kind: "pane", ID: "p-main", CreatedAt: now.Add(-3 * time.Minute), Props: map[string]any{
			"title": "Main Agent", "runStatus": "running", "taskId": "t-root",
		}},
		Task: "t-root",
	}
	pChild := page.Pane{
		Record: domain.Record{Kind: "pane", ID: "p-child", CreatedAt: now.Add(-2 * time.Minute), Props: map[string]any{
			"title": "Helper Shell", "runStatus": "idle", "parentId": "p-main",
		}},
	}
	pSub := page.Pane{
		Record: domain.Record{Kind: "pane", ID: "p-sub", CreatedAt: now.Add(-1 * time.Minute), Props: map[string]any{
			"title": "Subtask Worker", "runStatus": "running", "taskId": "t-sub",
		}},
		Task: "t-sub",
	}
	// Real pipeline run panes (runId != "") still collapse under ui.agents_pipeline_single_slot.
	pPipe1 := page.Pane{
		Record: domain.Record{Kind: "pane", ID: "p-pipe-1", CreatedAt: now.Add(-30 * time.Second), Props: map[string]any{
			"title": "Pipe Build", "runStatus": "idle", "runId": "run-1",
		}},
	}
	pPipe2 := page.Pane{
		Record: domain.Record{Kind: "pane", ID: "p-pipe-2", CreatedAt: now, Props: map[string]any{
			"title": "Pipe Review", "runStatus": "running", "runId": "run-1",
		}},
	}

	s := nestedWorld{
		now:   now,
		panes: []page.Pane{pMain, pChild, pSub, pPipe1, pPipe2},
		records: map[string][]domain.Record{
			"task": {parentTask, subTask},
		},
	}

	p := Spec().New().(*Page)

	// 1. Default (ui.agents_collapse_dispatched_panes == false):
	//    Non-pipeline child/subtask panes stay visible as 3 separate slots; real pipeline collapses 2 -> 1 (total 4).
	got := p.workspacePanes(s)
	if len(got) != 4 {
		t.Fatalf("default workspace panes = %d, want 4 (3 non-pipeline + 1 pipeline slot)", len(got))
	}
	if _, isPipe := p.pipelineSlotFor("p-main", s); isPipe {
		t.Fatalf("p-main must NOT be collapsed into a STAGE slot by default")
	}
	if sl, ok := p.pipelineSlotFor("p-pipe-2", s); !ok || sl.StageCount() != 2 {
		t.Fatalf("real pipeline run panes must still collapse into 2-stage slot, got ok=%v count=%d", ok, sl.StageCount())
	}

	// 2. Explicit opt-in (ui.agents_collapse_dispatched_panes == true):
	//    Child & subtask panes collapse into p-main's slot (total 2 slots: p-main group + run-1).
	sOptIn := s
	sOptIn.flags = map[string]bool{domain.AgentsCollapseDispatchedPanesSetting: true}
	gotOptIn := p.workspacePanes(sOptIn)
	if len(gotOptIn) != 2 {
		t.Fatalf("opt-in collapsed workspace panes = %d, want 2", len(gotOptIn))
	}
	if sl, ok := p.pipelineSlotFor("p-main", sOptIn); !ok || sl.StageCount() != 3 {
		t.Fatalf("opt-in p-main should form 3-stage slot, got ok=%v count=%d", ok, sl.StageCount())
	}
}

func sampleNestedWorld() nestedWorld {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	return nestedWorld{
		now:    now,
		layout: "grid",
		panes: []page.Pane{
			{
				Record: domain.Record{Kind: "pane", ID: "p1", CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute), Props: map[string]any{
					"title": "Builder", "harness": "claude", "runStatus": "running", "projectId": "bright", "laneId": "ln1",
				}},
				Task: "t1",
			},
			{
				Record: domain.Record{Kind: "pane", ID: "p2", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute), Props: map[string]any{
					"title": "Reviewer", "harness": "codex", "runStatus": "idle", "projectId": "bright",
				}},
				Task: "t2",
			},
		},
		records: map[string][]domain.Record{
			"turn": {
				{Kind: "turn", ID: "tr1", CreatedAt: now.Add(-2 * time.Minute), Props: map[string]any{
					"paneId": "p1", "prompt": "Wire nested pane nav", "response": "Implemented rail and stage.", "harness": "claude",
				}},
			},
			"lane": {
				{Kind: "lane", ID: "ln1", Props: map[string]any{
					"title": "Agents Nested Nav", "paneId": "p1", "laneStatus": "running", "summary": "Building 4-tab Focus stage",
				}},
			},
		},
		artifacts: map[string][]domain.Record{
			"p1": {
				{Kind: "document", ID: "doc1", Props: map[string]any{"title": "Design Spec"}},
				{Kind: "pr", ID: "pr1", Props: map[string]any{"title": "PR #42 Nested Nav"}},
			},
		},
		pages: [][2]string{
			{"1", "Focus"},
			{"2", "Tasks"},
			{"4", "Agents"},
		},
	}
}

func TestNestedNavSelectionMotionsAndFocusNav(t *testing.T) {
	s := sampleNestedWorld()
	p := Spec().New()

	// Initial render on wide screen: default focus is "nav", right stage shows p1 Live PTY unfocused.
	sc, terms := draw(p, s, 120, 30)
	f := p.Facts(s)
	if f.Extra["nestedNav"] != "true" || f.Extra["nestedFocus"] != "nav" || f.Extra["stageTab"] != "live" {
		t.Fatalf("initial nested facts = %+v", f.Extra)
	}
	if !f.HasFocused || f.Focused.ID != "p1" || f.Extra["pane"] != "p1" {
		t.Fatalf("expected p1 focused in nav, got %+v", f)
	}
	if len(terms) != 1 || terms[0].Pane != "p1" || terms[0].Focused {
		t.Fatalf("stage PTY should show p1 unfocused while nav has focus, got %+v", terms)
	}
	full := screenText(sc)
	for _, want := range []string{"‹ Pages", "Live Panes", "Builder", "Reviewer", "EVERYWHERE", "Live", "Overview", "Artifacts", "Grid"} {
		if !strings.Contains(full, want) {
			t.Fatalf("nested layout missing %q:\n%s", want, full)
		}
	}

	// Move down in nav (j / Select) to p2 -> right Focus Stage switches live to p2!
	list := p.(*Page).nestedList(s, render.DefaultPalette())
	p2Row := list.RowOfPane("p2")
	if p2Row < 0 {
		t.Fatalf("expected p2 in nested rail list, got %+v", list.Items)
	}
	p.Do(page.Select{Index: p2Row}, s)
	_, terms = draw(p, s, 120, 30)
	if len(terms) != 1 || terms[0].Pane != "p2" {
		t.Fatalf("selecting p2 in nav must immediately switch Focus stage to p2, got %+v", terms)
	}
	if f := p.Facts(s); f.Focused.ID != "p2" || f.Pane != 1 {
		t.Fatalf("after selecting p2 in nav, got %+v", f)
	}

	// h from nav emits page.FocusNav{} (pops back up to Level 0 Main Page Nav).
	effs := p.Do(page.Command{Name: "nested_left"}, s)
	if len(effs) != 1 {
		t.Fatalf("h in nav expected 1 FocusNav effect, got %+v", effs)
	}
	if _, ok := effs[0].(page.FocusNav); !ok {
		t.Fatalf("h in nav expected page.FocusNav, got %T", effs[0])
	}
	// Column{-1} from nav also emits FocusNav.
	effsCol := p.Do(page.Column{Step: -1}, s)
	if len(effsCol) != 1 {
		t.Fatalf("Column{-1} in nav expected FocusNav, got %+v", effsCol)
	}
	if _, ok := effsCol[0].(page.FocusNav); !ok {
		t.Fatalf("Column{-1} in nav expected page.FocusNav, got %T", effsCol[0])
	}

	// l moves focus right into Focus Stage ("stage"), focusing live PTY.
	p.Do(page.Command{Name: "nested_right"}, s)
	if f := p.Facts(s); f.Extra["nestedFocus"] != "stage" || f.Extra["focus"] != "terminals" || f.Focused.ID != "p2" {
		t.Fatalf("after l into stage: got %+v", f)
	}
	_, terms = draw(p, s, 120, 30)
	if len(terms) != 1 || !terms[0].Focused || terms[0].Pane != "p2" {
		t.Fatalf("stage PTY must be focused after l, got %+v", terms)
	}

	// enter in stage Live tab attaches directly to p2.
	effs = p.Do(page.Command{Name: "stage_attach"}, s)
	if len(effs) != 1 {
		t.Fatalf("stage_attach expected Attach effect, got %+v", effs)
	}
	att, ok := effs[0].(page.Attach)
	if !ok || att.Pane != "p2" || att.OnAgents {
		t.Fatalf("stage_attach got %+v, want Attach{Pane:p2, OnAgents:false}", effs[0])
	}

	// h from stage returns focus back to "nav".
	p.Do(page.Command{Name: "nested_left"}, s)
	if f := p.Facts(s); f.Extra["nestedFocus"] != "nav" {
		t.Fatalf("h from stage must return to nav, got %+v", f.Extra)
	}

	// Selecting an EVERYWHERE page row and pressing enter emits page.GoTo{}.
	pageRow := list.RowOfKey("page:tasks")
	if pageRow < 0 {
		t.Fatalf("expected page:tasks in EVERYWHERE section")
	}
	p.Do(page.Select{Index: pageRow}, s)
	effs = p.Do(page.Command{Name: "nested_enter"}, s)
	if len(effs) != 1 {
		t.Fatalf("enter on EVERYWHERE row expected GoTo, got %+v", effs)
	}
	if gt, ok := effs[0].(page.GoTo); !ok || gt.Page != "tasks" {
		t.Fatalf("enter on Tasks row got %+v, want GoTo{Page:tasks}", effs[0])
	}
}

func TestNestedNavStageTabSwitchingAndTabs(t *testing.T) {
	s := sampleNestedWorld()
	p := Spec().New()
	draw(p, s, 120, 30)

	// 1. tab / backtab from nav cycles live -> overview -> artifacts -> grid -> live without leaving nav.
	for _, want := range []string{"overview", "artifacts", "grid", "live"} {
		p.Do(page.Command{Name: "stage_tab_next"}, s)
		if f := p.Facts(s); f.Extra["stageTab"] != want || f.Extra["nestedFocus"] != "nav" {
			t.Fatalf("after tab: got tab=%q focus=%q, want tab=%q focus=nav", f.Extra["stageTab"], f.Extra["nestedFocus"], want)
		}
	}
	p.Do(page.Command{Name: "stage_tab_prev"}, s)
	if got := p.Facts(s).Extra["stageTab"]; got != "grid" {
		t.Fatalf("after backtab from live: got %q, want grid", got)
	}
	p.Do(page.Command{Name: "stage_tab_next"}, s) // back to live

	// 2. Enter stage -> k focuses tabbar -> l switches to overview -> j drops into stage!
	p.Do(page.Command{Name: "nested_right"}, s)
	p.Do(page.Command{Name: "nested_up"}, s)
	if f := p.Facts(s); f.Extra["nestedFocus"] != "tabbar" {
		t.Fatalf("k from live stage must focus tabbar, got %+v", f.Extra)
	}
	p.Do(page.Command{Name: "nested_right"}, s)
	if f := p.Facts(s); f.Extra["nestedFocus"] != "tabbar" || f.Extra["stageTab"] != "overview" {
		t.Fatalf("l in tabbar must switch to overview, got %+v", f.Extra)
	}
	// h in tabbar goes back to live; h at tab 0 crosses left into nav!
	p.Do(page.Command{Name: "nested_left"}, s)
	if got := p.Facts(s).Extra["stageTab"]; got != "live" {
		t.Fatalf("h in tabbar from overview must return to live, got %q", got)
	}
	p.Do(page.Command{Name: "nested_left"}, s)
	if got := p.Facts(s).Extra["nestedFocus"]; got != "nav" {
		t.Fatalf("h at tab 0 in tabbar must cross into nav, got %q", got)
	}

	// 3. Click stage_tab "overview" -> switches to overview & focuses stage, renders summary/lane/turns.
	sc, _ := draw(p, s, 120, 30)
	z, x, y, ok := findHit(sc, "page", "stage_tab", "overview", -1)
	if !ok {
		t.Fatal("expected stage_tab hit zone for overview")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["stageTab"] != "overview" || f.Extra["nestedFocus"] != "stage" || f.Extra["overviewAtTop"] != "true" {
		t.Fatalf("after clicking overview tab: got %+v", f.Extra)
	}
	scOv, _ := draw(p, s, 120, 30)
	ovText := screenText(scOv)
	for _, want := range []string{"WORKING ON", "Agents Nested Nav", "Wire nested pane nav", "Implemented rail and stage."} {
		if !strings.Contains(ovText, want) {
			t.Fatalf("overview tab missing %q:\n%s", want, ovText)
		}
	}

	// 4. Click stage_tab "artifacts" -> exposes sidebar artifacts with focus=="sidebar".
	z, x, y, ok = findHit(scOv, "page", "stage_tab", "artifacts", -1)
	if !ok {
		t.Fatal("expected stage_tab hit zone for artifacts")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["stageTab"] != "artifacts" || f.Extra["focus"] != "sidebar" || f.Focused.ID != "doc1" || f.Extra["artifactsAtTop"] != "true" {
		t.Fatalf("artifacts tab facts = %+v", f)
	}
	p.Do(page.Select{Index: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "pr1" || f.Extra["artifactsAtTop"] != "" {
		t.Fatalf("artifacts tab Select(1) = %+v", f)
	}
	if effs := p.Do(page.Command{Name: "open_artifact"}, s); len(effs) != 1 {
		t.Fatalf("open_artifact expected 1 Open effect, got %+v", effs)
	} else if op, ok := effs[0].(page.Open); !ok || op.Ref.ID != "pr1" {
		t.Fatalf("open_artifact got %+v, want Open{Ref:pr1}", effs[0])
	}

	// 5. Click stage_tab "grid" -> renders multi-pane tiled workspace inside stage body!
	z, x, y, ok = findHit(scOv, "page", "stage_tab", "grid", -1)
	if !ok {
		t.Fatal("expected stage_tab hit zone for grid")
	}
	clickZone(p, s, z, x, y)
	_, terms := draw(p, s, 120, 30)
	if len(terms) != 2 {
		t.Fatalf("grid tab must render both panes tiled, got %d (%+v)", len(terms), terms)
	}
	// Clicking nav_back emits FocusNav{}.
	scGrid, _ := draw(p, s, 120, 30)
	zb, xb, yb, ok := findHit(scGrid, "page", "nav_back", "pages", -1)
	if !ok {
		t.Fatal("expected nav_back hit zone")
	}
	effs := clickZone(p, s, zb, xb, yb)
	if len(effs) != 1 {
		t.Fatalf("click nav_back expected FocusNav, got %+v", effs)
	}
	if _, ok := effs[0].(page.FocusNav); !ok {
		t.Fatalf("click nav_back expected page.FocusNav, got %T", effs[0])
	}
}

func TestNestedNavOptOutZoomEmptyAndKeepResume(t *testing.T) {
	// 1. Opt-out (ui.nested_pane_nav = false) restores classic Agents layout verbatim.
	sOff := sampleNestedWorld()
	sOff.flags = map[string]bool{domain.NestedPaneNavSetting: false}
	pOff := Spec().New()
	scOff, termsOff := draw(pOff, sOff, 120, 30)
	if f := pOff.Facts(sOff); f.Extra["nestedNav"] != "" || f.Extra["focus"] != "terminals" {
		t.Fatalf("opt-out facts should match classic Agents, got %+v", f.Extra)
	}
	if len(termsOff) != 2 {
		t.Fatalf("opt-out classic grid should draw 2 tiled terminals, got %d", len(termsOff))
	}
	if strings.Contains(screenText(scOff), "Live Panes") {
		t.Fatalf("opt-out classic Agents must not draw Live Panes rail")
	}

	// 2. Zoom hides the left rail and focuses the full-width active terminal.
	s := sampleNestedWorld()
	p := Spec().New()
	p.Do(Zoom(), s)
	scZ, termsZ := draw(p, s, 120, 30)
	if f := p.Facts(s); f.Extra["nestedFocus"] != "stage" || f.Extra["zoomed"] != "true" {
		t.Fatalf("zoomed nested facts = %+v", f.Extra)
	}
	if len(termsZ) != 1 || termsZ[0].Area.W != 120 {
		t.Fatalf("zoomed nested live terminal must span full width 120, got %+v", termsZ)
	}
	if strings.Contains(screenText(scZ), "‹ Pages") {
		t.Fatalf("zoomed nested view must hide left rail")
	}

	// 3. Narrow screen (< 80 cols) hides left rail and defaults focus to stage.
	pNarrow := Spec().New()
	_, termsN := draw(pNarrow, s, 70, 24)
	if f := pNarrow.Facts(s); f.Extra["nestedFocus"] != "stage" {
		t.Fatalf("narrow screen must default focus to stage, got %+v", f.Extra)
	}
	if len(termsN) != 1 || termsN[0].Area.W != 70 {
		t.Fatalf("narrow screen live terminal must use full width 70, got %+v", termsN)
	}

	// 4. Empty workspace defaults to stage with emptySlot=true so Enter spawns a terminal.
	sEmpty := nestedWorld{pages: [][2]string{{"1", "Focus"}, {"4", "Agents"}}}
	pEmpty := Spec().New()
	draw(pEmpty, sEmpty, 120, 30)
	if f := pEmpty.Facts(sEmpty); f.Extra["nestedFocus"] != "stage" || f.Extra["emptySlot"] != "true" {
		t.Fatalf("empty nested workspace facts = %+v", f.Extra)
	}
	effs := pEmpty.Do(page.Command{Name: "spawn_terminal"}, sEmpty)
	if len(effs) != 1 {
		t.Fatalf("expected QuickTerminal on empty nested workspace, got %+v", effs)
	}
	if _, ok := effs[0].(page.QuickTerminal); !ok {
		t.Fatalf("expected page.QuickTerminal, got %T", effs[0])
	}

	// 5. Keep / Resume preserves stageTab and navKey.
	pKeep := Spec().New().(*Page)
	draw(pKeep, s, 120, 30)
	list := pKeep.nestedList(s, render.DefaultPalette())
	p2Row := list.RowOfPane("p2")
	pKeep.Do(page.Select{Index: p2Row}, s)
	pKeep.Do(page.Command{Name: "stage_tab_next"}, s) // overview
	raw, err := json.Marshal(pKeep.Keep(s))
	if err != nil {
		t.Fatalf("marshal keep: %v", err)
	}
	pResumed := Spec().New().(*Page)
	pResumed.Resume(raw, s)
	if f := pResumed.Facts(s); f.Extra["stageTab"] != "overview" || f.Focused.ID != "p2" {
		t.Fatalf("resumed nested state = %+v, want stageTab=overview focused=p2", f)
	}
}

func TestClosedPanesOfATaskLeaveOutLiveAndForeignOnes(t *testing.T) {
	s := sampleNestedWorld()
	gone := func(id, task string) domain.Record {
		return domain.Record{Kind: "pane", ID: id, Props: map[string]any{"title": id, "runStatus": "exited", "taskId": task}}
	}
	s.records["pane"] = []domain.Record{s.panes[0].Record, s.panes[1].Record, gone("mine", "t1"), gone("linked", ""), gone("foreign", "t2")}
	s.linked = map[string][]string{"linked": {"t1"}}
	p := Spec().New().(*Page)
	p.task, p.includeClosed = "t1", true
	var closed []string
	for _, it := range p.nestedList(s, render.DefaultPalette()).Items {
		if it.Section == panenav.SecClosed {
			closed = append(closed, it.PaneID)
		}
	}
	slices.Sort(closed)
	if !slices.Equal(closed, []string{"linked", "mine"}) {
		t.Fatalf("CLOSED of t1 = %v, want linked and mine: p2 is live and foreign is of t2", closed)
	}
}

func TestNestedGridDockKeepsUpInItsRows(t *testing.T) {
	s := sampleNestedWorld()
	p := Spec().New().(*Page)
	draw(p, s, 120, 30)
	p.shell.SetTab("grid")
	p.shell.SetFocus(panestage.FocusStage)
	p.shell.MarkInitialized()
	if f := p.Facts(s); f.Extra["stageAtTop"] != "true" {
		t.Fatalf("the first terminal is at the top of the stage: %v", f.Extra)
	}
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if f := p.Facts(s); f.Extra["focus"] != "side_dock" || f.Extra["stageAtTop"] != "" {
		t.Fatalf("in the dock k must not go to the tabs: %v", f.Extra)
	}
	p.Do(page.Window{Step: -1, Vertical: true}, s)
	if f := p.Facts(s); f.Extra["focus"] != "terminals" || f.Extra["nestedFocus"] != panestage.FocusStage {
		t.Fatalf("up from the first dock row must go back to the terminals: %v", f.Extra)
	}
}

type previewedWorld struct{ nestedWorld }

func (previewedWorld) HideNestedRail() bool { return true }

// While the list of pages stands in the place of the rail, Agents draws nothing as focused and
// forgets nothing.
func TestPreviewedAgentsShowsNoFocusAndKeepsIt(t *testing.T) {
	s := sampleNestedWorld()
	for _, focus := range []string{panestage.FocusNav, panestage.FocusTabBar, panestage.FocusStage} {
		p := Spec().New().(*Page)
		p.shell.SetFocus(focus)
		p.shell.MarkInitialized()
		var asked []page.Terminal
		p.Draw(page.Canvas{
			Screen: render.NewScreen(160, 40), Area: render.Rect{W: 160, H: 40}, Palette: render.DefaultPalette(), Live: true,
			Terminal: func(term page.Terminal) { asked = append(asked, term) },
		}, previewedWorld{s})
		if len(asked) != 1 || asked[0].Focused {
			t.Errorf("%s: the preview asked for %+v, want one terminal without the focus", focus, asked)
		}
		if got := p.shell.Focus(); got != focus {
			t.Errorf("the preview moved the focus from %s to %s", focus, got)
		}
	}
}

func (nestedWorld) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{} }

type versionedAgents struct {
	nestedWorld
	epoch, turns int64
	turnReads    int
	search       string
}

func (s *versionedAgents) Epoch() int64   { return s.epoch }
func (s *versionedAgents) Search() string { return s.search }
func (s *versionedAgents) RecordsVersion(kind string) int64 {
	if kind == "turn" {
		return s.turns
	}
	return s.epoch
}
func (s *versionedAgents) Records(kind string) iter.Seq[domain.Record] {
	if kind == "turn" {
		s.turnReads++
	}
	return s.nestedWorld.Records(kind)
}

func TestAgentsReuseRailAndPaneTurns(t *testing.T) {
	s := &versionedAgents{nestedWorld: sampleNestedWorld()}
	p := Spec().New().(*Page)
	pal := render.DefaultPalette()
	first := p.nestedList(s, pal)
	p.SideNav(s)
	if again := p.nestedList(s, pal); &first.Items[0] != &again.Items[0] {
		t.Fatal("rail rebuilt on repeated read")
	}
	s.panes[0].Record.Props["title"] = "Changed live"
	if changed := p.nestedList(s, pal); &first.Items[0] == &changed.Items[0] {
		t.Fatal("live pane change missed")
	}
	s.search = "no such pane"
	if p.nestedList(s, pal).OpenCount != 0 {
		t.Fatal("search change missed")
	}

	s.turnReads = 0
	if got := p.paneTurnsChronological("p1", s); len(got) != 1 {
		t.Fatal(got)
	}
	p.paneTurnsChronological("p2", s)
	if s.turnReads != 1 {
		t.Fatalf("read turns %d times", s.turnReads)
	}
	s.records["turn"] = append(s.records["turn"],
		domain.Record{Kind: "turn", ID: "earlier", Props: map[string]any{"paneId": "p1"}},
		domain.Record{Kind: "turn", ID: "gone", Props: map[string]any{"paneId": "p1", "archived": true}})
	s.turns++
	if got := p.paneTurnsChronological("p1", s); len(got) != 2 || got[0].ID != "earlier" {
		t.Fatal(got)
	}
}
