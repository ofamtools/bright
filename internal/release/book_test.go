package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// lab is a repo with a queue that makes releases of it.
type lab struct {
	*testing.T
	st        *store.Store
	b         *Book
	dir, repo string
	hours     int // each tag is an hour after the one before
}

func newLab(t *testing.T) *lab {
	t.Helper()
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@localhost",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@localhost",
	} {
		t.Setenv(name, value)
	}
	l := &lab{T: t, dir: t.TempDir()}
	st, err := store.Open(filepath.Join(l.dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	l.st, l.b, l.repo = st, NewBook(st), filepath.Join(l.dir, "repo")
	l.git("init", "-q", "-b", "main", ".")
	l.make("repo", "shop", map[string]any{"title": "Shop", "path": l.repo, "remote": "git@github.com:ofamtools/mabuchii.git"})
	l.make("pipeline", "wash", map[string]any{"title": "Wash", "steps": steps()})
	l.make("queue", "basket", map[string]any{"title": "Basket", "repoId": "shop", "runPipelineId": "wash"})
	return l
}

func steps() []any {
	step := func(id, action string, args map[string]any) any {
		return map[string]any{"id": id, "name": id, "kind": "record", "action": action, "args": args}
	}
	return []any{
		step("take", "queue.take", map[string]any{"id": "{{queueId}}"}), step("merge", "branch.merge_set", nil), step("number", "branch.next_tag", nil),
		step("push", "branch.push", map[string]any{"tag": "{{number.tag}}"}),
	}
}

func (l *lab) git(args ...string) string {
	l.Helper()
	if err := os.MkdirAll(l.repo, 0o755); err != nil {
		l.Fatal(err)
	}
	out, err := exec.Command("git", append([]string{"-C", l.repo}, args...)...).CombinedOutput()
	if err != nil {
		l.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (l *lab) tag(name, title string) (commit string) {
	l.Helper()
	l.hours++
	l.Setenv("GIT_COMMITTER_DATE", time.Date(2026, 12, 1, l.hours, 0, 0, 0, time.UTC).Format(time.RFC3339))
	l.git("commit", "-q", "--allow-empty", "-m", "for "+name)
	l.git("tag", "-a", name, "-m", name+": "+title)
	return l.git("rev-parse", "HEAD")
}

func (l *lab) make(kind, id string, props map[string]any) {
	l.Helper()
	if _, err := l.st.Create(l.Context(), kind, id, props); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) set(kind, id string, props map[string]any) {
	l.Helper()
	if _, err := l.st.Patch(l.Context(), domain.Ref{Kind: kind, ID: id}, props); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) run(id string, props map[string]any) {
	l.Helper()
	all := map[string]any{"title": id, "pipelineId": "wash", "status": "running", "steps": steps(), "values": map[string]any{"queueId": "basket"}}
	for k, v := range props {
		all[k] = v
	}
	l.make("run", id, all)
}

func (l *lab) entry(id, run, state string) {
	l.Helper()
	l.make("queue_entry", id, map[string]any{"title": "About " + id, "queueId": "basket", "branch": "fix/" + id, "readyCommit": "c-" + id, "state": state, "runId": run, "handoff": "SECRET words of an agent"})
}

func (l *lab) all(kind string) []domain.Record {
	l.Helper()
	recs, err := l.st.List(l.Context(), domain.Query{Kind: kind, IncludeArchived: true})
	if err != nil {
		l.Fatal(err)
	}
	return recs
}

// one is the only release that is not from a tag or a copy.
func (l *lab) one() domain.Record {
	l.Helper()
	var found []domain.Record
	for _, rel := range l.all(kindRelease) {
		if rel.StringProp("madeBy") == "queue" {
			found = append(found, rel)
		}
	}
	if len(found) != 1 {
		l.Fatalf("%d releases, want 1", len(found))
	}
	return found[0]
}

func (l *lab) version(v string) domain.Record {
	l.Helper()
	for _, rel := range l.all(kindRelease) {
		if rel.StringProp("version") == v {
			return rel
		}
	}
	l.Fatalf("no release %s", v)
	return domain.Record{}
}

// parts are what became of the entries, as "a1 went_out", where the number is the try.
func (l *lab) parts(rel domain.Record) string {
	l.Helper()
	found := map[string]bool{}
	for _, p := range l.all(kindPart) {
		if p.StringProp("releaseId") == rel.ID {
			found[p.StringProp("entryId")+domain.FormatValue(p.Props["try"])+" "+p.StringProp("outcome")] = true
		}
	}
	raw, _ := json.Marshal(found)
	return strings.NewReplacer(`"`, "", ":true", "", "{", "", "}", "").Replace(string(raw))
}

func (l *lab) settle() {
	l.Helper()
	if err := l.b.settle(l.Context(), nil); err != nil {
		l.Fatal(err)
	}
}

// TestAReleaseKeepsItsNumberUntilItIsOut follows one from the first try to the push.
func TestAReleaseKeepsItsNumberUntilItIsOut(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", nil)
	for _, id := range []string{"a", "b", "c"} {
		l.entry(id, "one", domain.EntryTaken)
	}
	l.b.Took(ctx, "basket", "one", []string{"a", "b", "c"})
	l.b.Merged(ctx, "one", "base", map[string]string{"fix/b": "clashes with fix/a in x.go"})
	l.b.Left(ctx, "one", []string{"b"}, domain.PartLeftOut, "It was left out: [{\"branch\":1}]")
	l.b.Numbered(ctx, "one", "v1.0.1")
	l.b.Left(ctx, "one", []string{"c"}, domain.PartWentBack, "A test fails with it\nall of the output")
	if rel := l.one(); rel.StringProp("state") != domain.ReleaseAtWork || l.parts(rel) != "a1 taken,b1 left_out,c1 went_back" {
		t.Fatalf("%v, %s", rel.Props, l.parts(rel))
	}
	// The run says that it passed. Nothing was pushed, so nothing is out.
	l.set("run", "one", map[string]any{"status": "passed"})
	l.settle()
	first := l.one()
	if first.StringProp("state") != domain.ReleaseWaits || first.Title() != "v1.0.1" || first.StringProp("reason") != "The try ended, and nothing went out" || l.parts(first) != "a1 stopped,b1 left_out,c1 went_back" {
		t.Fatalf("%v, %s", first.Props, l.parts(first))
	}

	// The next run goes on with it, and a restart in the middle is no new try.
	l.run("two", nil)
	l.set("queue_entry", "a", map[string]any{"runId": "two"})
	l.b.Took(ctx, "basket", "two", []string{"a"})
	l.set("run", "two", map[string]any{"status": "cancelled", "goesOnAs": "three"})
	l.settle()
	l.run("three", map[string]any{"goesOnFrom": "two"})
	l.b.Took(ctx, "basket", "three", []string{"a"})
	if rel := l.one(); rel.ID != first.ID || rel.IntProp("tries") != 2 || rel.StringProp("runId") != "three" || rel.StringProp("reason") != "" {
		t.Fatalf("%v", rel.Props)
	}
	commit := l.tag("v1.0.1", "Two things")
	l.b.Pushing(ctx, "three", "v1.0.1", commit)
	if rel := l.one(); rel.StringProp("state") != domain.ReleaseAtWork {
		t.Fatal("it is out before the push")
	}
	l.set("queue_entry", "a", map[string]any{"sendingAt": "2026-12-27T12:00:00Z"})
	l.b.Pushed(ctx, "three", "shop", "v1.0.1", commit, "v1.0.1: Two things")
	l.b.Done(ctx, "three", []string{"a"})
	rel := l.one()
	if rel.StringProp("state") != domain.ReleaseOut || rel.Title() != "v1.0.1: Two things" || rel.StringProp("commit") != commit || l.parts(rel) != "a1 stopped,a2 went_out,b1 left_out,c1 went_back" {
		t.Fatalf("%v, %s", rel.Props, l.parts(rel))
	}
	run, _ := l.st.Get(ctx, domain.Ref{Kind: "run", ID: "three"})
	if run.StringProp("releaseId") != rel.ID {
		t.Error("the run does not say which release it made")
	}
	raw, _ := json.Marshal([]any{l.all(kindRelease), l.all(kindPart)})
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "all of the output") {
		t.Error("the words of an agent are in the record")
	}
	found, err := l.b.Which(ctx, domain.Ref{Kind: "queue_entry", ID: "a"})
	if err != nil || len(found) != 1 || found[0].Try != 2 || found[0].Outcome != domain.PartWentOut {
		t.Errorf("%v, %v", found, err)
	}
}

// TestGitSaysWhetherItIsOut is for a Mabuchii that ended between the push and its record.
func TestGitSaysWhetherItIsOut(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	commit := l.tag("v1.0.1", "One thing")
	l.b.Pushing(ctx, "one", "v1.0.1", "0123456789")
	l.set("run", "one", map[string]any{"status": "failed"})
	l.settle()
	if rel := l.one(); rel.StringProp("state") != domain.ReleaseWaits {
		t.Fatalf("somebody else has that tag, and it says %s", rel.StringProp("state"))
	}
	l.b.Took(ctx, "basket", "one", []string{"a"})
	l.b.Pushing(ctx, "one", "v1.0.1", commit)
	l.settle()
	if rel := l.one(); rel.StringProp("state") != domain.ReleaseOut {
		t.Fatalf("it is pushed, and it says %s", rel.StringProp("state"))
	}
}

// TestWhatCannotBeWrittenIsTold: the step goes on, and the owner reads why the record is not complete.
func TestWhatCannotBeWrittenIsTold(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.st.GuardWrites(kindRelease, func(context.Context, domain.Record, domain.Record) error { return errors.New("the disk is full") })
	for range 2 {
		l.b.Took(ctx, "basket", "one", []string{"a"})
	}
	told := 0
	for _, turn := range l.all("turn") {
		if strings.Contains(turn.StringProp("response"), "the disk is full") && turn.BoolProp("unread") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("told %d times, want once", told)
	}
}

func TestNothingIsWrittenWhenItIsOff(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.set("setting", domain.RecordReleasesSetting, map[string]any{"value": false})
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	if n := len(l.all(kindRelease)); n != 0 {
		t.Errorf("%d releases", n)
	}
}

// TestItSeesByItselfThatARunEnded: no step says so, and it ends when the daemon does.
func TestItSeesByItselfThatARunEnded(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.b.Start(func() ([]string, error) { return []string{"one"}, nil })
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	waits := make(chan struct{}, 1)
	defer l.st.Subscribe(func(ev domain.Event) {
		if rel, err := l.st.Get(ctx, ev.Ref); err == nil && ev.Ref.Kind == kindRelease && rel.StringProp("state") == domain.ReleaseWaits {
			select {
			case waits <- struct{}{}:
			default:
			}
		}
	})()
	l.set("run", "one", map[string]any{"status": "failed"})
	select {
	case <-waits:
	case <-time.After(10 * time.Second):
		t.Error("it still says that a run is at work")
	}
	l.b.Stop()
}

// TestARestartAfterThePushBringsNothingBack: the run begins again, and fails before it says what is in.
func TestARestartAfterThePushBringsNothingBack(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.entry("b", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a", "b"})
	l.b.Left(ctx, "one", []string{"b"}, domain.PartLeftOut, "It clashes")
	l.b.Took(ctx, "basket", "one", []string{"a", "b"}) // a loop back inside the same run: try 2
	if rel := l.one(); rel.IntProp("tries") != 2 || l.parts(rel) != "a1 stopped,a2 taken,b1 left_out,b2 taken" {
		t.Fatalf("in-run retry should count as try 2 and keep try 1: %v, %s", rel.Props, l.parts(rel))
	}
	l.b.Left(ctx, "one", []string{"b"}, domain.PartLeftOut, "It clashes")
	commit := l.tag("v1.0.1", "One thing")
	l.b.Pushing(ctx, "one", "v1.0.1", commit)
	l.set("queue_entry", "a", map[string]any{"sendingAt": "2026-12-27T12:00:00Z"})
	l.b.Pushed(ctx, "one", "shop", "v1.0.1", commit, "v1.0.1: One thing")

	l.set("run", "one", map[string]any{"status": "cancelled", "goesOnAs": "two"})
	l.run("two", map[string]any{"goesOnFrom": "one"})
	l.set("queue_entry", "a", map[string]any{"runId": "two", "sendingAt": nil})
	l.b.Took(ctx, "basket", "two", []string{"a", "b"})
	l.set("run", "two", map[string]any{"status": "failed"})
	l.settle()
	if rel := l.one(); rel.StringProp("state") != domain.ReleaseOut || rel.IntProp("tries") != 2 || l.parts(rel) != "a1 stopped,a2 went_out,b1 left_out,b2 left_out" {
		t.Errorf("%v, %s", rel.Props, l.parts(rel))
	}
}

// TestInRunRetryAfterSendBackCountsBothTries verifies that sending a branch back and looping to out-take
// inside the same run counts as 2 tries and preserves try 1's went_back part alongside try 2's went_out part.
func TestInRunRetryAfterSendBackCountsBothTries(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.entry("b", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a", "b"})
	l.b.Numbered(ctx, "one", "v1.0.2")
	l.b.Left(ctx, "one", []string{"b"}, domain.PartWentBack, "The test fails with it")
	l.b.Took(ctx, "basket", "one", []string{"a"})
	commit := l.tag("v1.0.2", "Good branch")
	l.b.Pushing(ctx, "one", "v1.0.2", commit)
	l.set("queue_entry", "a", map[string]any{"sendingAt": "2026-12-27T12:00:00Z"})
	l.b.Pushed(ctx, "one", "shop", "v1.0.2", commit, "v1.0.2: Good branch")
	rel := l.one()
	if rel.IntProp("tries") != 2 || l.parts(rel) != "a1 stopped,a2 went_out,b1 went_back" {
		t.Fatalf("got tries=%d parts=%s", rel.IntProp("tries"), l.parts(rel))
	}
}

// TestInRunTestRetryWithoutSecondTakeCountsTries verifies that a test retrying inside a run without
// calling queue.take again (e.g. flake or news retry) still records tries: 2 when pushed.
func TestInRunTestRetryWithoutSecondTakeCountsTries(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", map[string]any{"steps": testedSteps(), "stepLogs": ran(1, 1, 2)})
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	commit := l.tag("v1.0.3", "Flake retried")
	l.b.Pushing(ctx, "one", "v1.0.3", commit)
	l.set("queue_entry", "a", map[string]any{"sendingAt": "2026-12-27T12:00:00Z"})
	l.b.Pushed(ctx, "one", "shop", "v1.0.3", commit, "v1.0.3: Flake retried")
	rel := l.one()
	if rel.IntProp("tries") != 2 || l.parts(rel) != "a2 went_out" {
		t.Fatalf("got tries=%d parts=%s", rel.IntProp("tries"), l.parts(rel))
	}
	// Counted again, and read again after a start, it stays the same.
	for range 2 {
		if err := l.b.countRetries(ctx, l.one()); err != nil {
			t.Fatal(err)
		}
	}
	if rel := l.one(); rel.IntProp("tries") != 2 || l.parts(rel) != "a2 went_out" {
		t.Fatalf("counted twice: tries=%d parts=%s", rel.IntProp("tries"), l.parts(rel))
	}
}

// testedSteps are those of steps, with a test and what looks for the branch to blame.
func testedSteps() []any {
	return append(steps(),
		map[string]any{"id": "test", "name": "test", "kind": "shell", "answers": map[string]any{"failed": map[string]any{"go": "on", "to": "find"}}},
		map[string]any{"id": "find", "name": "find", "kind": "record", "action": "branch.find_breaking"})
}

// ran is how often a run took, merged and tested.
func ran(take, merge, test int) []any {
	log := func(id string, n int) any {
		return map[string]any{"id": id, "name": id, "status": "passed", "attempts": n}
	}
	return []any{log("take", take), log("merge", merge), log("test", test)}
}

// A restart cuts off a release, and the run that goes on tests twice. The release has the ID of the run
// before it still. An earlier run with two tests keeps its two tries.
func TestRetriesCountAcrossRunsAndRestarts(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("early", map[string]any{"steps": testedSteps(), "stepLogs": ran(1, 1, 2)})
	l.entry("a", "early", domain.EntryTaken)
	l.b.Took(ctx, "basket", "early", []string{"a"})
	l.set("run", "early", map[string]any{"status": "failed"})
	l.settle()
	if rel := l.one(); rel.IntProp("tries") != 2 {
		t.Fatalf("the first run made %d tries, want 2", rel.IntProp("tries"))
	}
	l.run("cut", map[string]any{"steps": testedSteps(), "stepLogs": ran(1, 1, 0)})
	l.b.Took(ctx, "basket", "cut", []string{"a"})
	l.run("on", map[string]any{"steps": testedSteps(), "stepLogs": ran(1, 1, 2), "goesOnFrom": "cut"})
	l.set("run", "cut", map[string]any{"status": "cancelled", "goesOnAs": "on"})
	if rel := l.one(); rel.StringProp("runId") != "cut" {
		t.Fatalf("it is of %s already, so this checks nothing", rel.StringProp("runId"))
	}
	for range 2 {
		if err := l.b.countRetries(ctx, l.one()); err != nil {
			t.Fatal(err)
		}
		if rel := l.one(); rel.IntProp("tries") != 4 || l.parts(rel) != "a1 stopped,a4 taken" {
			t.Fatalf("tries=%d parts=%s", rel.IntProp("tries"), l.parts(rel))
		}
	}
}

// After the only branch went back the run takes again and finds nothing. That is no try.
func TestATakeThatFindsNothingIsNoTry(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", map[string]any{"steps": testedSteps(), "stepLogs": ran(2, 1, 1)})
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	l.b.Left(ctx, "one", []string{"a"}, domain.PartWentBack, "The test fails with it")
	l.set("run", "one", map[string]any{"status": "passed"})
	l.settle()
	if rel := l.one(); rel.IntProp("tries") != 1 || l.parts(rel) != "a1 went_back" {
		t.Errorf("tries=%d parts=%s", rel.IntProp("tries"), l.parts(rel))
	}
}

func TestShellReleaseTracksTheQueueAndOnlyShipsAfterPush(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "release", "pipelines.json"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.ParsePipelineFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	var records []domain.Record
	for _, pipe := range file.Pipelines {
		if pipe.Ref.ID != "release-what-is-ready" {
			continue
		}
		for _, id := range pipe.Steps {
			records = append(records, domain.Record{Kind: "step", ID: id, Props: file.Described[id].Props})
		}
	}
	plan := pipeline.StepSpecs(records)
	prep, ship := shellRelease(plan)
	if prep != "out-prep" || ship != "out-ship" {
		t.Fatalf("release contract: %q %q", prep, ship)
	}
	l.run("one", map[string]any{"steps": plan})
	l.b.Took(ctx, "basket", "one", nil)
	if len(l.all(kindRelease)) != 0 {
		t.Fatal("empty take opened a release")
	}
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	run := l.all("run")[0]
	if run.StringProp("branch") != "fix/a" || run.StringProp("releaseId") != l.one().ID {
		t.Fatal(run.Props)
	}
	index := func(id string) int {
		return slices.IndexFunc(plan, func(s pipeline.StepSpec) bool { return s.ID == id })
	}
	prepared := "fetching\n" + `{"tag":"v1.0.1","base":"base","merged":["fix/a"],"commit":"before-news"}`
	l.b.StepPassed(ctx, "one", plan, index(prep), prepared)
	if rel := l.one(); rel.Title() != "v1.0.1: About a" || rel.StringProp("state") != domain.ReleaseAtWork || rel.StringProp("base") != "base" {
		t.Fatal(rel.Props)
	}
	logs := []pipeline.StepResult{{ID: prep, Status: "passed", Output: prepared}, {ID: ship, Status: "running"}}
	l.set("run", "one", map[string]any{"stepLogs": logs})
	l.set("queue_entry", "a", map[string]any{"state": domain.EntryDone})
	l.b.Done(ctx, "one", []string{"a"})
	if got := l.parts(l.one()); got != "a1 taken" {
		t.Fatal(got)
	}
	program := filepath.Join(l.dir, "program")
	if err := os.WriteFile(program, []byte("binary"), 0700); err != nil {
		t.Fatal(err)
	}
	shipped := "pushing\n{}\n" + fmt.Sprintf(`{"tag":"v1.0.1","commit":"after-news","program":%q}`, program)
	l.b.StepPassed(ctx, "one", plan, index(ship), shipped)
	logs[1].Status, logs[1].Output = "passed", shipped
	l.set("run", "one", map[string]any{"stepLogs": logs})
	l.b.StepPassed(ctx, "one", plan, index("out-install"), "installed\n"+`{"version":"v1.0.1"}`)
	rel := l.one()
	if rel.StringProp("state") != domain.ReleaseOut || rel.StringProp("tag") != "v1.0.1" || rel.StringProp("commit") != "after-news" || rel.StringProp("installedAt") == "" || l.parts(rel) != "a1 went_out" {
		t.Fatalf("%v %s", rel.Props, l.parts(rel))
	}
}
