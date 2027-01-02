package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// Contract for task-06f1cb45 + task-edf532c6 (AC-1, AC-2, AC-4..AC-10). Locked in step 2:
// do not edit.
//
// The page is driven by keystrokes and checked on rendered cells, stored records and the
// projected Facts. Nothing here names a field or helper that step 3 has to invent. The
// multiplexer is a fake: no test starts a process or waits for one.

// --- harness ---

// hubMux is an in-memory multiplexer that records what the app does to panes.
type hubMux struct {
	mux.Backend // unused calls panic
	panes       []mux.PaneInfo
	recent      map[string][]string
	sent        []string // "pane|text"
	written     []string // panes that received raw keys
	spawned     []mux.SpawnOptions
	sendErr     error
	spawnErr    error
}

func (m *hubMux) SetDirtyCallback(func(string))              {}
func (m *hubMux) SetStateChangeCallback(mux.StateChangeFunc) {}
func (m *hubMux) IsRemote() bool                             { return false }
func (m *hubMux) StopAll()                                   {}
func (m *hubMux) Resize(string, int, int) error              { return nil }
func (m *hubMux) List() []mux.PaneInfo                       { return slices.Clone(m.panes) }

func (m *hubMux) Get(id string) (mux.PaneInfo, bool) {
	for _, p := range m.panes {
		if p.ID == id {
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}

func (m *hubMux) Write(id string, _ []byte) error {
	m.written = append(m.written, id)
	return nil
}

func (m *hubMux) SendLine(id, text string, _ bool) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, id+"|"+text)
	return nil
}

func (m *hubMux) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	if m.spawnErr != nil {
		return mux.PaneInfo{}, m.spawnErr
	}
	m.spawned = append(m.spawned, o)
	return m.add(fmt.Sprintf("spawned-%d", len(m.spawned)), o.Title, o.TaskID, "running"), nil
}

func (m *hubMux) SnapshotCells(string, []vt.Cell) (vt.Snapshot, error) {
	return vt.New(20, 5).Snapshot(nil), nil
}

func (m *hubMux) SnapshotText(id string) (string, error) {
	return strings.Join(m.recent[id], "\n"), nil
}

func (m *hubMux) RecentLines(id string, n int) ([]string, error) {
	l := m.recent[id]
	return l[max(0, len(l)-n):], nil
}

// add appends a pane; a later pane has more recent output.
func (m *hubMux) add(id, title, taskID, status string) mux.PaneInfo {
	at := time.Now().Add(time.Duration(len(m.panes)) * time.Millisecond)
	p := mux.PaneInfo{ID: id, Title: title, TaskID: taskID, Harness: "claude", Status: status, Alive: status != "exited", StartedAt: at, LastOutput: at}
	m.panes = append(m.panes, p)
	return p
}

// hubUI reuses the shared keystroke harness on a workspace that holds only what a test
// creates, so counts and rows are exact.
type hubUI struct {
	*uiHarness
	mux  *hubMux
	w, h int
}

func newHub(t *testing.T, w, h int) *hubUI {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	m := &hubMux{recent: map[string][]string{}}
	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, m, pipe)})
	u := &hubUI{uiHarness: &uiHarness{t: t, st: st, a: a}, mux: m}
	u.set("setting", "ui.tasks_layout", "value", "split")
	u.set("setting", "ui.tasks_lists_sidebar", "value", false)
	u.set("setting", domain.TabsPlaceSetting, "value", domain.TabsAtTop)
	u.set("setting", store.SettingPromptLaunchPicker, "value", false)
	u.resize(w, h)
	u.press("g", "5")
	if a.ui.page != pageTasks {
		t.Fatalf("g 5 opened %q", a.ui.page)
	}
	return u
}

func (u *hubUI) resize(w, h int) {
	u.w, u.h = w, h
	u.a.SetSize(w, h)
	u.term = vt.New(w, h)
}

func (u *hubUI) add(kind, id string, props map[string]any) {
	u.t.Helper()
	if _, err := u.st.Create(context.Background(), kind, id, props); err != nil {
		u.t.Fatal(err)
	}
}

func (u *hubUI) set(kind, id, key string, value any) {
	u.t.Helper()
	if _, err := u.st.SetProperty(context.Background(), domain.Ref{Kind: kind, ID: id}, key, value); err != nil {
		u.t.Fatal(err)
	}
}

// task creates a top-level task; tasks are listed in creation order.
func (u *hubUI) task(id, title, status string) {
	u.t.Helper()
	u.add("task", id, map[string]any{"title": title, "status": status, "priority": "p1", "level": 1, "order": 10 * (1 + len(u.list("task")))})
}

func (u *hubUI) subtask(id, parent, title, status string) {
	u.t.Helper()
	u.add("task", id, map[string]any{"title": title, "status": status, "priority": "p1", "level": 2, "order": 10, "parentId": parent})
}

// geometry returns the main area width and the outliner width of an active split.
func (u *hubUI) geometry() (mainW, leftW int) {
	mainW = u.w
	if u.a.ui.inspectorOpen && u.w >= 86 {
		mainW -= 36
	}
	return mainW, max(36, mainW*42/100)
}

// region renders a frame and returns the text of columns [x0,x1) below the view strip.
func (u *hubUI) region(x0, x1 int) string {
	u.t.Helper()
	u.screen()
	snap := u.term.Snapshot(nil)
	var sb strings.Builder
	for y := 2; y < u.h-1; y++ {
		var line strings.Builder
		for _, c := range snap.Cells[y*snap.Cols+x0 : y*snap.Cols+x1] {
			switch {
			case c.Width == 0:
			case c.Rune == 0:
				line.WriteByte(' ')
			default:
				line.WriteRune(c.Rune)
			}
		}
		sb.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	return sb.String()
}

func (u *hubUI) outliner() string {
	_, leftW := u.geometry()
	return u.region(0, leftW-1)
}

func (u *hubUI) hub() string {
	mainW, leftW := u.geometry()
	return u.region(leftW, mainW)
}

func (u *hubUI) strip() string {
	u.t.Helper()
	return strings.Split(u.screen(), "\n")[1]
}

// focusCells counts cells drawn in the reserved focus colours on each side of the divider.
func (u *hubUI) focusCells() (left, right int) {
	u.t.Helper()
	u.screen()
	mainW, leftW := u.geometry()
	snap, pal := u.term.Snapshot(nil), u.a.ui.cache.palette
	for y := 2; y < u.h-1; y++ {
		for x := 0; x < mainW; x++ {
			c := snap.Cells[y*snap.Cols+x]
			if c.BG != pal.Focus && c.BG != pal.FocusBg && (c.FG != pal.Focus || c.Rune == ' ') {
				continue
			}
			if x < leftW-1 {
				left++
			} else if x > leftW {
				right++
			}
		}
	}
	return left, right
}

func (u *hubUI) wantFocus(hub bool) {
	u.t.Helper()
	left, right := u.focusCells()
	if (right > 0) != hub || (left > 0) == hub {
		u.t.Fatalf("focus colour: %d cells in the outliner, %d in the hub; want only the hub = %v\n%s", left, right, hub, u.term.PlainText())
	}
}

func (u *hubUI) wantText(where, text string, want ...string) {
	u.t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			u.t.Errorf("%s does not show %q:\n%s", where, w, text)
		}
	}
}

func (u *hubUI) wantNoText(where, text string, unwanted ...string) {
	u.t.Helper()
	for _, w := range unwanted {
		if strings.Contains(text, w) {
			u.t.Errorf("%s must not show %q:\n%s", where, w, text)
		}
	}
}

func (u *hubUI) focused() domain.Ref {
	rec, _ := u.a.focusedRecord()
	return rec.Ref()
}

func (u *hubUI) wantFocused(kind, id string) {
	u.t.Helper()
	if got := u.focused(); got != (domain.Ref{Kind: kind, ID: id}) {
		u.t.Fatalf("focused %s, want %s:%s", got, kind, id)
	}
}

// selectTask focuses the outliner and moves to a visible task with ordinary motions.
func (u *hubUI) selectTask(id string) {
	u.t.Helper()
	u.press("h", "g", "g")
	for range 60 {
		if u.focused() == (domain.Ref{Kind: "task", ID: id}) {
			return
		}
		u.press("j")
	}
	u.t.Fatalf("task %s is not reachable", id)
}

// rows walks the focused list from top to bottom and returns the record of every row.
func (u *hubUI) rows() []domain.Ref {
	u.t.Helper()
	u.press("g", "g")
	var out []domain.Ref
	for range 200 {
		out = append(out, u.focused())
		if u.a.currentFacts().AtBottom {
			return out
		}
		u.press("j")
	}
	u.t.Fatal("j never reaches the bottom of the list")
	return nil
}

// toRow puts the focused list's cursor on one record.
func (u *hubUI) toRow(kind, id string) {
	u.t.Helper()
	want := domain.Ref{Kind: kind, ID: id}
	i := slices.Index(u.rows(), want)
	if i < 0 {
		u.t.Fatalf("no row for %s", want)
	}
	u.press("g", "g")
	for range i {
		u.press("j")
	}
	u.wantFocused(kind, id)
}

const hubTabs = "overview lanes panes artifacts thread"

// tab identifies the visible hub tab of the workspace from fullTask by its contents:
// every tab except the overview shows all records of its own group.
func (u *hubUI) tab() string {
	u.t.Helper()
	hub := u.hub()
	count := func(prefix string) (n int) {
		for i := 1; i <= 5; i++ {
			if strings.Contains(hub, fmt.Sprintf("%s%d", prefix, i)) {
				n++
			}
		}
		return n
	}
	lanes, panes, arts, turns := count("LANE-"), count("PANE-"), count("DOC-"), count("ASK-")
	switch {
	case arts == 5 && turns == 0:
		return "artifacts"
	case turns == 5 && arts == 0:
		return "thread"
	case lanes == 5 && arts == 0 && turns == 0:
		return "lanes"
	case panes == 5 && lanes == 0 && arts == 0 && turns == 0:
		return "panes"
	case lanes > 0 && panes > 0 && arts > 0 && turns > 0:
		return "overview"
	}
	return fmt.Sprintf("unknown (lanes=%d panes=%d docs=%d turns=%d)", lanes, panes, arts, turns)
}

func (u *hubUI) wantTab(want string) {
	u.t.Helper()
	if got := u.tab(); got != want {
		u.t.Fatalf("hub tab = %s, want %s:\n%s", got, want, u.hub())
	}
}

// toTab cycles to a hub tab, from either side of the split.
func (u *hubUI) toTab(want string) {
	u.t.Helper()
	for range 5 {
		if u.tab() == want {
			return
		}
		u.press("t", "h")
	}
	u.t.Fatalf("t h never shows the %s tab, only %s:\n%s", want, u.tab(), u.hub())
}

// fullTask creates task "full" with five lanes, panes, documents and turns, more than the
// overview has room for, and an empty task "bare" after it.
func (u *hubUI) fullTask() {
	u.t.Helper()
	u.task("full", "Full house", "in_progress")
	u.task("bare", "Bare bones", "todo")
	for i := 1; i <= 5; i++ {
		n := fmt.Sprint(i)
		u.add("lane", "lane-"+n, map[string]any{"title": "LANE-" + n, "laneStatus": "running", "taskId": "full"})
		u.mux.add("pane-"+n, "PANE-"+n, "full", "running")
		u.add("document", "doc-"+n, map[string]any{"title": "DOC-" + n, "path": "docs/" + n + ".md", "taskId": "full"})
		u.add("turn", "turn-"+n, map[string]any{"title": "ASK-" + n, "prompt": "ASK-" + n, "response": "REPLY-" + n, "role": "user", "status": "done", "harness": "claude", "taskId": "full"})
	}
}

func (u *hubUI) draft() string {
	u.t.Helper()
	if f, ok := u.a.hostedFacts(); ok && f.Editing {
		return f.Extra["editText"]
	}
	buf := u.a.inputBuffer()
	if buf == nil {
		u.t.Fatal("no text input is active")
	}
	return buf.String()
}

func (u *hubUI) wantInsert(insert bool) {
	u.t.Helper()
	badge := strings.Contains(u.hub(), "INSERT · FOCUSED")
	if (u.a.ui.majorMode == "insert") != insert || badge != insert {
		u.t.Fatalf("mode=%q badge=%v, want insert=%v:\n%s", u.a.ui.majorMode, badge, insert, u.hub())
	}
	if u.a.ui.page != pageTasks {
		u.t.Fatalf("left the Tasks page for %q", u.a.ui.page)
	}
}

func (u *hubUI) compose(text string) {
	u.t.Helper()
	u.press("m")
	u.wantInsert(true)
	u.text(text)
}

func (u *hubUI) wantSent(want ...string) {
	u.t.Helper()
	if !slices.Equal(u.mux.sent, want) {
		u.t.Fatalf("sent %q, want %q (status %q)", u.mux.sent, want, u.a.ui.statusMsg)
	}
}

// --- AC-1, AC-2: catalog, bindings, schema and settings ---

func TestHubActionsOnEverySurface(t *testing.T) {
	cat := catalog.NewDefault()
	tools := map[string]mcp.ToolDefinition{}
	for _, tool := range mcp.NewServer(cat, dispatch.New(nil, cat, nil, nil)).Tools() {
		tools[tool.Name] = tool
	}
	for _, tc := range []struct{ verb, mode, key, when, params string }{
		{"send_prompt", "minor.task", "", "", "id:ref:task! text:string:! paneId:ref:pane harness:ref:harness spawnNew:bool: profileId:ref:profile model:string: projectId:ref:project withoutProject:bool: cwd:dir:"},
		{"hub_compose", "minor.page.tasks", "m", "", ""},
		{"hub_pick_target", "minor.page.tasks", "W", "", "paneId:ref:pane"},
		{"hub_cycle_view", "minor.page.tasks", "t w", "", "view:string:"},
		{"hub_cycle_tab", "minor.page.tasks", "t h", "", "tab:string:=" + strings.ReplaceAll(hubTabs, " ", ",")},
		{"hub_toggle_split", "minor.page.tasks", "g H", "", ""},
	} {
		id := "task." + tc.verb
		sp, ok := cat.FindByNounVerb("task", tc.verb)
		if !ok || sp.ID != id {
			t.Errorf("mabu task %s does not exist", tc.verb)
			continue
		}
		if sp.Mode != tc.mode || sp.DefaultKey != tc.key || sp.When != tc.when {
			t.Errorf("%s: mode=%q key=%q when=%q, want %q %q %q", id, sp.Mode, sp.DefaultKey, sp.When, tc.mode, tc.key, tc.when)
		}
		if sp.Title == "" || sp.Description == "" || sp.ShortLabel == "" {
			t.Errorf("%s needs a title, description and short label", id)
		}
		var params []string
		for _, p := range sp.Params {
			s := p.Name + ":" + p.Type + ":" + p.TargetKind
			if p.Required {
				s += "!"
			}
			if len(p.Enum) > 0 {
				s += "=" + strings.Join(p.Enum, ",")
			}
			params = append(params, s)
		}
		if got := strings.Join(params, " "); got != tc.params {
			t.Errorf("%s params = %q, want %q", id, got, tc.params)
		}
		if _, ok := tools[id]; !ok {
			t.Errorf("%s is missing from MCP tools/list", id)
		}
	}
}

// Whatever row is focused on the page, including the kinds TestNoBindingClashes does not
// list, the hub keys keep their meaning; on other pages they keep their old one.
func TestHubKeysResolveForEveryFocusedKind(t *testing.T) {
	res := keymap.NewResolver(catalog.NewDefault(), nil)
	feed := func(page, kind, keys string) string {
		res.Reset()
		facts := domain.Facts{Page: page, MajorMode: "normal", MinorModes: []string{"minor." + kind}, FocusedKind: kind, HasFocus: kind != ""}
		var m keymap.MatchResult
		for _, k := range strings.Fields(keys) {
			m = res.Feed(k, facts)
		}
		return m.Binding.Action
	}
	keys := map[string]string{"m": "task.hub_compose", "W": "task.hub_pick_target", "t w": "task.hub_cycle_view", "t h": "task.hub_cycle_tab", "g H": "task.hub_toggle_split"}
	for key, want := range keys {
		for _, kind := range []string{"", "task", "lane", "run", "pane", "turn", "question", "document", "pr", "snippet", "link", "video"} {
			if got := feed("tasks", kind, key); got != want {
				t.Errorf("%q on a %q row runs %q, want %q", key, kind, got, want)
			}
		}
	}
	if got := feed("agents", "pane", "W"); got != "pane.switch_workspace" {
		t.Errorf("W on Agents runs %q", got)
	}
	if got := feed("feed", "turn", "m"); got != "feed.pick_profile" {
		t.Errorf("m on Feed runs %q", got)
	}
}

func TestLaneNounAndHubSettingsAreSeeded(t *testing.T) {
	u := newHub(t, 140, 42)
	noun, err := u.st.Get(context.Background(), domain.Ref{Kind: "noun", ID: "lane"})
	if err != nil {
		t.Fatalf("lane noun: %v", err)
	}
	ns := store.RecordToNounSchema(noun)
	if ns.LabelProp != "title" || ns.MinorMode != "minor.lane" || ns.ParentProp != "parentId" || !slices.Contains(ns.Columns, "title") {
		t.Errorf("lane schema = %+v", ns)
	}
	for name, want := range map[string]string{
		"title": "string:", "laneStatus": "enum:", "taskId": "ref:task", "parentId": "ref:lane",
		"paneId": "ref:pane", "worktreeId": "ref:worktree", "branch": "string:", "summary": "text:",
	} {
		p, ok := ns.PropertySpec(name)
		if got := string(p.Type) + ":" + p.TargetKind; !ok || got != want {
			t.Errorf("lane.%s is %q, want %q", name, got, want)
		}
	}
	status, _ := ns.PropertySpec("laneStatus")
	if want := []string{"planned", "running", "review", "done", "merged", "parked", "cancelled"}; !slices.Equal(status.Options, want) {
		t.Errorf("laneStatus options = %q, want %q", status.Options, want)
	}
	mode := u.get("mode", "minor.lane")
	if mode.StringProp("targetKind") != "lane" || !mode.BoolProp("enabled") {
		t.Errorf("minor.lane = %+v", mode.Props)
	}
	for _, id := range []string{"ui.tasks_hub_split", "ui.tasks_lane_strip"} {
		s := u.get("setting", id)
		if v, ok := s.Prop("value"); !ok || v != true || s.StringProp("valueType") != "bool" || s.StringProp("category") != "layout" || s.StringProp("description") == "" {
			t.Errorf("setting %s = %+v", id, s.Props)
		}
	}
}

// --- AC-4: the split hub ---

// shipTask creates a task with at most as many rows per group as the overview shows.
func (u *hubUI) shipTask() {
	u.t.Helper()
	u.task("ship", "Ship the hub", "in_progress")
	u.subtask("ship-sub", "ship", "Wire renderer", "todo")
	u.task("idle", "Idle work", "todo")
	u.add("run", "run-1", map[string]any{"title": "TDD run", "taskId": "ship", "status": "running", "currentStep": "Red contract", "stepLogs": []map[string]any{
		{"id": "s1", "name": "Design", "kind": "agent", "status": "passed"},
		{"id": "s2", "name": "Red contract", "kind": "agent", "status": "running"},
		{"id": "s3", "name": "Build", "kind": "agent", "status": "pending"},
		{"id": "s4", "name": "Land", "kind": "record", "status": "pending"},
	}})
	u.add("lane", "lane-root", map[string]any{"title": "Render lane", "laneStatus": "review", "taskId": "ship"})
	u.add("lane", "lane-a", map[string]any{"title": "Cells", "laneStatus": "done", "taskId": "ship", "parentId": "lane-root"})
	u.mux.add("pane-live", "Builder", "ship", "running")
	u.mux.recent["pane-live"] = []string{"checking types", "compiling widgets"}
	u.add("document", "doc-1", map[string]any{"title": "Hub spec", "path": "docs/hub.md", "taskId": "ship"})
	u.add("turn", "turn-1", map[string]any{"title": "Draw it", "prompt": "Draw the split", "response": "Split is drawn", "role": "user", "status": "done", "harness": "claude", "taskId": "ship", "paneId": "pane-live"})
}

func TestHubShowsLanesPanesArtifactsAndThread(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	u.wantText("view strip", u.strip(), "All", "Active", "Needs You", "Done")
	u.wantText("outliner", u.outliner(), "Ship the hub", "Wire renderer", "Idle work")

	hub := u.hub()
	u.wantText("hub", hub,
		"Ship the hub", "in_progress", "p1", // header
		"Overview", "Lanes", "Panes", "Artifacts", "Thread", // tabs
		"Render lane", "TDD run", // lanes and runs
		"Builder", "running", "compiling widgets", // pane with its live tail
		"Hub spec",                         // artifact
		"Draw the split", "Split is drawn", // both sides of the conversation
		"> Message Builder", // the idle composer, on one line
	)
	u.wantNoText("hub", hub, "INSERT", "Idle work")
	u.wantFocus(false)

	// The hub follows the selected task.
	u.selectTask("idle")
	hub = u.hub()
	u.wantText("hub", hub, "Idle work")
	u.wantNoText("hub", hub, "Render lane", "TDD run", "Builder", "Hub spec", "Draw the split")
}

// The strip directly below a task shows one root cell plus one cell per step or child lane.
func TestLaneStripUnderTask(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	u.add("lane", "lane-b", map[string]any{"title": "Scroll", "laneStatus": "planned", "taskId": "ship", "parentId": "lane-root"})
	lines := strings.Split(u.outliner(), "\n")
	row := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Ship the hub") })
	if row < 0 || row+1 >= len(lines) {
		t.Fatalf("task row not found:\n%s", u.outliner())
	}
	chips := regexp.MustCompile(`[▪▫]+`).FindAllString(lines[row+1], -1)
	slices.Sort(chips)
	if want := []string{"▪▪▪▫▫", "▪▪▫"}; !slices.Equal(chips, want) {
		t.Fatalf("strip %q has chips %q, want %q (run with 4 steps, lane with 2 children)", lines[row+1], chips, want)
	}
	if n := strings.Count(u.outliner(), "▪"); n != 5 {
		t.Errorf("%d filled cells in the outliner, want 5: tasks without lanes have no strip", n)
	}

	pal := u.a.ui.cache.palette
	want := map[string][]vt.Color{
		"▪▪▪▫▫": {pal.Amber, pal.Emerald, pal.Amber, pal.Muted, pal.Muted}, // running: passed, running, pending, pending
		"▪▪▫":   {pal.Cyan, pal.Emerald, pal.Muted},                        // review: done, planned
	}
	snap := u.term.Snapshot(nil)
	cells := snap.Cells[(row+3)*snap.Cols : (row+4)*snap.Cols] // region() starts at y=2
	_, leftW := u.geometry()
	for x := 0; x < leftW-1; x++ {
		var chip strings.Builder
		var colors []vt.Color
		for ; x < leftW-1 && (cells[x].Rune == '▪' || cells[x].Rune == '▫'); x++ {
			chip.WriteRune(cells[x].Rune)
			colors = append(colors, cells[x].FG)
		}
		if chip.Len() > 0 && !slices.Equal(colors, want[chip.String()]) {
			t.Errorf("chip %s colours = %v, want %v", chip.String(), colors, want[chip.String()])
		}
	}
}

// The hub gathers a task's whole subtree, whatever links a record to it, and stays live.
func TestHubAggregatesTheSubtree(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("root", "Root task", "in_progress")
	u.subtask("mid", "root", "Middle task", "todo")
	u.add("task", "leaf", map[string]any{"title": "Leaf task", "status": "todo", "level": 3, "order": 10, "parentId": "mid"})
	u.task("elsewhere", "Elsewhere", "todo")

	u.add("run", "run-leaf", map[string]any{"title": "Leaf run", "taskId": "leaf", "status": "running"})
	u.mux.add("pane-mid", "Middle agent", "mid", "running")
	u.add("pane", "pane-old", map[string]any{"title": "Finished agent", "taskId": "leaf", "runStatus": "exited"})
	u.add("document", "by-task", map[string]any{"title": "By task", "taskId": "leaf"})
	u.add("snippet", "by-pane", map[string]any{"title": "By pane", "paneId": "pane-mid"})
	u.add("link", "by-run", map[string]any{"title": "By run", "url": "https://example.com", "runId": "run-leaf"})
	u.add("turn", "turn-pane", map[string]any{"title": "Pane talk", "prompt": "Pane talk", "role": "user", "paneId": "pane-mid"})
	u.add("document", "foreign", map[string]any{"title": "Foreign doc", "taskId": "elsewhere"})

	u.selectTask("root")
	hub := u.hub()
	u.wantText("hub of the root", hub, "Leaf run", "Middle agent", "Finished agent", "exited", "By task", "By pane", "By run", "Pane talk")
	u.wantNoText("hub of the root", hub, "Foreign doc")

	u.selectTask("leaf")
	hub = u.hub()
	u.wantText("hub of the leaf", hub, "Leaf run", "Finished agent", "By task", "By run")
	u.wantNoText("hub of the leaf", hub, "Middle agent", "By pane", "Pane talk", "Foreign doc")

	// A record captured while the page is open is on the very next frame.
	u.add("pr", "pr-new", map[string]any{"title": "Fresh PR", "taskId": "leaf"})
	u.wantText("next frame", u.hub(), "Fresh PR")
	// A pane without output yet says so.
	u.mux.add("pane-new", "Newborn", "leaf", "running")
	u.wantText("new pane", u.hub(), "Newborn", "awaiting agent output")
}

// --- AC-5: work views ---

func TestWorkViewsFilterTasks(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("quiet", "Quiet", "todo")
	u.task("moving", "Moving", "in_progress")
	u.task("stuck", "Stuck", "blocked")
	u.task("ready", "Ready", "review")
	u.task("shipped", "Shipped", "done")
	u.task("asked", "Asked", "todo")
	u.task("waiting", "Waiting", "todo")
	u.task("unread", "Unseen", "todo")
	u.task("umbrella", "Umbrella", "todo")
	u.subtask("umbrella-sub", "umbrella", "Handle", "todo")
	u.task("settled", "Settled", "todo")
	u.add("question", "q-open", map[string]any{"title": "Which one?", "status": "open", "taskId": "asked"})
	u.add("question", "q-sub", map[string]any{"title": "And here?", "status": "open", "taskId": "umbrella-sub"})
	u.add("question", "q-done", map[string]any{"title": "Old one", "status": "answered", "taskId": "settled"})
	u.mux.add("needs", "Needy", "waiting", "needs_input")
	u.mux.add("busy", "Busy", "settled", "running")
	u.add("turn", "t-new", map[string]any{"prompt": "new", "unread": true, "taskId": "unread"})
	u.add("turn", "t-old", map[string]any{"prompt": "old", "unread": false, "taskId": "settled"})

	views := []struct {
		label string
		tasks []string
	}{
		{"All", []string{"Quiet", "Moving", "Stuck", "Ready", "Shipped", "Asked", "Waiting", "Unseen", "Umbrella", "Handle", "Settled"}},
		{"Active", []string{"Moving", "Shipped"}}, // in progress, and done within the last 30 minutes
		{"Needs You", []string{"Stuck", "Ready", "Asked", "Waiting", "Unseen", "Umbrella", "Handle"}},
		{"Done", []string{"Shipped"}},
	}
	for i := range len(views) + 1 {
		v := views[i%len(views)]
		out := u.outliner()
		for _, title := range views[0].tasks {
			if got, want := strings.Contains(out, title), slices.Contains(v.tasks, title); got != want {
				t.Errorf("view %s shows %q = %v, want %v", v.label, title, got, want)
			}
		}
		strip := u.strip()
		for _, c := range views {
			if !regexp.MustCompile(fmt.Sprintf(`%s\s*\(%d\)`, c.label, len(c.tasks))).MatchString(strip) {
				t.Errorf("in view %s the strip must count %s (%d): %s", v.label, c.label, len(c.tasks), strip)
			}
		}
		// Motions walk exactly the visible tasks.
		if got := len(u.rows()); got != len(v.tasks) {
			t.Errorf("view %s: j walks %d rows, want %d", v.label, got, len(v.tasks))
		}
		u.press("t", "w") // from the last row, so the cursor must be clamped
		if _, ok := u.a.focusedRecord(); !ok {
			t.Errorf("switching away from %s lost the selection", v.label)
		}
	}
}

// In a filtered view every outliner key acts on the task under the cursor.
func TestFilteredViewEditsTheVisibleTask(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("one", "First", "todo")
	u.task("two", "Second", "todo")
	u.task("fin", "Finished", "done")
	u.press("t", "w", "t", "w", "t", "w") // Done
	u.wantFocused("task", "fin")
	u.press("A")
	u.text(" twice")
	u.press("esc")
	if got := u.get("task", "fin").Title(); got != "Finished twice" {
		t.Errorf("edited title = %q", got)
	}
	u.wantFocused("task", "fin")
	if a, b := u.get("task", "one").Title(), u.get("task", "two").Title(); a != "First" || b != "Second" {
		t.Errorf("an invisible task was edited: %q %q", a, b)
	}
}

// Optional params jump directly, so any binding record can target one view or tab.
func TestViewAndTabAcceptDirectTargets(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	u.task("fin", "Finished", "done")
	u.add("binding", "to-done", map[string]any{"key": "f7", "mode": "normal", "action": "task.hub_cycle_view", "args": map[string]any{"view": "done"}, "enabled": true})
	u.add("binding", "to-thread", map[string]any{"key": "f8", "mode": "normal", "action": "task.hub_cycle_tab", "args": map[string]any{"tab": "thread"}, "enabled": true})
	u.screen()
	for range 2 {
		u.press("f8")
		u.wantTab("thread")
	}
	for range 2 {
		u.press("f7")
		if out := u.outliner(); !strings.Contains(out, "Finished") || strings.Contains(out, "Full house") {
			t.Fatalf("not in the Done view:\n%s", out)
		}
	}
}

// --- AC-6: focus, tabs and minor modes ---

func TestHubFocusMovesBothWays(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	u.wantFocus(false)
	for _, tc := range []struct{ in, out []string }{
		{[]string{"l"}, []string{"h"}},
		{[]string{"ctrl+w", "l"}, []string{"ctrl+w", "h"}},
		{[]string{"right"}, []string{"left"}},
		{[]string{"l"}, []string{"esc"}},
	} {
		u.press(tc.in...)
		u.wantFocus(true)
		if ref := u.focused(); ref.Kind == "task" || ref.Kind == "" {
			t.Errorf("%q focuses the hub, but the focused record is %s", tc.in, ref)
		}
		u.press("j", "j")
		u.wantFocus(true)
		u.press(tc.out...)
		u.wantFocus(false)
		u.wantFocused("task", "full") // motions inside the hub never move the task cursor
	}
	// esc drops a pending count before it leaves the hub.
	u.press("l", "3", "esc")
	u.wantFocus(true)
	u.press("esc")
	u.wantFocus(false)
}

func TestHubTabsCycle(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	tabs := strings.Fields(hubTabs)
	u.wantTab(tabs[0])
	for i := range tabs { // t h also works from the outliner
		u.press("t", "h")
		u.wantTab(tabs[(i+1)%len(tabs)])
		u.wantFocus(false)
	}
	u.press("l")
	for i := range tabs {
		u.press("tab")
		u.wantTab(tabs[(i+1)%len(tabs)])
		u.wantFocus(true)
	}
	for i := range tabs {
		u.press("backtab")
		u.wantTab(tabs[(2*len(tabs)-1-i)%len(tabs)])
		u.wantFocus(true)
	}
	if lvl := u.get("task", "bare").IntProp("level"); lvl != 1 {
		t.Errorf("tab inside the hub indented a task to level %d", lvl)
	}
}

func TestHubRowsProjectTheirMinorMode(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	u.add("run", "run-x", map[string]any{"title": "Extra run", "taskId": "full", "status": "running"})
	u.add("pr", "pr-x", map[string]any{"title": "Extra PR", "taskId": "full"})
	u.add("snippet", "snip-x", map[string]any{"title": "Extra snippet", "taskId": "full"})
	u.add("link", "link-x", map[string]any{"title": "Extra link", "url": "https://example.com", "taskId": "full"})
	u.add("video", "video-x", map[string]any{"title": "Extra video", "taskId": "full"})
	u.add("question", "q-x", map[string]any{"title": "Extra question", "status": "open", "taskId": "full"})
	ref := func(kind, id string) domain.Ref { return domain.Ref{Kind: kind, ID: id} }

	// Focusing by content is not possible with the extra rows, so jump by position.
	u.press("l")
	for _, tc := range []struct {
		tab  string
		want []domain.Ref
	}{
		{"lanes", []domain.Ref{ref("lane", "lane-1"), ref("lane", "lane-5"), ref("run", "run-x")}},
		{"panes", []domain.Ref{ref("pane", "pane-1"), ref("pane", "pane-5")}},
		{"artifacts", []domain.Ref{ref("document", "doc-5"), ref("pr", "pr-x"), ref("snippet", "snip-x"), ref("link", "link-x"), ref("video", "video-x"), ref("question", "q-x")}},
		{"thread", []domain.Ref{ref("turn", "turn-1"), ref("turn", "turn-5")}},
	} {
		u.press("tab")
		rows := u.rows()
		for _, want := range tc.want {
			if !slices.Contains(rows, want) {
				t.Errorf("tab %s has no row for %s: %v", tc.tab, want, rows)
				continue
			}
			u.toRow(want.Kind, want.ID)
			facts := u.a.currentFacts()
			if facts.FocusedKind != want.Kind || facts.FocusedID != want.ID || (want.Kind != "run" && !facts.HasMinorMode("minor."+want.Kind)) {
				t.Errorf("%s: facts kind=%q id=%q minor=%v", want, facts.FocusedKind, facts.FocusedID, facts.MinorModes)
			}
			mainW, _ := u.geometry()
			u.wantText("inspector", u.region(mainW, u.w), "› "+want.Kind)
		}
	}
}

func TestThreadIsChronological(t *testing.T) {
	u := newHub(t, 200, 64) // all five turns in view above the dock, whose panes have two lines each
	u.fullTask()
	u.set("turn", "turn-1", "status", "answered") // an update must not reorder the conversation
	u.toTab("thread")
	hub := u.hub()
	last := -1
	for i := 1; i <= 5; i++ {
		for _, part := range []string{"ASK-", "REPLY-"} {
			at := strings.Index(hub, fmt.Sprintf("%s%d", part, i))
			if at <= last {
				t.Fatalf("%s%d is out of order:\n%s", part, i, hub)
			}
			last = at
		}
	}
	u.wantText("thread", hub, "[You]", "[Agent")
	u.press("l")
	var turns []string
	for _, r := range u.rows() {
		if r.Kind == "turn" {
			turns = append(turns, r.ID)
		}
	}
	if want := []string{"turn-1", "turn-2", "turn-3", "turn-4", "turn-5"}; !slices.Equal(turns, want) {
		t.Errorf("rows = %q, want %q", turns, want)
	}
}

func TestEnterOpensHubRows(t *testing.T) {
	setup := func(t *testing.T, tab, kind, id string) *hubUI {
		u := newHub(t, 200, 60)
		u.fullTask()
		u.add("pane", "pane-gone", map[string]any{"title": "Gone", "taskId": "full", "runStatus": "exited"})
		u.add("lane", "lane-pane", map[string]any{"title": "Staffed", "laneStatus": "running", "taskId": "full", "paneId": "pane-4"})
		u.add("run", "run-x", map[string]any{"title": "Extra run", "taskId": "full", "status": "passed"})
		u.add("question", "q-a", map[string]any{"title": "Question A", "status": "open", "taskId": "bare"})
		u.add("question", "q-b", map[string]any{"title": "Question B", "status": "open", "taskId": "full"})
		u.selectTask("full")
		u.press("l")
		for range slices.Index(strings.Fields(hubTabs), tab) {
			u.press("tab")
		}
		u.toRow(kind, id)
		return u
	}
	for _, tc := range []struct{ tab, kind, id string }{
		{"artifacts", "document", "doc-3"},
		{"lanes", "lane", "lane-2"},
		{"lanes", "run", "run-x"},
	} {
		t.Run("show "+tc.id, func(t *testing.T) {
			u := setup(t, tc.tab, tc.kind, tc.id)
			u.press("enter")
			if u.a.ui.page != pageShow || u.a.showRef() != (domain.Ref{Kind: tc.kind, ID: tc.id}) {
				t.Errorf("page=%q show=%s (status %q)", u.a.ui.page, u.a.showRef(), u.a.ui.statusMsg)
			}
		})
	}
	t.Run("exited pane opens on Panes", func(t *testing.T) {
		u := setup(t, "panes", "pane", "pane-gone")
		u.press("enter")
		if u.a.ui.page != pageByPane || u.a.ui.majorMode != "normal" {
			t.Fatalf("page=%q mode=%q (status %q)", u.a.ui.page, u.a.ui.majorMode, u.a.ui.statusMsg)
		}
		u.wantFocused("pane", "pane-gone")
	})
	t.Run("live pane attaches", func(t *testing.T) {
		u := setup(t, "panes", "pane", "pane-3")
		u.press("enter")
		if u.a.ui.page != pageByPane || u.a.ui.majorMode != "terminal" {
			t.Fatalf("page=%q mode=%q", u.a.ui.page, u.a.ui.majorMode)
		}
		u.a.HandleKeyForTest(keymap.Key{Name: "x", Rune: 'x', Raw: []byte("x")})
		if !slices.Equal(u.mux.written, []string{"pane-3"}) {
			t.Errorf("keys go to %q, want pane-3", u.mux.written)
		}
	})
	t.Run("lane jumps to its pane", func(t *testing.T) {
		u := setup(t, "lanes", "lane", "lane-pane")
		u.press("enter")
		if u.a.ui.page != pageByPane {
			t.Fatalf("page=%q", u.a.ui.page)
		}
		u.wantFocused("pane", "pane-4")
	})
	t.Run("question opens its sheet", func(t *testing.T) {
		u := setup(t, "artifacts", "question", "q-b")
		u.press("enter")
		if u.a.ui.page != pageQuestions {
			t.Fatalf("page=%q", u.a.ui.page)
		}
		u.wantFocused("question", "q-b")
	})
	t.Run("turn expands in place", func(t *testing.T) {
		u := setup(t, "thread", "turn", "turn-2")
		var long []string
		for i := range 20 {
			long = append(long, fmt.Sprintf("detail-%02d", i))
		}
		u.set("turn", "turn-2", "response", strings.Join(long, "\n"))
		count := func() int { return strings.Count(u.hub(), "detail-") }
		if n := count(); n >= len(long) {
			t.Fatalf("a collapsed turn already shows %d lines", n)
		}
		u.press("enter")
		if n := count(); n != len(long) || u.a.ui.page != pageTasks {
			t.Fatalf("an expanded turn shows %d of %d lines on page %q", n, len(long), u.a.ui.page)
		}
		u.press("enter")
		if n := count(); n >= len(long) {
			t.Error("enter must collapse the turn again")
		}
	})
}

// Outliner editing keys belong to the outliner only.
func TestHubFocusNeverEditsTasks(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	u.toTab("thread")
	u.press("l")
	u.wantFocus(true)
	for _, key := range []string{"o", "O", "i", "A", "tab", "backtab"} {
		u.press(key)
		if u.a.tasksEditing() || len(u.list("task")) != 2 {
			t.Fatalf("%q in the hub started outliner editing", key)
		}
		for u.a.ui.overlay != overlayNone {
			u.press("esc")
		}
		if u.a.ui.page != pageTasks {
			u.press("g", "5")
		}
	}
	if a, b := u.get("task", "full"), u.get("task", "bare"); a.Title() != "Full house" || b.Title() != "Bare bones" || b.StringProp("parentId") != "" {
		t.Errorf("tasks changed: %v %v", a.Props, b.Props)
	}
}

// --- AC-7: composer ---

func TestComposerSendsToTheAgent(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	u.set("task", "ship", "status", "todo")
	turns := len(u.list("turn"))

	u.compose("world")
	u.press("ctrl+a")
	u.text("hello ")
	u.press("ctrl+e")
	u.text(" junk")
	u.press("ctrl+w", "backspace", "alt+enter")
	u.text("line two")
	const want = "hello world\nline two"
	if got := u.draft(); got != want {
		t.Fatalf("draft = %q, want %q", got, want)
	}
	u.wantText("composer", u.hub(), "hello world", "line two")
	u.wantSent()

	u.press("enter")
	u.wantInsert(false)
	u.wantSent("pane-live|" + want)
	if n := len(u.list("turn")); n != turns+1 {
		t.Fatalf("%d new turns, want 1", n-turns)
	}
	tr := u.find("turn", "prompt", want)
	if tr.StringProp("taskId") != "ship" || tr.StringProp("paneId") != "pane-live" {
		t.Errorf("turn = %v", tr.Props)
	}
	if u.get("task", "ship").StringProp("status") != "in_progress" {
		t.Error("the task was not promoted")
	}
	if u.a.ui.statusIsErr || u.a.ui.statusMsg == "" {
		t.Errorf("status = %q err=%v, want a confirmation", u.a.ui.statusMsg, u.a.ui.statusIsErr)
	}
	u.wantText("thread", u.hub(), "hello world")
	u.press("m")
	u.wantInsert(true)
	if got := u.draft(); got != "" {
		t.Errorf("the sent text came back as a draft: %q", got)
	}
}

func TestComposerSpawnsWithoutLivePane(t *testing.T) {
	u := newHub(t, 140, 42)
	u.task("solo", "Solo task", "todo")
	u.set("task", "solo", "harness", "codex")
	u.wantText("target", u.hub(), "New codex pane")
	u.compose("begin")
	u.press("ctrl+s") // the other way to send
	u.wantInsert(false)
	u.wantSent()
	if len(u.mux.spawned) != 1 || u.mux.spawned[0].TaskID != "solo" || u.mux.spawned[0].Harness != "codex" || u.mux.spawned[0].InitialPrompt != "begin" {
		t.Fatalf("spawned %+v", u.mux.spawned)
	}
	u.wantText("thread", u.hub(), "begin")
	// The conversation continues in the pane that was just opened.
	u.compose("more")
	u.press("enter")
	u.wantSent("spawned-1|more")
}

func TestComposerSwitchesToTheThread(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	u.toTab("artifacts")
	u.compose("look here")
	u.press("enter")
	u.wantInsert(false)
	hub := u.hub()
	u.wantText("thread tab", hub, "look here", "ASK-5")
	u.wantNoText("thread tab", hub, "DOC-1")
	u.press("g", "g")
	u.wantText("thread tab top", u.hub(), "ASK-1")
}

func TestComposerPasteBracketsAndHistory(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	u.press("m")
	u.wantInsert(true)
	u.press("paste_start")
	u.text("a[0]")
	u.press("enter")
	u.text("b]")
	u.press("paste_end")
	u.wantInsert(true) // [ and ] are text here and a pasted newline does not send
	u.wantSent()
	if got := u.draft(); got != "a[0]\nb]" {
		t.Fatalf("draft = %q", got)
	}
	u.press("enter")
	u.wantSent("pane-live|a[0]\nb]")

	u.compose("second")
	u.press("enter")
	u.compose("unsent")
	u.press("ctrl+p")
	if got := u.draft(); got != "second" {
		t.Errorf("ctrl+p = %q, want the last prompt", got)
	}
	u.press("ctrl+p")
	if got := u.draft(); got != "a[0]\nb]" {
		t.Errorf("ctrl+p ctrl+p = %q, want the first prompt", got)
	}
	u.press("ctrl+n", "ctrl+n")
	if got := u.draft(); got != "unsent" {
		t.Errorf("ctrl+n = %q, want the unsent text back", got)
	}
}

func TestComposerKeepsOneDraftPerTask(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	u.compose("for ship")
	u.press("esc")
	u.wantInsert(false)
	u.wantSent()
	u.wantFocus(true) // esc leaves INSERT, not the hub

	u.selectTask("idle")
	u.press("m")
	u.wantInsert(true)
	if got := u.draft(); got != "" {
		t.Fatalf("another task starts with %q", got)
	}
	u.text("for idle")
	u.press("esc")

	for id, want := range map[string]string{"ship": "for ship", "idle": "for idle"} {
		u.selectTask(id)
		u.press("m")
		if got := u.draft(); got != want {
			t.Errorf("draft of %s = %q, want %q", id, got, want)
		}
		u.press("esc")
	}
	u.selectTask("ship")
	u.press("m")
	u.text("!")
	u.press("enter")
	u.wantSent("pane-live|for ship!")
}

func TestComposerIgnoresBlankPrompts(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	turns := len(u.list("turn"))
	for _, key := range []string{"enter", "ctrl+s"} {
		u.press("m", "space", key)
		u.wantSent()
		if n := len(u.list("turn")); n != turns || len(u.mux.spawned) != 0 {
			t.Fatalf("%s on a blank prompt sent something", key)
		}
		if !strings.Contains(u.a.ui.statusMsg, "Type a prompt before sending") || u.a.ui.statusIsErr {
			t.Errorf("status = %q err=%v", u.a.ui.statusMsg, u.a.ui.statusIsErr)
		}
		if u.a.ui.majorMode == "insert" {
			u.press("esc")
		}
	}
}

// A failed send reports the error and keeps every character.
func TestComposerKeepsTextWhenSendingFails(t *testing.T) {
	for _, tc := range []struct {
		name, task string
		fail       func(*hubMux, error)
		retried    func(*hubMux) bool
	}{
		{"live pane", "ship", func(m *hubMux, err error) { m.sendErr = err }, func(m *hubMux) bool { return slices.Equal(m.sent, []string{"pane-live|precious words"}) }},
		{"new pane", "idle", func(m *hubMux, err error) { m.spawnErr = err }, func(m *hubMux) bool { return len(m.spawned) == 1 && m.spawned[0].InitialPrompt == "precious words" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newHub(t, 140, 42)
			u.shipTask()
			u.selectTask(tc.task)
			turns := len(u.list("turn"))
			tc.fail(u.mux, errors.New("pty went away"))
			u.compose("precious words")
			u.press("enter")
			u.wantInsert(false)
			if !u.a.ui.statusIsErr || !strings.Contains(u.a.ui.statusMsg, "pty went away") {
				t.Errorf("status = %q err=%v", u.a.ui.statusMsg, u.a.ui.statusIsErr)
			}
			if n := len(u.list("turn")); n != turns {
				t.Errorf("a failed send stored %d turns", n-turns)
			}
			tc.fail(u.mux, nil)
			u.press("m")
			if got := u.draft(); got != "precious words" {
				t.Fatalf("draft = %q", got)
			}
			u.press("enter")
			if !tc.retried(u.mux) {
				t.Errorf("retry: sent=%q spawned=%+v", u.mux.sent, u.mux.spawned)
			}
		})
	}
}

// --- AC-8: target picker ---

func TestTargetPickerRoutesPrompts(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("main", "Main task", "in_progress")
	u.task("side", "Side task", "todo")
	u.mux.add("p-side", "Sidekick", "side", "running")
	u.mux.add("p-one", "Architect", "main", "running")
	u.mux.add("p-two", "Reviewer", "main", "idle")
	u.mux.add("p-dead", "Departed", "main", "exited")
	target := func() string {
		t.Helper()
		u.hub()
		for _, l := range strings.Split(u.hub(), "\n") {
			if strings.Contains(l, "> Message ") {
				return l
			}
		}
		t.Fatalf("no target line:\n%s", u.hub())
		return ""
	}
	u.wantText("default target", target(), "Reviewer", "auto") // the most recent live pane

	u.press("W")
	var order []string
	for _, it := range u.choices() {
		for _, name := range []string{"Architect", "Reviewer", "New ", "Sidekick", "Departed"} {
			if strings.HasPrefix(strings.TrimSpace(it.Label), name) {
				order = append(order, strings.TrimSpace(name))
			}
		}
	}
	if len(order) != 4 || order[2] != "New" || order[3] != "Sidekick" {
		t.Fatalf("picker order = %q, want the task's live panes, New, then other live panes", order)
	}

	// A short list starts in normal mode: one esc leaves everything as it was.
	if u.a.ui.overlay != overlayPicker || u.a.ui.overlayInsert {
		t.Fatalf("after W: overlay=%q insert=%v", u.a.ui.overlay, u.a.ui.overlayInsert)
	}
	u.press("j", "esc")
	if u.a.ui.overlay != overlayNone {
		t.Fatal("esc must close the picker")
	}
	u.wantText("target after cancel", target(), "Reviewer", "auto")

	send := func(text string) {
		t.Helper()
		u.compose(text)
		u.press("enter")
		u.wantInsert(false)
	}
	u.press("W")
	u.choose("archi", "Architect")
	u.wantText("chosen target", target(), "Architect")
	u.wantNoText("chosen target", target(), "auto")
	send("first")
	u.press("W")
	u.choose("sidek", "Sidekick")
	send("second")
	u.wantSent("p-one|first", "p-side|second")
	if got := u.find("turn", "prompt", "second").StringProp("taskId"); got != "main" {
		t.Errorf("a prompt to a borrowed pane belongs to %q, want the selected task", got)
	}
	u.press("W")
	u.choose("new ", "New ")
	u.wantText("new target", target(), "New ")
	send("third")
	if len(u.mux.spawned) != 1 || u.mux.spawned[0].InitialPrompt != "third" || u.mux.spawned[0].TaskID != "main" {
		t.Errorf("spawned %+v", u.mux.spawned)
	}

	// The choice belongs to the task it was made for.
	u.selectTask("side")
	u.wantText("target of another task", target(), "Sidekick", "auto")
}

// --- AC-9: opt-outs and narrow terminals ---

func TestSplitOptOut(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	split := func() bool { return strings.Contains(u.hub(), "Render lane") }
	wantSplit := func(when string, want bool) {
		t.Helper()
		if split() != want {
			t.Fatalf("%s: split = %v, want %v:\n%s", when, !want, want, u.term.PlainText())
		}
		u.wantText(when, u.screen(), "Ship the hub", "Needs You")
	}
	wantSplit("by default", true)
	u.press("l", "g", "H") // hide it while it holds the focus
	wantSplit("after g H", false)
	u.wantFocused("task", "ship")
	u.press("l", "j")
	u.wantFocused("task", "ship-sub") // l stays on the outliner
	u.press("k", "g", "H")
	wantSplit("after g H twice", true)
	u.set("setting", "ui.tasks_hub_split", "value", false)
	wantSplit("setting off", false)
	u.press("ctrl+w", "l")
	u.wantFocused("task", "ship")
	u.set("setting", "ui.tasks_hub_split", "value", true)
	wantSplit("setting on", true)
}

func TestLaneStripOptOut(t *testing.T) {
	u := newHub(t, 140, 42)
	u.shipTask()
	if !strings.Contains(u.outliner(), "▪") {
		t.Fatal("the lane strip is on by default")
	}
	u.set("setting", "ui.tasks_lane_strip", "value", false)
	u.wantNoText("outliner", u.outliner(), "▪", "▫")
	u.wantText("outliner", u.outliner(), "Ship the hub", "Wire renderer")
	u.wantText("hub", u.hub(), "Render lane", "TDD run")
}

func TestSplitNeeds88Columns(t *testing.T) {
	u := newHub(t, 88, 42)
	u.shipTask()
	u.a.ui.inspectorOpen = false
	for _, tc := range []struct {
		w     int
		split bool
	}{{88, true}, {87, false}, {200, true}, {80, false}} {
		u.resize(tc.w, 42)
		if got := strings.Contains(u.screen(), "Render lane"); got != tc.split {
			t.Errorf("%d columns: split = %v, want %v", tc.w, got, tc.split)
		}
	}
	// Shrinking while the hub is focused hands the focus back to the outliner.
	u.resize(200, 42)
	u.screen()
	u.press("l")
	u.wantFocus(true)
	u.resize(80, 30)
	u.screen()
	u.wantFocused("task", "ship")
	u.press("j")
	u.wantFocused("task", "ship-sub")
}

// INSERT mode without a visible input would swallow what the user types.
func TestComposerIsNeverInvisible(t *testing.T) {
	for _, narrow := range []bool{true, false} {
		u := newHub(t, 140, 42)
		u.shipTask()
		if !strings.Contains(u.hub(), "> Message ") {
			t.Fatal("the composer is docked in the hub by default")
		}
		if narrow {
			u.resize(80, 30)
		} else {
			u.set("setting", "ui.tasks_hub_split", "value", false)
		}
		u.screen()
		u.press("m")
		if u.a.ui.majorMode == "insert" || u.a.ui.overlay != overlayNone {
			u.text("visible words")
			u.wantText("composer without a hub", u.screen(), "visible words")
		} else if u.a.ui.statusMsg == "" {
			t.Errorf("narrow=%v: m does nothing and says nothing", narrow)
		}
	}
}

func TestHubSurvivesEverySize(t *testing.T) {
	u := newHub(t, 200, 60)
	u.fullTask()
	u.toTab("overview")
	u.press("l")
	for range strings.Fields(hubTabs) {
		for _, compose := range []bool{false, true} {
			for _, size := range [][2]int{{200, 60}, {124, 24}, {100, 12}, {124, 8}, {88, 10}, {80, 30}, {40, 10}, {24, 8}, {10, 4}} {
				u.resize(size[0], size[1])
				if u.a.ui.inspectorOpen = size[0] != 88; compose {
					u.press("m")
					u.text("words\n")
				}
				u.screen()
				u.press("j", "G", "esc", "k")
				u.screen()
			}
		}
		u.resize(200, 60)
		u.a.ui.inspectorOpen = true
		u.screen()
		u.press("t", "h")
	}
	u.press("esc")
	u.selectTask("full")
	u.wantText("hub after resizing", u.hub(), "Full house", "Target:")
}

// --- AC-10: states ---

func TestNoTasksIsSafe(t *testing.T) {
	u := newHub(t, 140, 42)
	u.wantText("empty outliner", u.outliner(), "No tasks yet")
	u.wantText("empty hub", u.hub(), "Select or create a task")
	for _, key := range []string{"j", "k", "l", "tab", "backtab", "G", "t", "h", "h", "m", "W", "esc", "esc", "t", "w", "t", "w", "t", "w", "t", "w"} {
		u.press(key)
		u.screen()
		if facts := u.a.currentFacts(); key == "m" && facts.MajorMode != "normal" {
			t.Fatal("m needs a task to talk about")
		}
	}
	f := u.a.currentFacts()
	if !f.Empty || !f.AtTop || !f.AtBottom || f.HasFocus {
		t.Errorf("facts = %+v", f)
	}
	if len(u.list("task"))+len(u.list("turn"))+len(u.mux.spawned) != 0 {
		t.Error("keys on an empty page created records")
	}
}

func TestEmptyViewIsSafe(t *testing.T) {
	u := newHub(t, 140, 42)
	u.task("one", "Only task", "todo")
	u.press("t", "w", "t", "w", "t", "w")
	u.wantText("empty view", u.outliner(), "No tasks in Done view")
	before := u.st.Epoch()
	for _, key := range []string{"j", "k", "s", "l", "enter", "h"} {
		if key == "enter" && u.a.ui.majorMode != "normal" {
			t.Fatal("the empty view left NORMAL mode")
		}
		if key != "enter" { // enter in the outliner may start a new task, as on an empty page
			u.press(key)
		}
		u.screen()
	}
	if _, ok := u.a.focusedRecord(); ok || !u.a.currentFacts().Empty {
		t.Error("an invisible task is focused")
	}
	if u.st.Epoch() != before {
		t.Error("keys in an empty view changed the store")
	}
	u.press("t", "w")
	u.wantFocused("task", "one")

	u.press("/")
	u.text("zzqqxx")
	u.press("enter")
	u.wantText("search without matches", u.outliner(), "No tasks in")
	u.press("esc")
	u.wantText("cleared search", u.outliner(), "Only task")
}

func TestEmptyHubSectionsSayWhatToDo(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("bare", "Bare bones", "todo")
	hints := []string{"No lanes or runs yet", "No panes attached", "No artifacts captured yet", "No agent messages yet"}
	u.wantText("overview", u.hub(), hints...)
	u.press("l")
	for i := range hints {
		u.press("tab")
		hub := u.hub()
		u.wantText("empty tab", hub, hints[i])
		for j, other := range hints {
			if j != i {
				u.wantNoText("empty tab", hub, other)
			}
		}
		u.press("j", "k", "G", "g", "g")
		u.wantFocused("task", "bare") // the task itself stays the context
		if u.a.tasksEditing() {
			t.Error("an empty tab must not edit the task")
		}
	}
	u.press("esc")
	u.wantFocus(false)
}

// Strips make rows two or three lines tall; the selected row must stay on screen anyway.
func TestSelectionStaysVisibleWhileScrolling(t *testing.T) {
	u := newHub(t, 140, 24)
	for i := range 30 {
		id := fmt.Sprintf("t%02d", i)
		u.task(id, "Task-"+id, "todo")
		if i%3 != 0 {
			u.add("lane", "lane-"+id, map[string]any{"title": "Lane", "laneStatus": "running", "taskId": id})
		}
		u.add("turn", "turn-"+id, map[string]any{"title": "Msg-" + id, "prompt": "Msg-" + id, "response": "ok", "taskId": "t00"})
	}
	check := func(where, text string) {
		t.Helper()
		rec, _ := u.a.focusedRecord()
		if !strings.Contains(text, rec.Title()) {
			t.Fatalf("%s: selected %q is off screen:\n%s", where, rec.Title(), text)
		}
	}
	walk := func(where string, view func() string) {
		t.Helper()
		n := len(u.rows())
		check(where+" bottom", view())
		for range n {
			u.press("k")
			check(where+" up", view())
		}
		for range n {
			u.press("j")
			check(where+" down", view())
		}
		u.press("g", "g")
		check(where+" top", view())
	}
	if !strings.Contains(u.outliner(), "▪") {
		t.Fatal("lane strips are missing")
	}
	walk("outliner", u.outliner)
	u.press("l", "backtab")           // the thread tab
	u.wantFocused("turn", "turn-t20") // the first row of the newest page
	walk("thread", u.hub)
}

func TestRelatedPanesLanesAndTurnsAppearInTaskHub(t *testing.T) {
	u := newHub(t, 140, 30)
	ctx := context.Background()
	u.task("parent", "Mabuchii", "todo")
	u.subtask("child", "parent", "Assign to task", "todo")
	childRef := domain.Ref{Kind: "task", ID: "child"}

	// Two live panes spawned with NO taskId, then related via relation.add from either side.
	u.mux.add("pane-from", "Pane-From-Side", "", "running")
	u.add("pane", "pane-from", map[string]any{"title": "Pane-From-Side", "runStatus": "running", "taskId": ""})
	u.mux.add("pane-to", "Pane-To-Side", "", "running")
	u.add("pane", "pane-to", map[string]any{"title": "Pane-To-Side", "runStatus": "running", "taskId": ""})

	// Turn and doc owned by pane-from (no direct taskId).
	u.add("turn", "turn-from", map[string]any{"title": "Pane turn", "prompt": "Pane turn prompt", "response": "ok", "paneId": "pane-from"})
	u.add("document", "doc-from", map[string]any{"title": "Pane-Doc", "paneId": "pane-from"})
	// Lane related via relates_to from the task side (no taskId prop).
	u.add("lane", "lane-rel", map[string]any{"title": "Related-Lane", "laneStatus": "planned"})

	if _, err := u.st.Relate(ctx, domain.Ref{Kind: "pane", ID: "pane-from"}, "relates_to", childRef, nil); err != nil {
		t.Fatalf("relate pane->task: %v", err)
	}
	if _, err := u.st.Relate(ctx, childRef, "relates_to", domain.Ref{Kind: "pane", ID: "pane-to"}, nil); err != nil {
		t.Fatalf("relate task->pane: %v", err)
	}
	if _, err := u.st.Relate(ctx, childRef, "relates_to", domain.Ref{Kind: "lane", ID: "lane-rel"}, nil); err != nil {
		t.Fatalf("relate task->lane: %v", err)
	}
	u.a.refreshCacheIfNeeded()

	// Select child task ("Assign to task") and verify Overview shows both panes, lane, doc, and turn.
	u.press("j")
	u.wantFocused("task", "child")
	ov := u.hub()
	u.wantText("child overview", ov, "Pane-From-Side", "Pane-To-Side", "Related-Lane", "Pane-Doc", "Pane turn prompt")

	// Panes tab shows both related panes.
	u.press("l", "tab", "tab")
	u.wantText("child panes tab", u.hub(), "Pane-From-Side", "Pane-To-Side")

	// Parent task rolls up related panes and lane too.
	u.press("backtab", "backtab", "esc", "k")
	u.wantFocused("task", "parent")
	u.wantText("parent overview rollup", u.hub(), "Pane-From-Side", "Pane-To-Side", "Related-Lane")

	// Agents workspace filter and enrichPaneInfo also recognize related panes.
	u.a.tell(pageAgents, agents.Workspace("child"))
	ws := u.a.visibleWorkspacePanes()
	if len(ws) != 2 {
		t.Fatalf("visibleWorkspacePanes(child) = %d, want 2", len(ws))
	}
	for _, p := range ws {
		if p.TaskID != "child" {
			t.Errorf("enriched pane %s TaskID = %q, want child", p.ID, p.TaskID)
		}
	}

	// task.send_prompt resolves a related live pane instead of spawning a duplicate.
	res, err := u.a.dispatcher.Execute(ctx, "task.send_prompt", map[string]any{"id": "child", "text": "hello related pane"})
	if err != nil {
		t.Fatalf("task.send_prompt: %v", err)
	}
	data := res.Data.(map[string]any)
	if data["spawned"] != false {
		t.Fatalf("expected task.send_prompt to reuse related pane, got %+v", data)
	}
}
