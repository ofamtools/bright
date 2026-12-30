package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Contract for run-39cd14b6 (docs/spec-manifest-task-handoff.md, AC-1..AC-12). Locked in
// step 2: do not edit.
//
// Every test drives the engine through RunForTask on a headless engine (no multiplexer) and
// checks what a downstream stage can observe: manifest.json on disk, the prompt an agent
// stage is given, and the output of shell and record stages. An agent stage on a headless
// engine returns its whole prompt as the stage output, which the engine saves to the stage's
// output file, so the prompt is read from disk. Nothing here names a type or function that
// step 3 has to add.

// --- manifest as a downstream stage reads it ---

type contractManifest struct {
	RunID        string         `json:"runId"`
	PipelineID   string         `json:"pipelineId"`
	TaskID       string         `json:"taskId"`
	TaskTitle    string         `json:"taskTitle"`
	Task         *contractTask  `json:"task"`
	Cwd          string         `json:"cwd"`
	WorktreePath string         `json:"worktreePath"`
	Branch       string         `json:"branch"`
	ArtifactsDir string         `json:"artifactsDir"`
	ManifestPath string         `json:"manifestPath"`
	UpdatedAt    string         `json:"updatedAt"`
	Steps        []contractStep `json:"steps"`
	AllArtifacts []string       `json:"allArtifacts"`

	raw map[string]any
}

type contractStep struct {
	Index      int      `json:"index"`
	StepID     string   `json:"stepId"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Summary    string   `json:"summary"`
	OutputPath string   `json:"outputPath"`
	Artifacts  []string `json:"artifacts"`
}

type contractTask struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Status       string            `json:"status"`
	Priority     string            `json:"priority"`
	Level        int               `json:"level"`
	Order        int               `json:"order"`
	ParentID     string            `json:"parentId"`
	ParentTitle  string            `json:"parentTitle"`
	Harness      string            `json:"harness"`
	Cwd          string            `json:"cwd"`
	Notes        string            `json:"notes"`
	Tags         []string          `json:"tags"`
	Starred      bool              `json:"starred"`
	CreatedAt    string            `json:"createdAt"`
	UpdatedAt    string            `json:"updatedAt"`
	Props        map[string]any    `json:"props"`
	Subtasks     []contractSubtask `json:"subtasks"`
	SubtaskTotal int               `json:"subtaskTotal"`
	SubtaskDone  int               `json:"subtaskDone"`
	Related      []contractRelated `json:"related"`
}

type contractSubtask struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Status   string         `json:"status"`
	Priority string         `json:"priority"`
	Level    int            `json:"level"`
	Order    int            `json:"order"`
	ParentID string         `json:"parentId"`
	Notes    string         `json:"notes"`
	Tags     []string       `json:"tags"`
	Props    map[string]any `json:"props"`
}

type contractRelated struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Edge      string `json:"edge"`
	Direction string `json:"direction"`
	Status    string `json:"status"`
	Path      string `json:"path"`
	URL       string `json:"url"`
}

func decodeManifest(t *testing.T, raw []byte) contractManifest {
	t.Helper()
	var m contractManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest.json is not valid JSON: %v\n%s", err, raw)
	}
	if err := json.Unmarshal(raw, &m.raw); err != nil {
		t.Fatalf("manifest.json is not a JSON object: %v", err)
	}
	return m
}

// --- harness ---

type contractInvoker func(action string, args map[string]any) (any, error)

type contractRig struct {
	t   *testing.T
	ctx context.Context
	st  *store.Store
	eng *Engine
	// invoke runs the record steps of a test; nil means every record step is a no-op.
	invoke contractInvoker
}

// newRig opens a file-backed store in a temp dir, so each run's artifacts land under that
// dir (<dbDir>/runs/<runId>) and are removed with the test.
func newRig(t *testing.T) *contractRig {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	r := &contractRig{t: t, ctx: ctx, st: st}
	r.eng = NewEngine(st, nil, func(_ context.Context, action string, args map[string]any) (any, error) {
		if r.invoke == nil {
			return "ok", nil
		}
		return r.invoke(action, args)
	})
	return r
}

func (r *contractRig) add(kind, id string, props map[string]any) domain.Record {
	r.t.Helper()
	rec, err := r.st.Create(r.ctx, kind, id, props)
	if err != nil {
		r.t.Fatalf("create %s:%s: %v", kind, id, err)
	}
	return rec
}

func (r *contractRig) patch(kind, id string, props map[string]any) {
	r.t.Helper()
	if _, err := r.st.Patch(r.ctx, domain.Ref{Kind: kind, ID: id}, props); err != nil {
		r.t.Fatalf("patch %s:%s: %v", kind, id, err)
	}
}

func (r *contractRig) pipeline(id string, steps ...map[string]any) {
	r.t.Helper()
	r.add("pipeline", id, map[string]any{"title": "Contract Flow", "steps": steps})
}

// run executes the pipeline to its end and returns the final run record.
func (r *contractRig) run(pipelineID, taskID string) domain.Record {
	r.t.Helper()
	rec, err := r.eng.RunForTask(r.ctx, pipelineID, taskID)
	if err != nil {
		r.t.Fatalf("RunForTask(%s, %q): %v", pipelineID, taskID, err)
	}
	return rec
}

// onlyRun returns the single run of the test's store (record steps use it to reach the run
// they are part of).
func (r *contractRig) onlyRun() domain.Record {
	r.t.Helper()
	runs, err := r.st.List(r.ctx, domain.Query{Kind: "run"})
	if err != nil || len(runs) != 1 {
		r.t.Fatalf("expected exactly one run, got %d (%v)", len(runs), err)
	}
	return runs[0]
}

func (r *contractRig) manifestPath(run domain.Record) string {
	r.t.Helper()
	dir := run.StringProp("artifactsDir")
	if dir == "" {
		r.t.Fatalf("run %s has no artifactsDir", run.ID)
	}
	return filepath.Join(dir, "manifest.json")
}

func (r *contractRig) manifest(run domain.Record) contractManifest {
	r.t.Helper()
	raw, err := os.ReadFile(r.manifestPath(run))
	if err != nil {
		r.t.Fatalf("read manifest.json: %v", err)
	}
	return decodeManifest(r.t, raw)
}

const headlessAgentPrefix = "agent step queued (headless): "

// prompt returns the full prompt agent stage idx (0-based) was given, read from the stage's
// output file named in the manifest.
func (r *contractRig) prompt(m contractManifest, idx int) string {
	r.t.Helper()
	if idx >= len(m.Steps) || m.Steps[idx].OutputPath == "" {
		r.t.Fatalf("manifest has no outputPath for stage %d: %+v", idx+1, m.Steps)
	}
	raw, err := os.ReadFile(m.Steps[idx].OutputPath)
	if err != nil {
		r.t.Fatalf("read stage %d output: %v", idx+1, err)
	}
	_, prompt, ok := strings.Cut(string(raw), headlessAgentPrefix)
	if !ok {
		r.t.Fatalf("stage %d output holds no headless agent prompt:\n%s", idx+1, raw)
	}
	return prompt
}

const handoffHeader = "Prior Stage Handoff & Disk Artifacts:"

// handoff returns the handoff block of agent stage idx: the header and its bullets, without
// the stage identity footer that follows it.
func (r *contractRig) handoff(m contractManifest, idx int) string {
	r.t.Helper()
	prompt := r.prompt(m, idx)
	if n := strings.Count(prompt, handoffHeader); n != 1 {
		r.t.Fatalf("stage %d prompt must hold exactly one %q block, got %d:\n%s", idx+1, handoffHeader, n, prompt)
	}
	_, block, _ := strings.Cut(prompt, handoffHeader)
	block, _, hasFooter := strings.Cut(block, "\n\nStage identity env vars are set:")
	if !hasFooter {
		r.t.Fatalf("stage %d prompt lost the stage identity footer after the handoff block:\n%s", idx+1, prompt)
	}
	return handoffHeader + block
}

func wantLines(t *testing.T, what, got string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains("\n"+got+"\n", "\n"+l+"\n") {
			t.Errorf("%s is missing the line %q\n--- got ---\n%s", what, l, got)
		}
	}
}

// wantOrder checks that the fragments all occur in got, in the given order.
func wantOrder(t *testing.T, what, got string, fragments ...string) {
	t.Helper()
	at := 0
	for _, f := range fragments {
		i := strings.Index(got[at:], f)
		if i < 0 {
			t.Errorf("%s: %q is missing or out of order\n--- got ---\n%s", what, f, got)
			return
		}
		at += i + len(f)
	}
}

func noTempManifests(t *testing.T, dir string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dir, "manifest-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("leftover temp manifest files in %s: %v", dir, left)
	}
}

func agentStep(id, name, prompt string) map[string]any {
	return map[string]any{"id": id, "name": name, "kind": "agent", "prompt": prompt}
}

func shellStep(id, name, command string) map[string]any {
	return map[string]any{"id": id, "name": name, "kind": "shell", "command": command}
}

func recordStep(id, name, action string, args map[string]any) map[string]any {
	return map[string]any{"id": id, "name": name, "kind": "record", "action": action, "args": args}
}

// --- fixture: one task with every kind of detail a stage needs ---

const (
	richTaskID   = "t-root"
	richParentID = "t-parent"
)

type richTask struct {
	cwd string
}

// seedRichTask creates a level-2 task with a parent, notes, tags, an ad-hoc property, a
// two-level subtask tree (created out of order) and three directly related records.
func (r *contractRig) seedRichTask() richTask {
	r.t.Helper()
	cwd := r.t.TempDir()
	r.add("task", richParentID, map[string]any{"title": "Parent epic", "status": "in_progress", "level": 1})
	root := r.add("task", richTaskID, map[string]any{
		"title": "Ship handoff", "status": "in_progress", "priority": "p0", "level": 2, "order": 3,
		"parentId": richParentID, "harness": "codex", "cwd": cwd, "notes": "Root notes line",
		"tags": []string{"urgent", "backend"}, "starred": true, "owner": "alice",
	})
	r.add("task", "sub-c", map[string]any{"title": "Slice C", "status": "done", "level": 3, "order": 3, "parentId": richTaskID})
	r.add("task", "sub-a1", map[string]any{"title": "Slice A1", "status": "in_progress", "level": 4, "order": 1, "parentId": "sub-a"})
	r.add("task", "sub-b", map[string]any{"title": "Slice B", "status": "todo", "level": 3, "order": 2, "parentId": richTaskID})
	r.add("task", "sub-a", map[string]any{
		"title": "Slice A", "status": "done", "priority": "p1", "level": 3, "order": 1, "parentId": richTaskID,
		"notes": "A first line\nA second line", "tags": []string{"api"}, "owner": "bob",
	})
	_ = r.st.SaveChecklistItemOrder(r.ctx, domain.DefaultTasksChecklistID, []string{richParentID, richTaskID, "sub-a", "sub-a1", "sub-b", "sub-c"})
	// IDs chosen to sort ahead of the stage-output documents the engine registers itself.
	r.add("document", "a-design", map[string]any{"title": "Design doc", "path": "/docs/design.md", "status": "captured", "taskId": richTaskID})
	r.add("link", "link-api", map[string]any{"title": "API reference", "url": "https://example.test/api", "status": "saved"})
	if _, err := r.st.Relate(r.ctx, root.Ref(), "references", domain.Ref{Kind: "link", ID: "link-api"}, nil); err != nil {
		r.t.Fatalf("relate link: %v", err)
	}
	r.add("pr", "pr-7", map[string]any{"title": "Handoff PR", "url": "https://example.test/pr/7", "status": "open", "taskId": richTaskID})
	return richTask{cwd: cwd}
}

// --- AC-1 ---

func TestManifestCarriesFullTaskInfo(t *testing.T) {
	r := newRig(t)
	fx := r.seedRichTask()
	r.pipeline("p-info", shellStep("s1", "Build", "echo ok"))
	run := r.run("p-info", richTaskID)
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed", got)
	}
	m := r.manifest(run)

	// Keys a stage could already rely on stay as they were.
	if m.RunID != run.ID || m.PipelineID != "p-info" || m.TaskID != richTaskID || m.TaskTitle != "Ship handoff" {
		t.Errorf("top-level identity = run %q pipeline %q task %q title %q", m.RunID, m.PipelineID, m.TaskID, m.TaskTitle)
	}
	if m.ArtifactsDir != run.StringProp("artifactsDir") || m.Cwd != fx.cwd || len(m.Steps) != 1 {
		t.Errorf("artifactsDir %q cwd %q steps %d", m.ArtifactsDir, m.Cwd, len(m.Steps))
	}
	if _, err := time.Parse(time.RFC3339, m.UpdatedAt); err != nil {
		t.Errorf("updatedAt %q is not RFC3339", m.UpdatedAt)
	}
	if want := r.manifestPath(run); m.ManifestPath != want {
		t.Errorf("manifestPath = %q, want %q", m.ManifestPath, want)
	}

	task := m.Task
	if task == nil {
		t.Fatalf("manifest.json has no task object: %v", m.raw)
	}
	got := fmt.Sprintf("%s|%s|%s|%s|%d|%d|%s|%s|%s|%s|%s|%v|%v",
		task.ID, task.Title, task.Status, task.Priority, task.Level, task.Order,
		task.ParentID, task.ParentTitle, task.Harness, task.Cwd, task.Notes, task.Tags, task.Starred)
	want := fmt.Sprintf("t-root|Ship handoff|in_progress|p0|2|3|t-parent|Parent epic|codex|%s|Root notes line|[backend urgent]|true", fx.cwd)
	if got != want {
		t.Errorf("task fields\n got %s\nwant %s", got, want)
	}
	for name, stamp := range map[string]string{"createdAt": task.CreatedAt, "updatedAt": task.UpdatedAt} {
		if _, err := time.Parse(time.RFC3339, stamp); err != nil {
			t.Errorf("task.%s %q is not RFC3339", name, stamp)
		}
	}
	// Complete transparency: every property of the record, declared or ad-hoc, is in props.
	stored, err := r.st.Get(r.ctx, domain.Ref{Kind: "task", ID: richTaskID})
	if err != nil {
		t.Fatal(err)
	}
	for key := range stored.Props {
		if _, ok := task.Props[key]; !ok {
			t.Errorf("task.props omits %q", key)
		}
	}
	if task.Props["owner"] != "alice" {
		t.Errorf("task.props.owner = %v, want alice", task.Props["owner"])
	}
}

// --- AC-2 ---

func TestManifestCarriesSubtaskTreeInOrder(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	r.pipeline("p-subs", shellStep("s1", "Build", "echo ok"))
	m := r.manifest(r.run("p-subs", richTaskID))
	if m.Task == nil {
		t.Fatalf("manifest.json has no task object")
	}

	var rows []string
	for _, s := range m.Task.Subtasks {
		rows = append(rows, fmt.Sprintf("%s|%s|%s|%s|%d|%s", s.ID, s.Title, s.Status, s.Priority, s.Level, s.ParentID))
	}
	want := []string{
		"sub-a|Slice A|done|p1|3|t-root",
		"sub-a1|Slice A1|in_progress||4|sub-a",
		"sub-b|Slice B|todo||3|t-root",
		"sub-c|Slice C|done||3|t-root",
	}
	if strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Fatalf("subtasks (depth-first, by order)\n got %v\nwant %v", rows, want)
	}
	if m.Task.SubtaskTotal != 4 || m.Task.SubtaskDone != 2 {
		t.Errorf("subtask counts = %d/%d done, want 2/4", m.Task.SubtaskDone, m.Task.SubtaskTotal)
	}
	a := m.Task.Subtasks[0]
	if a.Notes != "A first line\nA second line" || strings.Join(a.Tags, ",") != "api" || a.Order != 1 {
		t.Errorf("sub-a details: notes %q tags %v order %d", a.Notes, a.Tags, a.Order)
	}
	if a.Props["owner"] != "bob" || a.Props["title"] != "Slice A" {
		t.Errorf("sub-a props must carry every property, got %v", a.Props)
	}
}

// --- AC-3 ---

func TestManifestCarriesRelatedContext(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	// Two stages, so the engine's own stage-output documents are in the task's context too.
	r.pipeline("p-rel", shellStep("s1", "Build", "echo ok"), shellStep("s2", "Check", "echo ok"))
	m := r.manifest(r.run("p-rel", richTaskID))
	if m.Task == nil {
		t.Fatalf("manifest.json has no task object")
	}
	rel := m.Task.Related

	find := func(kind, id string) contractRelated {
		t.Helper()
		for _, e := range rel {
			if e.Kind == kind && e.ID == id {
				return e
			}
		}
		t.Fatalf("task.related has no %s:%s in %+v", kind, id, rel)
		return contractRelated{}
	}
	if got, want := find("document", "a-design"), (contractRelated{Kind: "document", ID: "a-design", Title: "Design doc", Edge: "taskId", Direction: "in", Status: "captured", Path: "/docs/design.md"}); got != want {
		t.Errorf("document entry\n got %+v\nwant %+v", got, want)
	}
	if got, want := find("link", "link-api"), (contractRelated{Kind: "link", ID: "link-api", Title: "API reference", Edge: "references", Direction: "out", Status: "saved", URL: "https://example.test/api"}); got != want {
		t.Errorf("link entry\n got %+v\nwant %+v", got, want)
	}
	if got, want := find("pr", "pr-7"), (contractRelated{Kind: "pr", ID: "pr-7", Title: "Handoff PR", Edge: "taskId", Direction: "in", Status: "open", URL: "https://example.test/pr/7"}); got != want {
		t.Errorf("pr entry\n got %+v\nwant %+v", got, want)
	}
	if got := find("task", richParentID); got.Direction != "out" || got.Title != "Parent epic" {
		t.Errorf("parent task entry = %+v", got)
	}

	seen := map[contractRelated]bool{}
	key := func(e contractRelated) string {
		return strings.Join([]string{e.Kind, e.ID, e.Edge, e.Direction}, "\x00")
	}
	for _, e := range rel {
		if e.Kind == "run" {
			t.Errorf("task.related must leave out run records, got %+v", e)
		}
		if e.Kind == "task" && strings.HasPrefix(e.ID, "sub-") {
			t.Errorf("task.related must leave out subtasks (already in task.subtasks), got %+v", e)
		}
		if e.Direction != "in" && e.Direction != "out" {
			t.Errorf("direction must be in or out, got %+v", e)
		}
		k := contractRelated{Kind: e.Kind, ID: e.ID, Edge: e.Edge, Direction: e.Direction}
		if seen[k] {
			t.Errorf("task.related repeats %+v", k)
		}
		seen[k] = true
	}
	if !sort.SliceIsSorted(rel, func(i, j int) bool { return key(rel[i]) < key(rel[j]) }) {
		t.Errorf("task.related must be sorted by (kind, id, edge, direction), got %+v", rel)
	}
}

// --- AC-4 ---

func TestAgentHandoffBlockCarriesTaskDetails(t *testing.T) {
	r := newRig(t)
	fx := r.seedRichTask()
	r.pipeline("p-prompt", agentStep("s1", "Plan", "Plan the work."), agentStep("s2", "Build", "Build the work."))
	run := r.run("p-prompt", richTaskID)
	m := r.manifest(run)

	taskLines := strings.Join([]string{
		handoffHeader,
		"- Task: Ship handoff (t-root) [status: in_progress · priority: p0]",
		"- Parent task: Parent epic (t-parent)",
		"- Task cwd: " + fx.cwd,
		"- Task harness: codex",
		"- Task tags: backend, urgent",
		"- Task notes: Root notes line",
		"- Subtasks (2/4 done):",
		"  - [x] (sub-a) Slice A [p1] — A first line",
		"    - [~] (sub-a1) Slice A1",
		"  - [ ] (sub-b) Slice B",
		"  - [x] (sub-c) Slice C",
		"- Task context (",
	}, "\n")

	for idx, name := range []string{"stage 1", "stage 2"} {
		prompt := r.prompt(m, idx)
		block := r.handoff(m, idx)
		if !strings.HasPrefix(block, taskLines) {
			t.Errorf("%s handoff must open with the task details\n--- want prefix ---\n%s\n--- got ---\n%s", name, taskLines, block)
		}
		wantLines(t, name+" handoff", block,
			"  - [document] Design doc (a-design) via taskId · /docs/design.md",
			"  - [link] API reference (link-api) via references · https://example.test/api",
			"  - [pr] Handoff PR (pr-7) via taskId · https://example.test/pr/7",
			"- Run manifest: "+r.manifestPath(run),
			"- Save new artifacts in: "+run.StringProp("artifactsDir"),
		)
		wantOrder(t, name+" handoff", block, "- Task: ", "- Subtasks (", "- Task context (", "- Run manifest: ", "- Save new artifacts in: ")
		if strings.Contains(block, "A second line") {
			t.Errorf("%s handoff must show only the first line of a subtask's notes:\n%s", name, block)
		}
		// The subtask checklist is given once: the handoff block replaces the old task tree block.
		if n := strings.Count(prompt, "(sub-a) Slice A"); n != 1 {
			t.Errorf("%s prompt lists subtask sub-a %d times, want once:\n%s", name, n, prompt)
		}
		if strings.Contains(prompt, "Task [t-root]") {
			t.Errorf("%s prompt still carries the separate task tree block:\n%s", name, prompt)
		}
	}

	// The step's own prompt leads; stage 1 keeps the worktree policy ahead of the handoff.
	wantOrder(t, "stage 1 prompt", r.prompt(m, 0), "Plan the work.", "Git Worktree Policy:", handoffHeader, "Stage identity env vars are set:", "bright pipeline complete_step")
	wantOrder(t, "stage 2 prompt", r.prompt(m, 1), "Build the work.", handoffHeader, "Stage identity env vars are set:")
	if strings.Contains(r.handoff(m, 0), "- Prior stage") {
		t.Errorf("stage 1 has no prior stage to report:\n%s", r.handoff(m, 0))
	}
}

func TestAgentHandoffBlockCapsNotesAndContext(t *testing.T) {
	r := newRig(t)
	r.add("task", "t-big", map[string]any{"title": "Big task", "status": "todo", "notes": strings.Repeat("n", 700)})
	for i := 0; i < 11; i++ {
		id := fmt.Sprintf("link-%02d", i)
		r.add("link", id, map[string]any{"title": "Ref " + id, "url": "https://example.test/" + id})
		if _, err := r.st.Relate(r.ctx, domain.Ref{Kind: "task", ID: "t-big"}, "references", domain.Ref{Kind: "link", ID: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	r.pipeline("p-caps", agentStep("s1", "Plan", "Plan."))
	m := r.manifest(r.run("p-caps", "t-big"))
	block := r.handoff(m, 0)

	wantLines(t, "handoff", block, "- Task: Big task (t-big) [status: todo]")
	var notes string
	for _, l := range strings.Split(block, "\n") {
		if rest, ok := strings.CutPrefix(l, "- Task notes: "); ok {
			notes = rest
		}
	}
	if n := utf8.RuneCountInString(notes); !strings.HasSuffix(notes, "…") || n < 590 || n > 601 || strings.Trim(notes, "n…") != "" {
		t.Errorf("task notes must be cut at 600 runes and end in …, got %d runes: %q", n, notes)
	}

	head := regexp.MustCompile(`(?m)^- Task context \((\d+)\):$`).FindStringSubmatch(block)
	if head == nil {
		t.Fatalf("handoff has no task context header:\n%s", block)
	}
	total, _ := strconv.Atoi(head[1])
	if total != 11 {
		t.Fatalf("task context total = %d, want the 11 related links", total)
	}
	if n := len(regexp.MustCompile(`(?m)^  - \[link\] Ref link-\d\d \(link-\d\d\) via references · https://example\.test/link-\d\d$`).FindAllString(block, -1)); n != 8 {
		t.Errorf("handoff lists %d context items, want the first 8:\n%s", n, block)
	}
	wantLines(t, "handoff", block, "  - [link] Ref link-00 (link-00) via references · https://example.test/link-00", "  - … +3 more in manifest.json")
	if strings.Contains(block, "link-08") {
		t.Errorf("handoff must stop after 8 context items:\n%s", block)
	}
	// manifest.json keeps what the prompt shortens.
	if m.Task == nil {
		t.Fatalf("manifest.json has no task object")
	}
	links := 0
	for _, e := range m.Task.Related {
		if e.Kind == "link" {
			links++
		}
	}
	if links != 11 || utf8.RuneCountInString(m.Task.Notes) != 700 {
		t.Errorf("manifest.json must keep all 11 links and the full 700-rune notes, got %d links and %d runes", links, utf8.RuneCountInString(m.Task.Notes))
	}
}

// --- AC-5 ---

func TestHandoffReportsPriorStageOutputsAndArtifacts(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	wt := t.TempDir()
	r.invoke = func(action string, _ map[string]any) (any, error) {
		r.patch("run", r.onlyRun().ID, map[string]any{"worktreePath": wt, "branch": "feat/handoff"})
		return "WORKTREE_READY", nil
	}
	r.pipeline("p-prior",
		shellStep("s1", "Build", "echo STAGE_ONE_TOKEN"),
		recordStep("s2", "Register worktree", "test.worktree", nil),
		agentStep("s3", "Review", "Review the work."),
	)
	run := r.run("p-prior", richTaskID)
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed", got)
	}
	m := r.manifest(run)

	one, two := m.Steps[0], m.Steps[1]
	if one.Status != "passed" || one.Summary != "STAGE_ONE_TOKEN" {
		t.Errorf("steps[0] = status %q summary %q, want passed with its output as summary", one.Status, one.Summary)
	}
	for i, s := range m.Steps {
		if _, err := os.Stat(s.OutputPath); err != nil {
			t.Errorf("steps[%d].outputPath %q is not a file on disk: %v", i, s.OutputPath, err)
		}
		if s.Status != "passed" || strings.TrimSpace(s.Summary) == "" {
			t.Errorf("steps[%d] = status %q summary %q, want passed with a summary", i, s.Status, s.Summary)
		}
	}
	if !strings.Contains(two.Summary, "WORKTREE_READY") {
		t.Errorf("steps[1].summary = %q, want the record step's result", two.Summary)
	}

	block := r.handoff(m, 2)
	wantLines(t, "stage 3 handoff", block,
		"- Active worktree: "+wt+" (branch: feat/handoff)",
		"- Prior stage 1 (Build) [passed]: "+one.OutputPath+" — STAGE_ONE_TOKEN",
		"- Artifact: "+one.OutputPath,
		"- Artifact: "+two.OutputPath,
	)
	wantOrder(t, "stage 3 handoff", block,
		"- Task: Ship handoff (t-root)",
		"- Active worktree: ",
		"- Run manifest: ",
		"- Save new artifacts in: ",
		"- Prior stage 1 (Build) [passed]: ",
		"- Prior stage 2 (Register worktree) [passed]: "+two.OutputPath+" — ",
		"WORKTREE_READY",
		"- Artifact: ",
	)
	if strings.Contains(block, "- Prior stage 3") {
		t.Errorf("a stage must not list itself as a prior stage:\n%s", block)
	}
}

// --- AC-6 ---

func TestStageBoundaryRefreshesTaskDetails(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	var atStageTwo []byte
	r.invoke = func(action string, args map[string]any) (any, error) {
		switch action {
		case "test.mutate":
			r.patch("task", richTaskID, map[string]any{"notes": "Refreshed after stage one", "status": "review"})
			r.patch("task", "sub-b", map[string]any{"status": "done"})
		case "test.snapshot":
			raw, err := os.ReadFile(args["manifest"].(string))
			if err != nil {
				return nil, err
			}
			atStageTwo = raw
		}
		return "ok", nil
	}
	r.pipeline("p-live",
		recordStep("s1", "Mutate", "test.mutate", nil),
		recordStep("s2", "Snapshot", "test.snapshot", map[string]any{"manifest": "{{manifestPath}}"}),
		agentStep("s3", "Verify", "Verify the work."),
	)
	run := r.run("p-live", richTaskID)
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed (%s)", got, run.StringProp("summary"))
	}

	// What stage 2 found on disk while it was running.
	snap := decodeManifest(t, atStageTwo)
	var statuses []string
	for _, s := range snap.Steps {
		statuses = append(statuses, s.Status)
	}
	if got := strings.Join(statuses, ","); got != "passed,running,pending" {
		t.Errorf("step statuses on disk during stage 2 = %s, want passed,running,pending", got)
	}
	if snap.Task == nil {
		t.Fatalf("manifest.json during stage 2 has no task object")
	}
	if snap.Task.Notes != "Refreshed after stage one" || snap.Task.Status != "review" || snap.Task.SubtaskDone != 3 || snap.Task.SubtaskTotal != 4 {
		t.Errorf("task on disk during stage 2: notes %q status %q subtasks %d/%d", snap.Task.Notes, snap.Task.Status, snap.Task.SubtaskDone, snap.Task.SubtaskTotal)
	}

	m := r.manifest(run)
	wantLines(t, "stage 3 handoff", r.handoff(m, 2),
		"- Task: Ship handoff (t-root) [status: review · priority: p0]",
		"- Task notes: Refreshed after stage one",
		"- Subtasks (3/4 done):",
		"  - [x] (sub-b) Slice B",
	)
	if m.Task == nil || m.Task.Status != "review" || m.Task.SubtaskDone != 3 {
		t.Errorf("final manifest.json task = %+v", m.Task)
	}
}

// --- AC-7 ---

func TestTaskAttachedMidRunReachesLaterStages(t *testing.T) {
	r := newRig(t)
	r.add("task", "t-late", map[string]any{"title": "Late task", "status": "todo", "notes": "Attached mid-run"})
	var atStageTwo []byte
	r.invoke = func(action string, args map[string]any) (any, error) {
		switch action {
		case "test.attach":
			r.patch("run", r.onlyRun().ID, map[string]any{"taskId": "t-late"})
		case "test.snapshot":
			raw, err := os.ReadFile(args["manifest"].(string))
			if err != nil {
				return nil, err
			}
			atStageTwo = raw
		}
		return "ok", nil
	}
	r.pipeline("p-attach",
		recordStep("s1", "Attach", "test.attach", nil),
		recordStep("s2", "Snapshot", "test.snapshot", map[string]any{"manifest": "{{manifestPath}}"}),
		agentStep("s3", "Verify", "Verify the work."),
	)
	run := r.run("p-attach", "")
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed (%s)", got, run.StringProp("summary"))
	}

	for name, m := range map[string]contractManifest{"during stage 2": decodeManifest(t, atStageTwo), "final": r.manifest(run)} {
		if m.TaskID != "t-late" || m.TaskTitle != "Late task" {
			t.Errorf("manifest.json %s: taskId %q taskTitle %q, want the attached task", name, m.TaskID, m.TaskTitle)
		}
		if m.Task == nil || m.Task.ID != "t-late" || m.Task.Notes != "Attached mid-run" {
			t.Errorf("manifest.json %s: task = %+v, want the attached task's details", name, m.Task)
		}
	}
	wantLines(t, "stage 3 handoff", r.handoff(r.manifest(run), 2),
		"- Task: Late task (t-late) [status: todo]",
		"- Task notes: Attached mid-run",
	)
}

// --- AC-8 ---

func TestRunWithoutTaskStaysClean(t *testing.T) {
	r := newRig(t)
	r.pipeline("p-none", agentStep("s1", "Plan", "Plan."), shellStep("s2", "Build", "echo ok"))
	run := r.run("p-none", "")
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed", got)
	}
	m := r.manifest(run)
	if _, has := m.raw["task"]; has {
		t.Errorf("manifest.json must omit task when none is bound, got %v", m.raw["task"])
	}
	if m.TaskID != "" || m.ManifestPath != r.manifestPath(run) || m.ArtifactsDir == "" || len(m.Steps) != 2 {
		t.Errorf("manifest.json for an unbound run: taskId %q manifestPath %q artifactsDir %q steps %d", m.TaskID, m.ManifestPath, m.ArtifactsDir, len(m.Steps))
	}
	block := r.handoff(m, 0)
	if !strings.HasPrefix(block, handoffHeader+"\n- Task: (none bound)\n") {
		t.Errorf("handoff of an unbound run must open with \"- Task: (none bound)\":\n%s", block)
	}
}

func TestRunForMissingTaskStaysClean(t *testing.T) {
	r := newRig(t)
	r.pipeline("p-ghost", agentStep("s1", "Plan", "Plan."), shellStep("s2", "Build", "echo ok"))
	run := r.run("p-ghost", "task-ghost")
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed", got)
	}
	m := r.manifest(run)
	if _, has := m.raw["task"]; has {
		t.Errorf("manifest.json must omit task when the record is missing, got %v", m.raw["task"])
	}
	if m.TaskID != "task-ghost" {
		t.Errorf("manifest.json taskId = %q, want task-ghost", m.TaskID)
	}
	block := r.handoff(m, 0)
	if !strings.HasPrefix(block, handoffHeader+"\n- Task: (task-ghost) (task record unavailable in store)\n") {
		t.Errorf("handoff must say the task record is unavailable:\n%s", block)
	}
}

// --- AC-9 ---

const tokenTemplate = "S=[{{taskStatus}}] P=[{{taskPriority}}] N=[{{taskNotes}}] C=[{{taskCwd}}] T=[{{taskTags}}] PI=[{{taskParentId}}] PT=[{{taskParentTitle}}]"

var tokenArgs = map[string]any{
	"status": "{{taskStatus}}", "priority": "{{taskPriority}}", "notes": "{{taskNotes}}", "cwd": "{{taskCwd}}",
	"tags": "{{taskTags}}", "parentId": "{{taskParentId}}", "parentTitle": "{{taskParentTitle}}",
}

// tokenRun runs a shell, a record and an agent stage that all use the task tokens and
// returns what each stage saw.
func tokenRun(t *testing.T, r *contractRig, taskID string) (shell string, record map[string]any, agent string) {
	t.Helper()
	r.invoke = func(_ string, args map[string]any) (any, error) {
		record = args
		return "ok", nil
	}
	r.pipeline("p-tokens",
		shellStep("s1", "Echo", "printf '%s\\n' '"+tokenTemplate+"'"),
		recordStep("s2", "Record", "test.tokens", tokenArgs),
		agentStep("s3", "Agent", "Agent sees "+tokenTemplate),
	)
	run := r.run("p-tokens", taskID)
	if got := run.StringProp("status"); got != "passed" {
		t.Fatalf("run status = %q, want passed (%s)", got, run.StringProp("summary"))
	}
	logs := ParseStepLogs(run)
	agent, _, _ = strings.Cut(r.prompt(r.manifest(run), 2), "\n")
	return logs[0].Output, record, agent
}

func TestTaskTemplateTokensExpandWhenBound(t *testing.T) {
	r := newRig(t)
	fx := r.seedRichTask()
	shell, record, agent := tokenRun(t, r, richTaskID)

	// Tags are comma-joined; a space after the comma is allowed.
	tags := regexp.MustCompile(`T=\[backend, ?urgent\]`)
	want := "S=[in_progress] P=[p0] N=[Root notes line] C=[" + fx.cwd + "] T=[backend,urgent] PI=[t-parent] PT=[Parent epic]"
	for name, got := range map[string]string{"shell output": shell, "agent prompt": strings.TrimPrefix(agent, "Agent sees ")} {
		if tags.ReplaceAllString(got, "T=[backend,urgent]") != want {
			t.Errorf("%s\n got %s\nwant %s", name, got, want)
		}
	}
	got := fmt.Sprintf("%v|%v|%v|%v|%v|%v", record["status"], record["priority"], record["notes"], record["cwd"], record["parentId"], record["parentTitle"])
	if wantRec := "in_progress|p0|Root notes line|" + fx.cwd + "|t-parent|Parent epic"; got != wantRec {
		t.Errorf("record args\n got %s\nwant %s", got, wantRec)
	}
	if tg, _ := record["tags"].(string); strings.ReplaceAll(tg, " ", "") != "backend,urgent" {
		t.Errorf("record args tags = %q, want backend,urgent", tg)
	}
}

func TestTaskTemplateTokensExpandToEmptyWhenUnbound(t *testing.T) {
	r := newRig(t)
	shell, record, agent := tokenRun(t, r, "")

	const want = "S=[] P=[] N=[] C=[] T=[] PI=[] PT=[]"
	if shell != want {
		t.Errorf("shell output\n got %s\nwant %s", shell, want)
	}
	if agent != "Agent sees "+want {
		t.Errorf("agent prompt\n got %s\nwant Agent sees %s", agent, want)
	}
	for key := range tokenArgs {
		if v, ok := record[key].(string); !ok || v != "" {
			t.Errorf("record arg %s = %#v, want an empty string", key, record[key])
		}
	}
}

// --- AC-10 ---

func TestManifestRecordsFailedStage(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	r.pipeline("p-fail",
		shellStep("s1", "Build", "echo ok"),
		shellStep("s2", "Check", "echo BOOM_TOKEN; exit 3"),
		shellStep("s3", "Never", "echo unreachable"),
	)
	run := r.run("p-fail", richTaskID)
	if got := run.StringProp("status"); got != "failed" {
		t.Fatalf("run status = %q, want failed", got)
	}
	m := r.manifest(run)
	var statuses []string
	for _, s := range m.Steps {
		statuses = append(statuses, s.Status)
	}
	if got := strings.Join(statuses, ","); got != "passed,failed,pending" {
		t.Errorf("step statuses = %s, want passed,failed,pending", got)
	}
	failed := m.Steps[1]
	if failed.Summary != "BOOM_TOKEN" {
		t.Errorf("failed step summary = %q, want its output", failed.Summary)
	}
	if _, err := os.Stat(failed.OutputPath); err != nil {
		t.Errorf("failed step outputPath %q is not on disk: %v", failed.OutputPath, err)
	}
	if m.Task == nil || m.Task.ID != richTaskID {
		t.Errorf("manifest.json of a failed run must still carry the task, got %+v", m.Task)
	}
	noTempManifests(t, m.ArtifactsDir)
}

func TestManifestRecordsCancelledStage(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	r.invoke = func(string, map[string]any) (any, error) {
		// Cancel from inside the running stage: deterministic, no timing.
		if !r.eng.Cancel(r.onlyRun().ID) {
			t.Errorf("Cancel found no in-flight run")
		}
		r.patch("task", richTaskID, map[string]any{"notes": "Edited before cancel"})
		return "CANCEL_REQUESTED", nil
	}
	r.pipeline("p-cancel",
		recordStep("s1", "Stop", "test.cancel", nil),
		shellStep("s2", "Never", "echo unreachable"),
	)
	run := r.run("p-cancel", richTaskID)
	if got := run.StringProp("status"); got != "cancelled" {
		t.Fatalf("run status = %q, want cancelled", got)
	}
	m := r.manifest(run)
	if m.Steps[0].Status != "cancelled" || m.Steps[1].Status != "pending" {
		t.Errorf("step statuses = %s,%s, want cancelled,pending", m.Steps[0].Status, m.Steps[1].Status)
	}
	if !strings.Contains(m.Steps[0].Summary, "CANCEL_REQUESTED") || m.Steps[0].OutputPath == "" {
		t.Errorf("cancelled step = summary %q outputPath %q", m.Steps[0].Summary, m.Steps[0].OutputPath)
	}
	if m.Task == nil || m.Task.Notes != "Edited before cancel" {
		t.Errorf("manifest.json of a cancelled run must carry the refreshed task, got %+v", m.Task)
	}
	noTempManifests(t, m.ArtifactsDir)
}

// A reader that polls manifest.json for the whole run must never see a partial file.
func TestManifestIsNeverObservedPartiallyWritten(t *testing.T) {
	r := newRig(t)
	r.seedRichTask()
	var (
		wg      sync.WaitGroup
		stop    = make(chan struct{})
		reads   int
		badRead string
	)
	r.invoke = func(_ string, args map[string]any) (any, error) {
		path := args["manifest"].(string)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				raw, err := os.ReadFile(path)
				reads++
				var probe map[string]any
				if err != nil {
					badRead = err.Error()
				} else if jerr := json.Unmarshal(raw, &probe); jerr != nil {
					badRead = fmt.Sprintf("%v in %q", jerr, raw)
				}
				if badRead != "" {
					return
				}
			}
		}()
		return "watching", nil
	}
	steps := []map[string]any{recordStep("s0", "Watch", "test.watch", map[string]any{"manifest": "{{manifestPath}}"})}
	for i := 1; i <= 12; i++ {
		steps = append(steps, shellStep(fmt.Sprintf("s%d", i), fmt.Sprintf("Step %d", i), "true"))
	}
	r.pipeline("p-atomic", steps...)
	run := r.run("p-atomic", richTaskID)
	close(stop)
	wg.Wait()

	if badRead != "" {
		t.Errorf("a concurrent reader saw a broken manifest.json after %d reads: %s", reads, badRead)
	}
	if reads == 0 {
		t.Fatalf("the reader never ran")
	}
	m := r.manifest(run)
	for i, s := range m.Steps {
		if s.Status != "passed" {
			t.Errorf("steps[%d].status = %q, want passed", i, s.Status)
		}
	}
	noTempManifests(t, m.ArtifactsDir)
}

func TestWriteManifestWritesWholeFileOrNothing(t *testing.T) {
	dir := t.TempDir()
	m := RunManifest{
		RunID: "run-x", PipelineID: "p-x", ArtifactsDir: dir,
		Steps: []StepArtifactEntry{{Index: 1, StepID: "s1", Name: "One", Kind: "shell", Status: "pending"}},
	}
	for i := 0; i < 3; i++ { // rewriting replaces the file in place
		path := WriteManifest(dir, m)
		if path != filepath.Join(dir, "manifest.json") {
			t.Fatalf("WriteManifest returned %q", path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got := decodeManifest(t, raw)
		if got.ManifestPath != path {
			t.Errorf("manifestPath = %q, want %q", got.ManifestPath, path)
		}
		if got.RunID != "run-x" || got.PipelineID != "p-x" || got.ArtifactsDir != dir || len(got.Steps) != 1 || got.Steps[0].StepID != "s1" {
			t.Errorf("manifest.json lost fields: %s", raw)
		}
		if _, err := time.Parse(time.RFC3339, got.UpdatedAt); err != nil {
			t.Errorf("updatedAt %q is not RFC3339", got.UpdatedAt)
		}
		if !strings.HasSuffix(string(raw), "}\n") {
			t.Errorf("manifest.json must end with a newline, got %q", raw[max(0, len(raw)-10):])
		}
		for _, key := range []string{"task", "taskId", "taskTitle", "allArtifacts"} {
			if _, has := got.raw[key]; has {
				t.Errorf("empty %q must be omitted, got %v", key, got.raw[key])
			}
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("manifest.json mode = %v (%v), want 0644", info.Mode().Perm(), err)
		}
		noTempManifests(t, dir)
	}

	if got := WriteManifest("", m); got != "" {
		t.Errorf("WriteManifest with no dir returned %q, want \"\"", got)
	}
	// A directory that cannot exist: its parent is a regular file.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := WriteManifest(filepath.Join(blocker, "runs"), m); got != "" {
		t.Errorf("WriteManifest into an unwritable dir returned %q, want \"\"", got)
	}
}

// --- AC-11 (schema half; the Pipelines page half is in internal/app) ---

func TestRunNounDeclaresManifestPaths(t *testing.T) {
	r := newRig(t)
	schemas, err := r.st.NounSchemas(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]domain.PropertyType{}
	for _, s := range schemas {
		if s.Kind == "run" {
			for _, p := range s.Properties {
				types[p.Name] = p.Type
			}
		}
	}
	for name, want := range map[string]domain.PropertyType{"artifactsDir": domain.PropDir, "manifestPath": domain.PropFile} {
		if types[name] != want {
			t.Errorf("run noun property %s has type %q, want %q", name, types[name], want)
		}
	}
	for _, name := range []string{"title", "taskTitle", "pipelineId", "taskId", "status", "currentStep", "summary", "stepLogs"} {
		if _, ok := types[name]; !ok {
			t.Errorf("run noun lost its %s property", name)
		}
	}
}

// --- AC-12 (structure the spec fixes for this package) ---

func TestManifestHandoffCodeStructure(t *testing.T) {
	lines := func(name string) int {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return 0
		}
		return strings.Count(string(raw), "\n")
	}
	if n := lines("engine.go"); n > 960 {
		t.Errorf("engine.go has %d lines, want at most 960", n)
	}
	if n := lines("handoff.go"); n == 0 || n >= 300 {
		t.Errorf("handoff.go has %d lines, want a file under 300 lines", n)
	}

	pkgs, err := parser.ParseDir(token.NewFileSet(), ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	dtos := map[string]bool{"RunManifest": true, "StepArtifactEntry": true, "TaskManifest": true, "TaskSubtaskEntry": true, "TaskRelatedEntry": true}
	declared := map[string]string{} // symbol -> file
	for _, pkg := range pkgs {
		for file, f := range pkg.Files {
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil {
						declared[d.Name.Name] = filepath.Base(file)
						continue
					}
					recv := d.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					if id, ok := recv.(*ast.Ident); ok && dtos[id.Name] {
						t.Errorf("%s must stay a passive data struct, but has method %s (%s)", id.Name, d.Name.Name, filepath.Base(file))
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if ts, ok := spec.(*ast.TypeSpec); ok {
							declared[ts.Name.Name] = filepath.Base(file)
						}
					}
				}
			}
		}
	}
	for symbol, file := range map[string]string{
		"TaskManifest": "handoff.go", "TaskSubtaskEntry": "handoff.go", "TaskRelatedEntry": "handoff.go",
		"BuildTaskManifest": "handoff.go", "FormatHandoffPrompt": "handoff.go",
		"RunManifest": "artifacts.go", "StepArtifactEntry": "artifacts.go", "WriteManifest": "artifacts.go",
	} {
		if declared[symbol] != file {
			t.Errorf("%s must be declared in %s, found in %q", symbol, file, declared[symbol])
		}
	}
}
