package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func (w *washing) get(id string) domain.Record {
	w.Helper()
	run, err := w.st.RunNow(w.Context(), id)
	if err != nil {
		w.Fatal(err)
	}
	return run
}

// The run ended, and Mabuchii was killed before its record could say so. It does not begin again, and
// the step that waited for it goes on with what came of it.
func TestARunThatHadEndedDoesNotBeginAgain(t *testing.T) {
	w := newWashing(t)
	dir := t.TempDir()
	again := func() map[string]any { return map[string]any{"afterRestart": "again", "cwd": dir} }
	count := func(name string) map[string]any {
		return map[string]any{"name": name, "kind": "shell", "command": "echo x >> " + name}
	}
	w.pipeline("Push", again(), count("pushed"), holds("push"))
	w.pipeline("Release", again(), count("built"), map[string]any{"name": "start", "kind": "record", "action": "start", "args": map[string]any{"who": "Push"}})
	e := w.engine("push")
	w.start(e, "Release", "r", false)
	w.begins("push")
	runs, _ := w.st.List(t.Context(), domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "Push"}})
	e.Stop(5 * time.Second)
	e.noteEnd(runs[0].ID, runEnd{Status: "passed", Summary: "Pushed"})

	next := w.engine()
	next.AgainAfterRestart()
	if run := w.start(next, "Release", "r", true); run.StringProp("status") != "passed" {
		t.Errorf("the release is %s: %s", run.StringProp("status"), run.StringProp("summary"))
	}
	if run := w.get(runs[0].ID); run.ID != runs[0].ID || run.StringProp("status") != "passed" || run.StringProp("summary") != "Pushed" {
		t.Errorf("the run that had ended: %v", run.Props)
	}
	for _, name := range []string{"pushed", "built"} {
		if raw, _ := os.ReadFile(filepath.Join(dir, name)); string(raw) != "x\n" {
			t.Errorf("%s: %q", name, raw)
		}
	}
}

// Another program has the database when Mabuchii begins anew, for longer than one write waits.
func TestALockedDatabaseLeavesNoRunBehind(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Wash", map[string]any{"afterRestart": "again"}, holds("wash"))
	e := w.engine("wash")
	w.start(e, "Wash", "w", false)
	w.begins("wash")
	e.Stop(5 * time.Second)
	db, err := sql.Open("sqlite", w.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lock, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(5200*time.Millisecond, func() { _, _ = lock.ExecContext(context.Background(), "ROLLBACK") })
	next := w.engine()
	next.AgainAfterRestart()
	w.begins("wash")
	if run := w.get("w"); run.ID == "w" || run.StringProp("status") != "running" {
		t.Errorf("%s is %s", run.ID, run.StringProp("status"))
	}
	w.let["wash"] <- true
	next.Stop(5 * time.Second)
}

// Who may not answer is not known then, so nobody may.
func TestNobodyAnswersWhenTheStoreCannotBeRead(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	steps := []StepSpec{{ID: "sew", Kind: "agent"}, {ID: "look", Kind: "agent", StepFields: domain.StepFields{NotBy: []string{"sew"}, Answers: map[string]domain.StepAnswer{"clean": {Go: domain.AnswerOn}}}}}
	run := domain.Record{Kind: "run", ID: "r", Props: map[string]any{"steps": steps}}
	if _, err := CheckAnswer(t.Context(), st, run, StepResult{ID: "look", Name: "Look"}, "pane-1", "clean", "", ""); !errors.Is(err, store.ErrClosed) {
		t.Errorf("the answer is taken: %v", err)
	}
}

func TestAGateDoesNotTakeAYesFromBefore(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Release", map[string]any{"cwd": t.TempDir()}, holds("build"), map[string]any{"name": "ok", "kind": "gate", "prompt": "Push it?"})
	e := w.engine("build")
	w.start(e, "Release", "r", false)
	w.begins("build")
	if e.Advance("r", "") {
		t.Error("a yes is taken while nobody waits for one")
	}
	w.let["build"] <- true
	for end := time.Now().Add(5 * time.Second); !e.Advance("r", ""); time.Sleep(5 * time.Millisecond) {
		if run := w.get("r"); domain.RunEnded(run) || time.Now().After(end) {
			t.Fatalf("nobody was asked: %s", run.StringProp("status"))
		}
	}
	if run := w.start(e, "Release", "r", true); run.StringProp("status") != "passed" {
		t.Errorf("after the yes it is %s", run.StringProp("status"))
	}
}

// An action that works has passed, as a command has, and what fails goes on when an answer says so.
func TestWhereAFailureAndAnActionLead(t *testing.T) {
	w := newWashing(t)
	on, back := map[string]any{"go": "on"}, map[string]any{"go": "back", "to": "a", "times": 1, "then": "c"}
	fails := map[string]any{"kind": "shell", "command": "exit 1"}
	works := map[string]any{"kind": "record", "action": "works"}
	breaks := map[string]any{"kind": "record", "action": "breaks"}
	e := NewEngine(w.st, nil, func(_ context.Context, action string, _ map[string]any) (any, error) {
		if action == "breaks" {
			return nil, errors.New("it broke")
		}
		return map[string]any{"list": 1}, nil
	})
	for _, c := range []struct {
		name    string
		step    map[string]any
		answers map[string]any
		status  string
		ran     string // how often each step ran
	}{
		{"a command that fails leads to the next step", fails, map[string]any{"failed": on}, "passed", "111"},
		{"and to one that is named", fails, map[string]any{"failed": map[string]any{"go": "on", "to": "c"}}, "passed", "111"},
		{"an action that fails too", breaks, map[string]any{"failed": on}, "passed", "111"},
		{"an action that works has passed", works, map[string]any{"passed": back}, "passed", "221"},
		{"one with other answers has to give one", works, map[string]any{"merged": on}, "failed", "110"},
	} {
		step := map[string]any{"name": "b", "answers": c.answers}
		for k, v := range c.step {
			step[k] = v
		}
		w.pipeline("P", map[string]any{"cwd": t.TempDir()}, map[string]any{"name": "a", "kind": "shell", "command": "true"}, step, map[string]any{"name": "c", "kind": "shell", "command": "true"})
		run, err := e.Start(t.Context(), RunRequest{PipelineID: "P"})
		if err != nil {
			t.Fatal(err)
		}
		ran := ""
		for _, log := range ParseStepLogs(run) {
			ran += string(rune('0' + log.Attempts))
		}
		if run.StringProp("status") != c.status || ran != c.ran {
			t.Errorf("%s: %s, %s: %s", c.name, run.StringProp("status"), ran, run.StringProp("summary"))
		}
	}
}

func TestWhatAPipelineNeeds(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Push", map[string]any{"cwd": t.TempDir(), "runs": "one", "needs": []string{"branch"}}, map[string]any{"name": "push", "kind": "shell", "command": "echo {{branch}}"})
	e := NewEngine(w.st, nil, nil)
	for _, values := range []map[string]any{nil, {"commit": "abc"}, {"branch": " "}} {
		if run, err := e.Start(t.Context(), RunRequest{PipelineID: "Push", Values: values}); err == nil || !strings.Contains(err.Error(), `needs the value "branch"`) {
			t.Errorf("with %v: %v %v", values, run.Props["status"], err)
		}
	}
	topic := map[string]any{"branch": "topic"}
	if run, err := e.Start(t.Context(), RunRequest{PipelineID: "Push", Values: topic}); err != nil || run.StringProp("status") != "passed" {
		t.Errorf("with a branch: %v %v", run.Props["summary"], err)
	}
	// Another program could run it at the same time.
	if _, err := NewEngine(w.st, nil, nil).WithoutDaemon().Start(t.Context(), RunRequest{PipelineID: "Push", Values: topic}); err == nil || !strings.Contains(err.Error(), "only the daemon") {
		t.Errorf("without the daemon: %v", err)
	}
}

func TestWhatAStepGaveIsTheSameAfterARestart(t *testing.T) {
	rec := domain.Record{ID: "r9", Kind: "run", Props: map[string]any{"status": "passed", "name": "Install"}}
	now, dir := soFar{Gave: map[string]*StepGave{"inst": {Data: rec}}}, t.TempDir()
	if err := now.save(dir); err != nil {
		t.Fatal(err)
	}
	back, err := readSoFar(dir)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]bool{}
	for _, gave := range []map[string]*StepGave{now.Gave, back.Gave} {
		step, err := ExpandStep(StepSpec{Kind: "agent", Prompt: "{{inst.status}} {{inst.id}} {{inst.title}} {{inst.ref}}"}, Scope{Results: gave})
		if err != nil {
			t.Error(err)
		}
		texts[step.Prompt] = true
	}
	if len(texts) != 1 || !texts["passed r9 Install run:r9"] {
		t.Errorf("it reads %v", texts)
	}
}

func TestALongPromptGoesIntoAFile(t *testing.T) {
	path, long := filepath.Join(t.TempDir(), "prompt.md"), strings.Repeat("a line\n", 20_000)
	short, err := shortEnough(long, path)
	raw, _ := os.ReadFile(path)
	if err != nil || len(short) > 1000 || !strings.Contains(short, path) || string(raw) != long {
		t.Errorf("the prompt is %.200s, the file has %d characters: %v", short, len(raw), err)
	}
	if same, err := shortEnough("a line", path); same != "a line" || err != nil {
		t.Errorf("a short one became %q, %v", same, err)
	}
}
