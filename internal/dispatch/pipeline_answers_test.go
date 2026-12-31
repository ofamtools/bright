package dispatch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// askedAgent is what an agent got: a step, and what it needs to answer it.
type askedAgent struct{ step, pane, run, token, prompt, model string }

// laundryDesk stands for the panes. Each agent that is asked goes to the test.
type laundryDesk struct {
	mux.Backend
	mu     sync.Mutex
	open   map[string]bool
	typed  string // the pane that a person typed into
	asked  chan askedAgent
	number int
}

var inCommand = regexp.MustCompile(`--runId "(.*?)" --stepId "(.*?)" --paneId "(.*?)" --token (\w+)`)

func (d *laundryDesk) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	d.mu.Lock()
	d.number++
	id := fmt.Sprintf("pane-%d", d.number)
	d.open[id] = true
	d.mu.Unlock()
	env := func(name string) (value string) {
		for _, v := range o.Env {
			if after, ok := strings.CutPrefix(v, name+"="); ok {
				value = after
			}
		}
		return value
	}
	d.asked <- askedAgent{env("MABUCHII_STEP_ID"), id, env("MABUCHII_RUN_ID"), env("MABUCHII_STEP_TOKEN"), o.InitialPrompt, o.Model}
	return mux.PaneInfo{ID: id, Harness: o.Harness, Status: "running", Alive: true}, nil
}

func (d *laundryDesk) SendLine(_, text string, _ bool) error {
	m := inCommand.FindStringSubmatch(text)
	if m == nil {
		return fmt.Errorf("no command in %q", text)
	}
	d.asked <- askedAgent{m[2], m[3], m[1], m[4], text, ""}
	return nil
}

func (d *laundryDesk) Get(id string) (mux.PaneInfo, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return mux.PaneInfo{ID: id, Status: "idle", Alive: d.open[id], Typed: id == d.typed}, d.open[id]
}

func (d *laundryDesk) List() []mux.PaneInfo { return nil }

func (d *laundryDesk) close(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.open[id] = false
}

func (*laundryDesk) SnapshotText(string) (string, error) { return "", nil }

func (d *laundryDesk) Stop(id string) error {
	d.close(id)
	return nil
}

type laundryRig struct {
	t    *testing.T
	st   *store.Store
	d    *Dispatcher
	eng  *pipeline.Engine
	desk *laundryDesk
	repo string
}

// newLaundryRig has a pipeline of three agents in a repo: one mends in its open pane, one looks, and
// a third one decides after the third time.
func newLaundryRig(t *testing.T) *laundryRig {
	t.Helper()
	for _, name := range []string{"MABUCHII_NO_EXEC", "MABUCHII_PANE_ID", "MABUCHII_RUN_ID", "MABUCHII_STEP_ID", "MABUCHII_STEP_TOKEN", "MAB_NO_EXEC", "MAB_PANE_ID", "MAB_RUN_ID", "MAB_STEP_ID", "MAB_STEP_TOKEN"} {
		t.Setenv(name, "")
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	desk := &laundryDesk{open: map[string]bool{"writer": true}, asked: make(chan askedAgent, 10)}
	r := &laundryRig{t: t, st: st, desk: desk, eng: pipeline.NewEngine(st, desk, nil), repo: t.TempDir()}
	r.d = New(st, catalog.NewDefault(), desk, r.eng)
	r.git("init", "-q", "-b", "topic")
	r.git("config", "user.name", "T") // for the commits that Mabuchii makes, where the computer has no name set
	r.git("config", "user.email", "t@example.com")
	r.commit()
	if _, err := st.Create(t.Context(), "pane", "writer", map[string]any{"title": "Writer", "harness": "claude"}); err != nil {
		t.Fatal(err)
	}
	back := func(times int, then string, skip ...string) map[string]any {
		return map[string]any{"go": "back", "to": "mend", "needsReason": true, "times": times, "then": then, "skip": skip}
	}
	on := map[string]any{"go": "on"}
	if _, err := st.Create(t.Context(), "pipeline", "laundry", map[string]any{"title": "Laundry", "cwd": r.repo, "useWorktree": false, "steps": []map[string]any{
		{"id": "mend", "name": "Mend", "kind": "agent", "prompt": "Mend it.", "onlyWhenSent": true, "paneId": "writer"},
		{"id": "look", "name": "Look", "kind": "agent", "harness": "codex", "prompt": "Look at it.", "paneId": "writer", "notBy": []string{"mend", "sew"},
			"remember": "commit", "answers": map[string]any{"clean": on, "dirty": back(2, "judge")}},
		{"id": "judge", "name": "Judge", "kind": "agent", "prompt": "Judge it.", "onlyWhenSent": true, "notBy": []string{"mend", "look"},
			"answers": map[string]any{"clean": on, "dirty": back(1, "end", "look")}},
	}}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *laundryRig) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", r.repo, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *laundryRig) commit() string {
	r.t.Helper()
	r.git("commit", "-q", "--allow-empty", "-m", "work")
	return r.git("rev-parse", "HEAD")
}

func (r *laundryRig) start() <-chan domain.Record {
	ended := make(chan domain.Record, 1)
	go func() {
		run, _ := r.eng.Run(context.Background(), "laundry")
		ended <- run
	}()
	return ended
}

// next is the agent that is asked next. Its step has to be the one that is expected.
func (r *laundryRig) next(step string) askedAgent {
	r.t.Helper()
	select {
	case a := <-r.desk.asked:
		if a.step != step {
			r.t.Fatalf("%s was asked, not %s", a.step, step)
		}
		r.until(a.run, func(log pipeline.StepResult) bool { return log.ID == step && log.Token == a.token })
		return a
	case <-time.After(5 * time.Second):
		r.t.Fatalf("%s was never asked", step)
	}
	return askedAgent{}
}

// until waits for a step of a run that is as asked for.
func (r *laundryRig) until(runID string, is func(pipeline.StepResult) bool) {
	r.t.Helper()
	changed := make(chan struct{}, 1)
	defer r.st.Subscribe(func(domain.Event) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})()
	late := time.After(5 * time.Second)
	for {
		run, _ := r.st.Get(r.t.Context(), domain.Ref{Kind: "run", ID: runID})
		if slices.ContainsFunc(pipeline.ParseStepLogs(run), is) {
			return
		}
		select {
		case <-changed:
		case <-late:
			r.t.Fatalf("it never came to that: %+v", pipeline.ParseStepLogs(run))
		}
	}
}

func (r *laundryRig) say(a askedAgent, more map[string]any) error {
	args := map[string]any{"runId": a.run, "stepId": a.step, "paneId": a.pane, "token": a.token}
	for k, v := range more {
		args[k] = v
	}
	_, err := r.d.Execute(r.t.Context(), "pipeline.complete_step", args)
	return err
}

func (r *laundryRig) must(a askedAgent, more map[string]any) {
	r.t.Helper()
	if err := r.say(a, more); err != nil {
		r.t.Fatalf("%s: %v", a.step, err)
	}
}

func (r *laundryRig) end(ended <-chan domain.Record, status string) domain.Record {
	r.t.Helper()
	select {
	case run := <-ended:
		if run.StringProp("status") != status {
			r.t.Fatalf("the run is %s: %s", run.StringProp("status"), run.StringProp("summary"))
		}
		return run
	case a := <-r.desk.asked:
		r.t.Fatalf("%s was asked instead of an end", a.step)
	case <-time.After(5 * time.Second):
		r.t.Fatal("the run does not end")
	}
	return domain.Record{}
}

func (r *laundryRig) told(a askedAgent, texts ...string) {
	r.t.Helper()
	for _, text := range texts {
		if !strings.Contains(a.prompt, text) {
			r.t.Errorf("%s was not told %q:\n%s", a.step, text, a.prompt)
		}
	}
}

// toTheJudge goes through all rounds before the judge speaks for the second time.
func (r *laundryRig) toTheJudge() askedAgent {
	r.t.Helper()
	read := r.git("rev-parse", "HEAD")
	for i, finding := range []string{"a hole in the sleeve", "a loose button", "a stain"} {
		look := r.next("look")
		if look.pane == "writer" {
			r.t.Fatal("the writer looks at its own work")
		}
		if i > 0 {
			now := r.git("rev-parse", "HEAD")
			r.told(look, "git diff "+read+".."+now)
			read = now
		}
		file := filepath.Join(r.t.TempDir(), "finding.md")
		if err := os.WriteFile(file, []byte(finding+"\nand where it is\n"), 0o600); err != nil {
			r.t.Fatal(err)
		}
		r.must(look, map[string]any{"answer": "dirty", "reason": file})
		if i == 2 {
			break
		}
		mend := r.next("mend")
		if mend.pane != "writer" {
			r.t.Errorf("the work went to %s", mend.pane)
		}
		r.told(mend, "  "+finding+"\n  and where it is")
		r.commit()
		r.must(mend, map[string]any{"summary": "mended " + finding})
	}
	judge := r.next("judge")
	r.told(judge, "a hole in the sleeve", "mended a hole in the sleeve", "a loose button", "mended a loose button", "a stain")
	r.must(judge, map[string]any{"answer": "dirty", "reason": "only the stain is left"})
	mend := r.next("mend")
	r.told(mend, "only the stain is left")
	r.commit()
	r.must(mend, map[string]any{"summary": "washed"})
	judge = r.next("judge") // and nobody else looks before
	r.told(judge, "only the stain is left", "Read only what changed since then")
	return judge
}

func TestWorkGoesBackUntilAThirdAgentDecides(t *testing.T) {
	r := newLaundryRig(t)
	ended := r.start()
	r.must(r.toTheJudge(), map[string]any{"answer": "clean"})
	run := r.end(ended, "passed")
	answers, _ := r.st.List(t.Context(), domain.Query{Kind: "answer", Filters: map[string]string{"runId": run.ID, "stepId": "look"}})
	if len(answers) != 3 {
		t.Errorf("Look left %d records", len(answers))
	}
	for _, a := range answers {
		if a.StringProp("answer") != "dirty" || a.StringProp("harness") != "codex" || !strings.HasPrefix(a.StringProp("reason"), "a ") || a.StringProp("commit") == "" {
			t.Errorf("a record of Look: %v", a.Props)
		}
	}
}

func TestTheThirdAgentCanEndIt(t *testing.T) {
	r := newLaundryRig(t)
	ended := r.start()
	r.must(r.toTheJudge(), map[string]any{"answer": "dirty", "reason": "the stain is still there"})
	if run := r.end(ended, "failed"); !strings.Contains(run.StringProp("summary"), "the stain is still there") {
		t.Errorf("the run says %q", run.StringProp("summary"))
	}
}

func TestAnAnswerHoldsForTheCommitThatWasRead(t *testing.T) {
	r := newLaundryRig(t)
	read := r.git("rev-parse", "HEAD")
	ended := r.start()
	look := r.next("look")
	newer := r.commit() // while it reads
	r.must(look, map[string]any{"answer": "clean", "reason": "all is well"})
	look = r.next("look") // in the same run, and only at what is new
	r.told(look, "said clean", "git diff "+read+".."+newer)
	r.must(look, map[string]any{"answer": "clean"})
	r.end(ended, "passed")

	for _, commit := range []string{read, newer} {
		r.git("reset", "-q", "--hard", commit)
		r.end(r.start(), "passed") // and nobody is asked
	}
	r.git("commit", "-q", "--amend", "--allow-empty", "-m", "rewritten")
	ended = r.start()
	look = r.next("look")
	if strings.Contains(look.prompt, "git diff") {
		t.Errorf("a commit that is gone counts: %s", look.prompt)
	}
	r.must(look, map[string]any{"answer": "clean"})
	r.end(ended, "passed")
}

func TestAStepWithAnswersEndsOnlyWithOne(t *testing.T) {
	r := newLaundryRig(t)
	ended := r.start()
	look := r.next("look")
	other, stolen := look, look
	other.pane, stolen.token = "writer", "0"
	for _, c := range []struct {
		who  askedAgent
		args map[string]any
		want string
	}{
		{look, map[string]any{"summary": "done"}, "one of: clean, dirty"},
		{look, map[string]any{"answer": "fine"}, "one of: clean, dirty"},
		{look, map[string]any{"answer": "dirty"}, "needs a reason"},
		{look, map[string]any{"answer": "dirty", "reason": "/not/there.md"}, "no such file"},
		{look, map[string]any{"answer": "clean", "status": "failed"}, "do not go together"},
		{other, map[string]any{"answer": "clean"}, "does not match active step pane"},
		{stolen, map[string]any{"answer": "clean"}, "invalid step token"},
	} {
		if err := r.say(c.who, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.args, err)
		}
	}
	if _, err := r.d.Execute(t.Context(), "pipeline.advance", map[string]any{"runId": look.run}); err == nil {
		t.Error("an agent let the step pass")
	}
	// An older bright writes this, without an answer.
	if _, err := r.st.Upsert(t.Context(), "step_signal", pipeline.StepSignalID(look.run, "look"), map[string]any{"token": look.token, "paneId": look.pane, "status": "passed"}); err != nil {
		t.Fatal(err)
	}

	r.desk.close(look.pane)
	r.until(look.run, func(log pipeline.StepResult) bool { return log.ID == "look" && log.Status == "needs_input" })
	r.eng.Advance(look.run, "again")
	second := r.next("look")
	if err := r.say(look, map[string]any{"answer": "clean"}); err == nil {
		t.Error("the agent that is gone can still answer")
	}
	r.desk.close(second.pane)
	r.until(look.run, func(log pipeline.StepResult) bool { return log.PaneID == second.pane && log.Status == "needs_input" })
	r.d.SetOwner(func() bool { return true })
	if _, err := r.d.Execute(t.Context(), "pipeline.advance", map[string]any{"runId": look.run}); err != nil {
		t.Fatal(err)
	}
	run := r.end(ended, "passed")
	answers, _ := r.st.List(t.Context(), domain.Query{Kind: "answer", Filters: map[string]string{"runId": run.ID}})
	if len(answers) != 1 || answers[0].Title() != "Look: clean (you)" {
		t.Errorf("the answers are %v", answers)
	}
}

// TestAFreshAgentGoesOnFromTheHandoff has a repair by a new agent, and agents that are shut down.
func TestAFreshAgentGoesOnFromTheHandoff(t *testing.T) {
	r := newLaundryRig(t)
	if _, err := r.st.Upsert(t.Context(), "pipeline", "laundry", map[string]any{"cwd": r.repo, "useWorktree": false, "steps": []map[string]any{
		{"id": "sew", "name": "Sew", "kind": "agent", "prompt": "Sew it.", "handoff": true, "whenDone": "stop", "model": "small"},
		{"id": "look", "name": "Look", "kind": "agent", "prompt": "Look at it.", "whenDone": "stop", "answers": map[string]any{
			"clean": map[string]any{"go": "on"}, "dirty": map[string]any{"go": "back", "to": "sew", "needsReason": true}}},
	}}); err != nil {
		t.Fatal(err)
	}
	ended := r.start()
	sew := r.next("sew")
	if sew.model != "small" {
		t.Errorf("the model is %q", sew.model)
	}
	if err := r.say(sew, map[string]any{"summary": "done"}); err == nil || !strings.Contains(err.Error(), "needs a handoff") {
		t.Errorf("without a handoff: %v", err)
	}
	r.must(sew, map[string]any{"handoff": "the left sleeve is open"})
	look := r.next("look")
	r.told(look, "the left sleeve is open")
	if r.desk.isOpen(sew.pane) {
		t.Error("the agent that is done was not shut down")
	}
	r.desk.typeInto(look.pane)
	r.must(look, map[string]any{"answer": "dirty", "reason": "a loose thread"})
	again := r.next("sew")
	r.told(again, "a loose thread", "the left sleeve is open")
	if again.pane == sew.pane || !r.desk.isOpen(look.pane) {
		t.Error("the repair needs a new agent, and the one that a person typed to has to stay")
	}
	answers, _ := r.st.List(t.Context(), domain.Query{Kind: "answer", Filters: map[string]string{"runId": look.run, "stepId": "look"}})
	if len(answers) != 1 || !strings.Contains(answers[0].StringProp("output"), "somebody typed into its pane") {
		t.Errorf("the step does not say why its agent is still there: %v", answers)
	}
	r.must(again, map[string]any{"handoff": "both sleeves are closed"})
	look = r.next("look")
	r.told(look, "both sleeves are closed")
	if strings.Contains(look.prompt, "the left sleeve is open") {
		t.Error("an old handoff is still in the prompt")
	}
	r.must(look, map[string]any{"answer": "clean"})
	r.end(ended, "passed")
}

func (d *laundryDesk) isOpen(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.open[id]
}

func (d *laundryDesk) typeInto(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.typed = id
}

// TestAnAnswerFromBeforeARestartIsKept comes under the old run, when the new one does not wait yet.
func TestAnAnswerFromBeforeARestartIsKept(t *testing.T) {
	r := newLaundryRig(t)
	logs := []pipeline.StepResult{{ID: "look", Name: "Look", Kind: "agent", Status: "pending"}}
	for id, next := range map[string]string{"old": "newer", "newer": "newest", "newest": ""} {
		if _, err := r.st.Create(t.Context(), "run", id, map[string]any{"title": "Laundry", "pipelineId": "laundry", "stepLogs": logs, "goesOnAs": next}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.st.Create(t.Context(), "pane", "looker", map[string]any{"title": "Looker"}); err != nil {
		t.Fatal(err)
	}
	r.must(askedAgent{step: "look", pane: "looker", run: "old", token: "mine"}, map[string]any{"answer": "clean"})
	sig, err := r.st.Get(t.Context(), domain.Ref{Kind: "step_signal", ID: pipeline.StepSignalID("newest", "look")})
	if err != nil || sig.StringProp("answer") != "clean" || sig.StringProp("token") != "mine" {
		t.Errorf("the newest run has %v, %v", sig.Props, err)
	}
}
