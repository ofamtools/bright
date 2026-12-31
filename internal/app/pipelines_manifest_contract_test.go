package app

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// Contract for run-39cd14b6 (docs/spec-manifest-task-handoff.md, AC-11 and the page states
// of section 4). Locked in step 2: do not edit.
//
// The Pipelines page is reached and driven by keystrokes and checked on the rendered frame.
// The selected-run header must read:
//
//	Selected Run <run title> · ◆ <task title> [<status> <priority>] · <run status> · <summary>[ · manifest]
//
// with "no task" in place of the task part when the run has none, and never an empty "()".

const (
	pipeFlowID    = "pipe-zetaflow"
	pipeFlowTitle = "Zetaflow"
	pipeHeader    = "Selected Run"
)

type pipeUI struct {
	*uiHarness
}

// newPipeUI opens the app on a workspace with the default seeds plus one pipeline that has
// two shell steps and no runs. No test starts a process.
func newPipeUI(t *testing.T) *pipeUI {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	_, _ = st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.PipelinesPageSetting}, map[string]any{"value": false})
	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	pipe := pipeline.NewEngine(st, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, nil, pipe)})
	a.SetSize(uiW, uiH)
	u := &pipeUI{&uiHarness{t: t, st: st, a: a, term: vt.New(uiW, uiH)}}
	u.add("pipeline", pipeFlowID, map[string]any{
		"title": pipeFlowTitle,
		"steps": []map[string]any{
			{"id": "z1", "name": "Build", "kind": "shell", "command": "echo BUILD_OK"},
			{"id": "z2", "name": "Check", "kind": "shell", "command": "echo CHECK_OK"},
		},
	})
	return u
}

func (u *pipeUI) add(kind, id string, props map[string]any) {
	u.t.Helper()
	if _, err := u.st.Create(context.Background(), kind, id, props); err != nil {
		u.t.Fatal(err)
	}
}

// open jumps to the test pipeline with the pipeline picker: g k, its title, enter.
func (u *pipeUI) open() {
	u.t.Helper()
	u.screen()
	u.press("g", "k")
	if !u.a.ui.overlayInsert { // a short list starts in normal mode, where e edits
		u.press("i")
	}
	u.text(pipeFlowTitle)
	pickFocused(u.a)
	u.screen()
	if u.a.ui.page != pagePipelines || u.a.ui.overlay != overlayNone {
		u.t.Fatalf("g k %s enter left page %q overlay %q", pipeFlowTitle, u.a.ui.page, u.a.ui.overlay)
	}
	if sel, _ := u.a.selectedPipeline(); sel.ID != pipeFlowID {
		u.t.Fatalf("picker selected pipeline %q, want %q", sel.ID, pipeFlowID)
	}
}

// run stores a run of the test pipeline; runs are listed in ID order.
func (u *pipeUI) run(id string, props map[string]any) {
	u.t.Helper()
	all := map[string]any{"pipelineId": pipeFlowID, "title": pipeFlowTitle}
	for k, v := range props {
		all[k] = v
	}
	u.add("run", id, all)
}

// header renders a frame and returns the selected-run header, without its key hint.
func (u *pipeUI) header() string {
	u.t.Helper()
	line := u.line(pipeHeader)
	line = line[strings.Index(line, pipeHeader):]
	line, _, _ = strings.Cut(line, "  (tab edit steps)")
	return strings.TrimRight(line, " ")
}

func (u *pipeUI) wantHeader(want string) {
	u.t.Helper()
	if got := u.header(); got != want {
		u.t.Errorf("selected-run header\n got %q\nwant %q", got, want)
	}
}

// --- empty ---

func TestPipelinesPageWithoutRunsInvitesARun(t *testing.T) {
	u := newPipeUI(t)
	u.open()
	scr := u.screen()
	if !strings.Contains(scr, "No runs yet — press r to execute deterministically") {
		t.Errorf("a pipeline without runs must invite a run:\n%s", scr)
	}
	if strings.Contains(scr, pipeHeader) || strings.Contains(scr, "TASKS IN PIPELINE") {
		t.Errorf("a pipeline without runs has no selected run and no matrix:\n%s", scr)
	}
	// The header helper is where the page states live: one pure function in the page's file.
	const file = "pages_pipe_data_cfg.go"
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "\n"); n >= 650 {
		t.Errorf("%s has %d lines, want under 650", file, n)
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "formatSelectedRunHeader" {
			found = true
			if fn.Recv != nil {
				t.Errorf("formatSelectedRunHeader must be a plain function, not a method")
			}
		}
	}
	if !found {
		t.Errorf("%s must declare formatSelectedRunHeader", file)
	}
}

// --- populated / running ---

func TestPipelinesHeaderShowsBoundTaskAndManifest(t *testing.T) {
	u := newPipeUI(t)
	u.add("task", "t-ui", map[string]any{"title": "Ship header", "status": "in_progress", "priority": "p0", "level": 1})
	u.run("run-a", map[string]any{
		"title": pipeFlowTitle + " · Ship header", "taskId": "t-ui", "taskTitle": "Ship header",
		"status": "running", "currentStep": "Build", "summary": "Executing Build",
		"manifestPath": "/runs/run-a/manifest.json",
		"stepLogs": []map[string]any{
			{"id": "z1", "name": "Build", "kind": "shell", "status": "running", "output": "BUILD_TAIL"},
			{"id": "z2", "name": "Check", "kind": "shell", "status": "pending"},
		},
	})
	u.open()

	u.wantHeader("Selected Run Zetaflow · Ship header · ◆ Ship header [in_progress p0] · running · Executing Build · manifest")
	scr := u.screen()
	if strings.Contains(scr, "()") || strings.Contains(scr, "(Ship header)") {
		t.Errorf("the header must not wrap the task in parentheses:\n%s", u.header())
	}
	if !strings.Contains(scr, "TASKS IN PIPELINE (1)") || !strings.Contains(u.line("BUILD_TAIL"), "Build") {
		t.Errorf("a running run shows in the matrix with its live step output:\n%s", scr)
	}

	// The header follows the task record, not the title frozen on the run.
	if _, err := u.st.Patch(context.Background(), domain.Ref{Kind: "task", ID: "t-ui"}, map[string]any{"title": "Ship header v2", "status": "review", "priority": "p2"}); err != nil {
		t.Fatal(err)
	}
	u.wantHeader("Selected Run Zetaflow · Ship header · ◆ Ship header v2 [review p2] · running · Executing Build · manifest")
}

func TestPipelinesHeaderOmitsManifestBadgeWithoutManifest(t *testing.T) {
	u := newPipeUI(t)
	u.add("task", "t-ui", map[string]any{"title": "Ship header", "status": "todo", "priority": "p1", "level": 1})
	u.run("run-a", map[string]any{"taskId": "t-ui", "status": "passed", "summary": "Completed all 2 steps."})
	u.open()
	u.wantHeader("Selected Run Zetaflow · ◆ Ship header [todo p1] · passed · Completed all 2 steps.")
}

// A run made by the engine carries its manifest path, so the badge shows end to end.
func TestPipelinesHeaderShowsManifestForEngineRun(t *testing.T) {
	u := newPipeUI(t)
	u.add("task", "t-ui", map[string]any{"title": "Ship header", "status": "in_progress", "priority": "p0", "level": 1})
	run, err := pipeline.NewEngine(u.st, nil, nil).RunForTask(context.Background(), pipeFlowID, "t-ui")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run.StringProp("artifactsDir")) })
	u.open()
	u.wantHeader("Selected Run Zetaflow · Ship header · ◆ Ship header [in_progress p0] · passed · Completed all 2 steps. · manifest")
}

// --- empty task ---

func TestPipelinesHeaderSaysNoTaskForUnboundRun(t *testing.T) {
	u := newPipeUI(t)
	u.run("run-a", map[string]any{"taskId": "", "status": "passed", "summary": "Completed all 2 steps.", "manifestPath": "/runs/run-a/manifest.json"})
	u.open()
	u.wantHeader("Selected Run Zetaflow · no task · passed · Completed all 2 steps. · manifest")
	if scr := u.screen(); strings.Contains(scr, "()") {
		t.Errorf("an unbound run must never render an empty ():\n%s", scr)
	}
}

// --- error ---

func TestPipelinesHeaderShowsFailedRunAndSurvivesMissingTask(t *testing.T) {
	u := newPipeUI(t)
	u.add("task", "t-ui", map[string]any{"title": "Ship header", "status": "blocked", "priority": "p0", "level": 1})
	u.run("run-a", map[string]any{"taskId": "t-ui", "status": "failed", "summary": "Failed at Check: exit status 3"})
	u.run("run-b", map[string]any{"taskId": "task-gone", "taskTitle": "Ghost title", "status": "failed", "summary": "Failed at Build: boom"})
	u.run("run-c", map[string]any{"taskId": "task-lost", "status": "cancelled", "summary": "Cancelled during Build"})
	u.open()

	u.wantHeader("Selected Run Zetaflow · ◆ Ship header [blocked p0] · failed · Failed at Check: exit status 3")
	if row := u.line("Ship header  "); !strings.Contains(row, "failed") {
		t.Errorf("the matrix row of a failed run shows its state: %q", row)
	}

	u.press("j") // run-b: its task record is gone, the title kept on the run stands in
	got := u.header()
	if !strings.Contains(got, "Ghost title") || !strings.HasSuffix(got, " · failed · Failed at Build: boom") || strings.Contains(got, "()") || strings.Contains(got, "no task") {
		t.Errorf("a run whose task record is missing falls back to its taskTitle, got %q", got)
	}

	u.press("j") // run-c: no title either, the task ID stands in
	got = u.header()
	if !strings.Contains(got, "task-lost") || !strings.HasSuffix(got, " · cancelled · Cancelled during Build") || strings.Contains(got, "()") || strings.Contains(got, "(task-lost)") {
		t.Errorf("a run whose task record is missing falls back to its taskId, got %q", got)
	}
}

// --- keys: j/k, tab, esc ---

func TestPipelinesHeaderFollowsKeys(t *testing.T) {
	u := newPipeUI(t)
	u.add("task", "t-one", map[string]any{"title": "First task", "status": "todo", "priority": "p1", "level": 1})
	u.add("task", "t-two", map[string]any{"title": "Second task", "status": "review", "priority": "p3", "level": 1})
	u.run("run-a", map[string]any{"taskId": "t-one", "status": "passed", "summary": "Completed all 2 steps."})
	u.run("run-b", map[string]any{"taskId": "t-two", "status": "passed", "summary": "Completed all 2 steps.", "manifestPath": "/runs/run-b/manifest.json"})
	u.open()

	const first = "Selected Run Zetaflow · ◆ First task [todo p1] · passed · Completed all 2 steps."
	const second = "Selected Run Zetaflow · ◆ Second task [review p3] · passed · Completed all 2 steps. · manifest"
	u.wantHeader(first)
	u.press("j")
	u.wantHeader(second)
	u.press("k")
	u.wantHeader(first)
	u.press("j")
	pipe, run := u.a.pipelineChoice("pipeline"), u.a.pipelineChoice("run")

	// tab moves focus to the steps rail and back; the run stays selected.
	u.press("tab")
	if scr := u.screen(); !strings.Contains(scr, "STEPS · FOCUSED") || strings.Contains(scr, pipeHeader) {
		t.Errorf("tab must focus the steps rail:\n%s", scr)
	}
	u.press("tab")
	u.wantHeader(second)

	// esc unwinds every overlay opened over the page (first esc leaves the overlay's insert
	// mode, the second closes it) and leaves the page as it was.
	for _, opener := range [][]string{{"g", "j"}, {";"}, {":"}} {
		u.press(opener...)
		u.screen()
		if u.a.ui.overlay == overlayNone {
			t.Fatalf("%v opened no overlay", opener)
		}
		u.press("esc", "esc")
		u.screen()
		if u.a.ui.overlay != overlayNone || u.a.ui.page != pagePipelines {
			t.Errorf("%v esc esc left overlay %q on page %q", opener, u.a.ui.overlay, u.a.ui.page)
		}
		if gotPipe, gotRun := u.a.pipelineChoice("pipeline"), u.a.pipelineChoice("run"); gotPipe != pipe || gotRun != run {
			t.Errorf("%v esc esc moved the selection: pipeline %s→%s, run %s→%s", opener, pipe, gotPipe, run, gotRun)
		}
		u.wantHeader(second)
	}

	// esc with nothing open is harmless.
	u.press("esc")
	u.wantHeader(second)
}
