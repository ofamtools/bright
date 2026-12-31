package pipeline

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestNextStep(t *testing.T) {
	steps := []StepSpec{{ID: "wash", Name: "Wash"}, {ID: "dry", Name: "Dry", LoopBackTo: "wash", MaxRetries: 1}}
	end := stepEnd{steps: steps, at: -1, memory: &stepMemory{}, logs: make([]StepResult, 2), manifest: &RunManifest{Steps: make([]StepArtifactEntry, 2)}}
	e := NewEngine(nil, nil, nil)
	at := func(i int, err error) stepNext {
		end.at, end.err = i, err
		return e.nextStep(context.Background(), end)
	}
	wet := errors.New("still wet")
	if n := at(-1, nil); n.to != 0 || n.back {
		t.Errorf("a run begins at %+v", n)
	}
	if n := at(0, nil); n.to != 1 || n.back {
		t.Errorf("after a step that passed comes %+v", n)
	}
	if n := at(1, wet); n.to != 0 || !n.back || n.say != "Looping back from Dry to Wash (retry 1/1)" {
		t.Errorf("a step with loopBackTo leads to %+v", n)
	}
	if n := at(1, wet); n.to != -1 || !errors.Is(n.why, wet) {
		t.Errorf("without a try left it leads to %+v", n)
	}
}

// TestWhatNoRunCanObeyIsRefused keeps a pipeline from running as if a field were obeyed.
func TestWhatNoRunCanObeyIsRefused(t *testing.T) {
	r := newRig(t)
	way := func(name string, fields map[string]any) map[string]any {
		return map[string]any{"answers": map[string]any{name: fields}}
	}
	for want, fields := range map[string]map[string]any{
		"no such step":        way(saidFailed, map[string]any{"go": "back", "to": "iron"}),
		"which does not come": way(saidPassed, map[string]any{"go": "on", "to": "wash"}),
		"not say to which":    way(saidFailed, map[string]any{"go": "back"}),
		`go is ""`:            way(saidPassed, map[string]any{}),
		"can only say passed": way("clean", map[string]any{"go": "on"}),
		`remembers "branch"`:  {"remember": "branch"},
		`whenDone "leave"`:    {"whenDone": "leave"},
		"only an agent can":   {"handoff": true},
	} {
		dry := shellStep("dry", "Dry", "true")
		maps.Copy(dry, fields)
		id := "p-" + slugify(want)
		r.pipeline(id, shellStep("wash", "Wash", "true"), dry)
		if _, err := r.eng.Run(r.ctx, id); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if runs, _ := r.st.List(r.ctx, domain.Query{Kind: "run"}); len(runs) != 0 {
		t.Errorf("%d runs were made", len(runs))
	}
}

// TestAnswersOfCommandsAndActions follows one run: an action answers and sends the work on, a
// command that fails sends it back, and steps that nobody sends to stay out.
func TestAnswersOfCommandsAndActions(t *testing.T) {
	r := newRig(t)
	mark := filepath.Join(t.TempDir(), "mark")
	var order []string
	r.invoke = func(action string, _ map[string]any) (any, error) {
		order = append(order, action)
		return map[string]any{"answer": "Dirty", "files": 3}, nil
	}
	look := recordStep("look", "Look", "look", nil)
	look["answers"] = map[string]any{"clean": map[string]any{"go": "on"}, "dirty": map[string]any{"go": "on", "to": "soak"}}
	soak := recordStep("soak", "Soak", "soak", nil)
	soak["onlyWhenSent"] = true
	never := recordStep("never", "Never", "never", nil)
	never["onlyWhenSent"] = true
	dry := shellStep("dry", "Dry", "test -f "+mark+" || { touch "+mark+"; echo still wet; exit 1; }")
	dry["answers"] = map[string]any{"failed": map[string]any{"go": "back", "to": "soak", "times": 1}}
	r.pipeline("p", look, recordStep("between", "Between", "between", nil), soak, never, dry)
	if run := r.run("p", ""); run.StringProp("status") != "passed" {
		t.Fatalf("%s: %s", run.StringProp("status"), run.StringProp("summary"))
	}
	if got := strings.Join(order, " "); got != "look soak soak" {
		t.Errorf("the actions were %q", got)
	}

	look["answers"] = map[string]any{"clean": map[string]any{"go": "on"}}
	r.pipeline("p2", look)
	if run := r.run("p2", ""); run.StringProp("status") != "failed" || !strings.Contains(run.StringProp("summary"), `"Dirty"`) {
		t.Errorf("an answer that the step does not have: %s, %s", run.StringProp("status"), run.StringProp("summary"))
	}

	// A command that could not do its work, as on a full disk, has not failed: nobody is sent to.
	order = nil
	full := shellStep("full", "Full", "echo no room; exit 75")
	full["answers"] = map[string]any{"failed": map[string]any{"go": "on", "to": "soak"}}
	r.pipeline("p3", full, soak)
	if run := r.run("p3", ""); run.StringProp("status") != "failed" || !strings.Contains(run.StringProp("summary"), "no room") || len(order) != 0 {
		t.Errorf("a command that could not do its work: %s, %s, then %q", run.StringProp("status"), run.StringProp("summary"), order)
	}
}

func TestStepsThatSendToEachOtherEnd(t *testing.T) {
	back := func(to, then string) map[string]domain.StepAnswer {
		return map[string]domain.StepAnswer{"no": {Go: domain.AnswerBack, To: to, Then: then, Times: 5}}
	}
	steps := []StepSpec{{ID: "a", Kind: "record"}, {ID: "b", Kind: "record"}, {ID: "c", Kind: "record"}}
	steps[0].Answers, steps[1].Answers, steps[2].Answers = back("a", "b"), back("a", "c"), back("b", "a")
	end := stepEnd{steps: steps, data: map[string]any{"answer": "no"}, memory: &stepMemory{}, logs: make([]StepResult, 3), manifest: &RunManifest{Steps: make([]StepArtifactEntry, 3)}}
	e := NewEngine(nil, nil, nil)
	for n := 0; end.at >= 0; n++ {
		if n > 100 {
			t.Fatalf("it goes on for ever: %+v", end.memory)
		}
		end.at = e.nextStep(t.Context(), end).to
	}
}

func TestWhatAPersonSays(t *testing.T) {
	step := StepSpec{StepFields: domain.StepFields{Answers: map[string]domain.StepAnswer{
		"accept": {Go: domain.AnswerOn}, "revise": {Go: domain.AnswerBack, To: "x", NeedsReason: true},
	}}}
	for note, want := range map[string]string{"": "accept/", "good work": "accept/good work", "Revise: the title": "revise/the title", "revise": "", "accept": "accept/"} {
		said, ok := personSays(step, note)
		if got := said.Answer + "/" + said.Reason; ok != (want != "") || ok && got != want {
			t.Errorf("%q says %q, %v", note, got, ok)
		}
	}
	// A gate goes on asking until a note has all that its answer needs.
	notes, asked := make(chan string, 1), 0
	step.Kind = "gate"
	data, _, err := NewEngine(nil, nil, nil).gateStep(t.Context(), step, "", notes, func(_, _, _, _, _ string) {
		if asked++; asked > 1 { // the first is before it waits
			notes <- []string{"revise", "revise: the title"}[min(asked, 3)-2]
		}
	})
	if fields, _ := data.(map[string]any); err != nil || fields["answer"] != "revise" || fields["reason"] != "the title" || asked != 3 {
		t.Errorf("the gate gives %v, %v after asking %d times", data, err, asked)
	}

	step.Answers["later"] = domain.StepAnswer{Go: domain.AnswerOn}
	if said, ok := personSays(step, ""); ok {
		t.Errorf("with two that go on it says %q", said.Answer)
	}
}

// TestACommandIsNotRunTwiceForTheSameFiles counts its runs in a file outside of the repo.
func TestACommandIsNotRunTwiceForTheSameFiles(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "")
	r := newRig(t)
	repo, count := t.TempDir(), filepath.Join(t.TempDir(), "count")
	git := func(args ...string) {
		t.Helper()
		if out, err := defaultGitRunner(r.ctx, repo, append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "shirt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runs := func(id string, want int, status string) {
		t.Helper()
		if run := r.run(id, ""); run.StringProp("status") != status {
			t.Errorf("%s %s: %s", id, run.StringProp("status"), run.StringProp("summary"))
		}
		raw, _ := os.ReadFile(count)
		if got := strings.Count(string(raw), "x"); got != want {
			t.Errorf("%s ran %d times, not %d", id, got, want)
		}
		_ = os.Remove(count)
	}
	git("init", "-q")
	write("clean")
	git("add", ".")
	git("commit", "-qm", "one")
	for _, by := range []string{"commit", "files"} {
		step := shellStep("s-"+by, "Look", "echo x >> "+count+"; grep -q clean shirt")
		step["remember"], step["askStuckAfter"] = by, 5
		r.add("pipeline", by, map[string]any{"title": "Look", "cwd": repo, "useWorktree": false, "steps": []map[string]any{step}})
		runs(by, 1, "passed")
	}
	runs("commit", 0, "passed")
	write("clean, not committed")
	runs("commit", 1, "passed")
	runs("commit", 1, "passed") // no commit has these files
	runs("files", 1, "passed")
	runs("files", 0, "passed")
	write("dirty")
	runs("files", 1, "failed")
	runs("files", 1, "failed") // a failure is tried again
	write("clean, not committed")
	git("commit", "-qam", "two")
	runs("files", 0, "passed") // other commit, same files
}

// TestFilesOfTheSameSizeAndTimeAreNotTakenForTheSame writes other words of the same length at the time
// that the index of git has. Git reads such a file again only when its index is not newer.
func TestFilesOfTheSameSizeAndTimeAreNotTakenForTheSame(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "")
	t.Setenv("MAB_NO_EXEC", "")
	r, repo := newRig(t), t.TempDir()
	file, at := filepath.Join(repo, "shirt"), time.Now().Add(-time.Hour).Truncate(time.Second)
	git := func(args ...string) {
		t.Helper()
		if out, err := defaultGitRunner(r.ctx, repo, args...); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := errors.Join(os.WriteFile(file, []byte(text), 0o600), os.Chtimes(file, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("config", "core.trustctime", "false")
	write("clean")
	git("add", ".")
	git("-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-qm", "one")
	before := r.eng.workState(r.ctx, domain.RememberFiles, repo)
	write("dirty")
	if err := os.Chtimes(filepath.Join(repo, ".git", "index"), at, at); err != nil {
		t.Fatal(err)
	}
	if now := r.eng.workState(r.ctx, domain.RememberFiles, repo); before == "" || now == "" || now == before {
		t.Errorf("the files were %q and are %q", before, now)
	}
}

func TestSequenceEndsAfterAStepThatPassed(t *testing.T) {
	steps := []StepSpec{{Kind: "shell", Command: "echo a"}, {Kind: "shell", Command: "echo b"}, {Kind: "shell", Command: "echo c"}}
	res, err := RunSequence(context.Background(), steps, SequenceOptions{MayStart: anyStart, StopAfter: func(i int) bool { return i == 1 }})
	if err != nil || len(res.Steps) != 2 || res.Output != "b" {
		t.Errorf("it ran %d steps, the last one said %q: %v", len(res.Steps), res.Output, err)
	}
}
