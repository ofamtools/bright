package dispatch_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/mcp"
	"bright/internal/mux"
	"bright/internal/store"
)

// Contract for task-06f1cb45 (AC-3). Locked in step 2: do not edit.
//
// task.send_prompt runs against a recording multiplexer, so no test starts a process
// and every delivery is checked exactly: which pane, which text, how many turns.

// recordingMux overrides the calls task.send_prompt may make. Any other call hits the
// nil embedded Backend and panics, which is the intended failure.
type recordingMux struct {
	mux.Backend
	panes    []mux.PaneInfo
	sent     []string // "pane|text|submit"
	spawned  []mux.SpawnOptions
	sendErr  error
	spawnErr error
}

func (m *recordingMux) List() []mux.PaneInfo { return slices.Clone(m.panes) }

func (m *recordingMux) Get(id string) (mux.PaneInfo, bool) {
	for _, p := range m.panes {
		if p.ID == id {
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}

func (m *recordingMux) SendLine(id, text string, submit bool) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, fmt.Sprintf("%s|%s|%v", id, text, submit))
	return nil
}

func (m *recordingMux) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	if m.spawnErr != nil {
		return mux.PaneInfo{}, m.spawnErr
	}
	m.spawned = append(m.spawned, o)
	p := mux.PaneInfo{ID: fmt.Sprintf("spawned-%d", len(m.spawned)), Title: o.Title, Harness: o.Harness, Cwd: o.Cwd, TaskID: o.TaskID, Status: "running", Alive: true}
	m.panes = append(m.panes, p)
	return p, nil
}

type promptFixture struct {
	t    *testing.T
	st   *store.Store
	disp *dispatch.Dispatcher
	mux  *recordingMux // nil when headless
}

// newPromptFixture seeds a parent task with one subtask, and one unrelated task.
func newPromptFixture(t *testing.T, headless bool) *promptFixture {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	f := &promptFixture{t: t, st: st}
	f.create("task", "parent", map[string]any{"title": "Alpha rollout", "status": "todo", "harness": "codex", "cwd": "/work/alpha"})
	f.create("task", "child", map[string]any{"title": "Child step", "status": "todo", "level": 2, "parentId": "parent"})
	f.create("task", "other", map[string]any{"title": "Zeta unrelated", "status": "todo"})
	if headless {
		f.disp = dispatch.New(st, catalog.NewDefault(), nil, nil)
	} else {
		f.mux = &recordingMux{}
		f.disp = dispatch.New(st, catalog.NewDefault(), f.mux, nil)
	}
	return f
}

func (f *promptFixture) create(kind, id string, props map[string]any) {
	f.t.Helper()
	if _, err := f.st.Create(context.Background(), kind, id, props); err != nil {
		f.t.Fatal(err)
	}
}

// pane adds a pane whose last output was age ago, both live and as a stored record.
func (f *promptFixture) pane(id, title, taskID string, alive bool, age time.Duration) {
	f.t.Helper()
	f.create("pane", id, map[string]any{"title": title, "taskId": taskID, "harness": "omp"})
	status := "idle"
	if !alive {
		status = "exited"
	}
	at := time.Now().Add(-age)
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: id, Title: title, TaskID: taskID, Harness: "omp", Alive: alive, Status: status, StartedAt: at, LastOutput: at})
}

func (f *promptFixture) send(args map[string]any) dispatch.Result {
	f.t.Helper()
	res, err := f.disp.Execute(context.Background(), "task.send_prompt", args)
	if err != nil {
		f.t.Fatalf("task.send_prompt %v: %v", args, err)
	}
	return res
}

func (f *promptFixture) turns() []domain.Record {
	f.t.Helper()
	recs, err := f.st.List(context.Background(), domain.Query{Kind: "turn"})
	if err != nil {
		f.t.Fatal(err)
	}
	return recs
}

func (f *promptFixture) status(taskID string) string {
	f.t.Helper()
	return prop(f.t, f.st, "task", taskID, "status")
}

// wantTurn requires exactly one turn, for this task and pane, holding the text verbatim.
func (f *promptFixture) wantTurn(taskID, paneID, text string) domain.Record {
	f.t.Helper()
	turns := f.turns()
	if len(turns) != 1 {
		f.t.Fatalf("%d turns were stored, want exactly 1: %+v", len(turns), turns)
	}
	tr := turns[0]
	for key, want := range map[string]string{"taskId": taskID, "paneId": paneID, "prompt": text, "role": "user", "status": "working"} {
		if got := tr.StringProp(key); got != want {
			f.t.Errorf("turn.%s = %q, want %q", key, got, want)
		}
	}
	rels, err := f.st.Related(context.Background(), tr.Ref(), "")
	if err != nil {
		f.t.Fatal(err)
	}
	if !slices.ContainsFunc(rels, func(r domain.Relation) bool { return r.To == (domain.Ref{Kind: "task", ID: taskID}) }) {
		f.t.Errorf("the turn is not related to task %s: %+v", taskID, rels)
	}
	return tr
}

func (f *promptFixture) wantSent(want ...string) {
	f.t.Helper()
	if !slices.Equal(f.mux.sent, want) {
		f.t.Errorf("delivered %q, want %q", f.mux.sent, want)
	}
}

func (f *promptFixture) wantResult(res dispatch.Result, taskID, paneID string, spawned bool) {
	f.t.Helper()
	if res.UIEffect != "" {
		f.t.Errorf("UIEffect = %q: sending must never move the user off the Tasks page", res.UIEffect)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		f.t.Fatalf("Data is %T, want map[string]any", res.Data)
	}
	if data["taskId"] != taskID || data["paneId"] != paneID || data["spawned"] != spawned {
		f.t.Errorf("Data = %v, want taskId=%s paneId=%s spawned=%v", data, taskID, paneID, spawned)
	}
}

func TestSendPromptToExplicitPane(t *testing.T) {
	f := newPromptFixture(t, false)
	// The pane works on another task: the turn must still belong to the prompted task.
	f.pane("p-one", "Builder", "other", true, time.Minute)
	f.pane("p-two", "Reviewer", "parent", true, 0)

	const text = "first line\nsecond line"
	res := f.send(map[string]any{"id": "parent", "paneId": "p-one", "text": text})
	f.wantResult(res, "parent", "p-one", false)
	f.wantSent("p-one|" + text + "|true")
	tr := f.wantTurn("parent", "p-one", text)
	if tr.StringProp("harness") != "omp" {
		t.Errorf("turn.harness = %q, want the harness of the target pane", tr.StringProp("harness"))
	}
	if tr.BoolProp("unread") {
		t.Error("the user's own prompt must not be unread")
	}
	if id := res.Data.(map[string]any)["turnId"]; id != tr.ID {
		t.Errorf("Data.turnId = %v, want %s", id, tr.ID)
	}
	if !strings.Contains(res.Message, "Builder") || !strings.Contains(res.Message, "Alpha rollout") {
		t.Errorf("message %q must name the pane and the task", res.Message)
	}
	if len(f.mux.spawned) != 0 {
		t.Errorf("spawned %d panes for a live target", len(f.mux.spawned))
	}
	if f.status("parent") != "in_progress" || f.status("other") != "todo" {
		t.Errorf("status: parent=%q other=%q, want in_progress and todo", f.status("parent"), f.status("other"))
	}
}

func TestSendPromptResolvesLabelsThroughMCP(t *testing.T) {
	f := newPromptFixture(t, false)
	f.pane("p-one", "Builder", "", true, 0)
	srv := mcp.NewServer(f.disp.Catalog(), f.disp)
	if _, err := srv.CallTool(context.Background(), "task.send_prompt", map[string]any{"id": "Alpha rollout", "paneId": "Builder", "text": "go"}); err != nil {
		t.Fatal(err)
	}
	f.wantSent("p-one|go|true")
	f.wantTurn("parent", "p-one", "go")
}

// Without a paneId the prompt goes to the best live pane of the task's own subtree.
func TestSendPromptPicksAttachedLivePane(t *testing.T) {
	type pane struct {
		id, task string
		alive    bool
		age      time.Duration
	}
	for _, tc := range []struct {
		name  string
		panes []pane
		want  string // "" = nothing suitable, so a pane is spawned
	}{
		{"pane on the task", []pane{{"a", "parent", true, 0}}, "a"},
		{"pane on a subtask", []pane{{"a", "child", true, 0}}, "a"},
		{"own pane before a more recent subtask pane", []pane{{"sub", "child", true, 0}, {"own", "parent", true, time.Hour}}, "own"},
		{"most recent of the task's panes", []pane{{"old", "parent", true, time.Hour}, {"new", "parent", true, time.Minute}, {"mid", "parent", true, 2 * time.Minute}}, "new"},
		{"dead panes are skipped", []pane{{"dead", "parent", false, 0}, {"live", "child", true, time.Hour}}, "live"},
		{"only a dead pane", []pane{{"dead", "parent", false, 0}}, ""},
		{"only an unrelated pane", []pane{{"a", "other", true, 0}, {"b", "", true, 0}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPromptFixture(t, false)
			for _, p := range tc.panes {
				f.pane(p.id, "Pane "+p.id, p.task, p.alive, p.age)
			}
			res := f.send(map[string]any{"id": "parent", "text": "continue"})
			if tc.want == "" {
				f.wantSent()
				f.wantResult(res, "parent", "spawned-1", true)
				f.wantTurn("parent", "spawned-1", "continue")
				return
			}
			f.wantSent(tc.want + "|continue|true")
			f.wantResult(res, "parent", tc.want, false)
			f.wantTurn("parent", tc.want, "continue")
			if len(f.mux.spawned) != 0 {
				t.Error("spawned a duplicate pane")
			}
		})
	}
}

func TestSendPromptDoesNotBorrowTheParentPane(t *testing.T) {
	f := newPromptFixture(t, false)
	f.pane("a", "Parent agent", "parent", true, 0)
	f.wantResult(f.send(map[string]any{"id": "child", "text": "go"}), "child", "spawned-1", true)
	f.wantSent()
}

func TestSendPromptSpawnsAnchoredPane(t *testing.T) {
	for _, tc := range []struct {
		name, task string
		args       map[string]any
		harness    string
		live       bool
	}{
		{"harness of the task", "parent", nil, "codex", false},
		{"explicit harness", "parent", map[string]any{"harness": "omp"}, "omp", false},
		{"default harness", "other", nil, "antigravity", false},
		{"spawnNew ignores a live pane", "parent", map[string]any{"spawnNew": true}, "codex", true},
		{"spawnNew overrides paneId", "parent", map[string]any{"spawnNew": true, "paneId": "live"}, "codex", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPromptFixture(t, false)
			if _, err := f.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "agent.default_harness"}, "value", "antigravity"); err != nil {
				t.Fatal(err)
			}
			if tc.live {
				f.pane("live", "Live agent", "parent", true, 0)
			}
			args := map[string]any{"id": tc.task, "text": "start here"}
			for k, v := range tc.args {
				args[k] = v
			}
			res := f.send(args)
			f.wantResult(res, tc.task, "spawned-1", true)
			f.wantSent()
			if len(f.mux.spawned) != 1 {
				t.Fatalf("%d spawns, want 1", len(f.mux.spawned))
			}
			sp := f.mux.spawned[0]
			// The prompt is what the user typed, without any appended filler.
			if sp.TaskID != tc.task || sp.Harness != tc.harness || sp.InitialPrompt != "start here" {
				t.Errorf("spawned task=%q harness=%q prompt=%q", sp.TaskID, sp.Harness, sp.InitialPrompt)
			}
			if sp.Cwd != prop(t, f.st, "task", tc.task, "cwd") {
				t.Errorf("cwd = %q, want the cwd of the task", sp.Cwd)
			}
			f.wantTurn(tc.task, "spawned-1", "start here")
			rels, err := f.st.Related(context.Background(), domain.Ref{Kind: "pane", ID: "spawned-1"}, "works_on")
			if err != nil || len(rels) != 1 || rels[0].To.ID != tc.task {
				t.Errorf("works_on = %+v (err=%v), want the task", rels, err)
			}
			if got := f.status(tc.task); got != "in_progress" {
				t.Errorf("status = %q, want in_progress", got)
			}
		})
	}
}

func TestSendPromptOnlyPromotesTodo(t *testing.T) {
	for _, spawnNew := range []bool{false, true} {
		for _, status := range []string{"in_progress", "review", "blocked", "done"} {
			f := newPromptFixture(t, false)
			f.pane("a", "Agent", "parent", true, 0)
			if _, err := f.st.SetProperty(context.Background(), domain.Ref{Kind: "task", ID: "parent"}, "status", status); err != nil {
				t.Fatal(err)
			}
			f.send(map[string]any{"id": "parent", "text": "go", "spawnNew": spawnNew})
			if got := f.status("parent"); got != status {
				t.Errorf("spawnNew=%v: status %q became %q", spawnNew, status, got)
			}
		}
	}
}

// Every rejected prompt says why and leaves store and panes alone.
func TestSendPromptRejectionsChangeNothing(t *testing.T) {
	notFound := func(err error) bool { return errors.Is(err, store.ErrNotFound) }
	for _, tc := range []struct {
		name     string
		args     map[string]any
		sendErr  error
		spawnErr error
		is       func(error) bool
		mentions string
	}{
		{name: "empty text", args: map[string]any{"id": "parent", "text": ""}, mentions: "prompt text is required"},
		{name: "missing text", args: map[string]any{"id": "parent"}, mentions: "prompt text is required"},
		{name: "blank text", args: map[string]any{"id": "parent", "text": " \n\t "}, mentions: "prompt text is required"},
		{name: "unknown task", args: map[string]any{"id": "zzqqxx", "text": "go"}, is: notFound, mentions: "zzqqxx"},
		{name: "dead pane", args: map[string]any{"id": "parent", "text": "go", "paneId": "dead"}, mentions: `pane "dead" is not running`},
		{name: "stored pane that is not live", args: map[string]any{"id": "parent", "text": "go", "paneId": "stored"}, mentions: `pane "stored" is not running`},
		{name: "unknown pane", args: map[string]any{"id": "parent", "text": "go", "paneId": "zzqqxx"}, mentions: "zzqqxx"},
		{name: "write failure", args: map[string]any{"id": "parent", "text": "go", "paneId": "live"}, sendErr: errors.New("pty closed"), mentions: "pty closed"},
		{name: "spawn failure", args: map[string]any{"id": "parent", "text": "go", "spawnNew": true}, spawnErr: errors.New("no such binary"), mentions: "no such binary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPromptFixture(t, false)
			f.pane("live", "Live agent", "parent", true, 0)
			f.pane("dead", "Dead agent", "parent", false, 0)
			f.create("pane", "stored", map[string]any{"title": "Yesterday", "taskId": "parent"})
			f.mux.sendErr, f.mux.spawnErr = tc.sendErr, tc.spawnErr
			before := f.st.Epoch()

			_, err := f.disp.Execute(context.Background(), "task.send_prompt", tc.args)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.mentions) || (tc.is != nil && !tc.is(err)) {
				t.Errorf("err = %v, want it to mention %q", err, tc.mentions)
			}
			f.wantSent()
			if n := len(f.turns()); n != 0 {
				t.Errorf("%d turns were stored", n)
			}
			if len(f.mux.spawned) != 0 || f.st.Epoch() != before || f.status("parent") != "todo" {
				t.Errorf("a rejected prompt changed state: spawned=%d epoch %d -> %d status=%q", len(f.mux.spawned), before, f.st.Epoch(), f.status("parent"))
			}
		})
	}
}

// The CLI and tests run without a multiplexer: the prompt is recorded, never executed.
func TestSendPromptHeadless(t *testing.T) {
	f := newPromptFixture(t, true)
	f.create("pane", "stored", map[string]any{"title": "Recorded pane", "harness": "omp"})
	f.wantResult(f.send(map[string]any{"id": "parent", "text": "go", "paneId": "stored"}), "parent", "stored", false)
	f.wantTurn("parent", "stored", "go")
	if f.status("parent") != "in_progress" {
		t.Errorf("status = %q", f.status("parent"))
	}

	f = newPromptFixture(t, true)
	res := f.send(map[string]any{"id": "parent", "text": "go"})
	panes, err := f.st.List(context.Background(), domain.Query{Kind: "pane"})
	if err != nil || len(panes) != 1 {
		t.Fatalf("panes = %+v (err=%v), want one recorded pane", panes, err)
	}
	f.wantResult(res, "parent", panes[0].ID, true)
	f.wantTurn("parent", panes[0].ID, "go")
}

// Hub actions called from the CLI or MCP report the effect the TUI would apply.
func TestHubActionsAreHeadlessEffects(t *testing.T) {
	f := newPromptFixture(t, true)
	for id, args := range map[string]map[string]any{
		"task.hub_compose":          {},
		"task.hub_pick_target":      {},
		"task.hub_cycle_view":       {"view": "done"},
		"task.hub_cycle_today_view": {"view": "created_modified"},
		"task.hub_cycle_tab":        {"tab": "thread"},
		"task.hub_toggle_split":     {},
		"task.hub_toggle_dock":      {},
	} {
		before := f.st.Epoch()
		res, err := f.disp.Execute(context.Background(), id, args)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		if res.ActionID != id || res.UIEffect != id || res.Message == "" {
			t.Errorf("%s: result = %+v", id, res)
		}
		for k, v := range args {
			if res.Meta[k] != v {
				t.Errorf("%s: Meta[%s] = %v, want %v", id, k, res.Meta[k], v)
			}
		}
		if f.st.Epoch() != before {
			t.Errorf("%s changed the store", id)
		}
	}
}

func TestTaskDispatchAgentPromptTargetsCurrentTaskAndSubtasks(t *testing.T) {
	f := newPromptFixture(t, false)
	f.create("task", "grandchild", map[string]any{
		"title":    "Grandchild step",
		"status":   "todo",
		"level":    3,
		"parentId": "child",
	})

	if _, err := f.disp.Execute(context.Background(), "task.dispatch_agent", map[string]any{"id": "child"}); err != nil {
		t.Fatalf("task.dispatch_agent: %v", err)
	}
	if len(f.mux.spawned) != 1 {
		t.Fatalf("spawned = %d, want 1", len(f.mux.spawned))
	}
	prompt := f.mux.spawned[0].InitialPrompt
	if !strings.Contains(prompt, "the current task and all of its subtasks") {
		t.Fatalf("prompt missing current-task-and-subtasks framing:\n%s", prompt)
	}
	if strings.Contains(strings.ToLower(prompt), "entire task tree") {
		t.Fatalf("prompt must not say 'entire task tree':\n%s", prompt)
	}
	if !strings.Contains(prompt, "child") || !strings.Contains(prompt, "grandchild") {
		t.Fatalf("prompt must include dispatched task and its subtask:\n%s", prompt)
	}
	if strings.Contains(prompt, "Alpha rollout") {
		t.Fatalf("prompt must not include ancestor parent task:\n%s", prompt)
	}
}
