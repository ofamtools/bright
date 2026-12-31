package runs

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

var now = time.Date(2026, 12, 26, 15, 0, 0, 0, time.Local)

// store is the little of a snapshot that the page reads.
type store struct {
	page.Snapshot
	recs    map[string][]domain.Record
	results map[string][]page.StepResult
	busy    []string
	search  string
	mode    string
	off     string // a setting that is off
}

func (store) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (store) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d *store) Now() time.Time { return now }
func (d *store) Epoch() int64   { return 1 }
func (d *store) Version() int64 { return 1 }
func (d *store) Search() string { return d.search }
func (d *store) Record(ref domain.Ref) (domain.Record, bool) {
	i := slices.IndexFunc(d.recs[ref.Kind], func(r domain.Record) bool { return r.ID == ref.ID })
	if i < 0 {
		return domain.Record{}, false
	}
	return d.recs[ref.Kind][i], true
}
func (d *store) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), d.mode)
}
func (d *store) PaneAlive(string) bool              { return false }
func (d *store) TaskTree() []domain.Record          { return d.recs["task"] }
func (d *store) TaskTitle(id string) string         { return "Task " + id }
func (d *store) Flag(id string, usual bool) bool    { return usual && id != d.off }
func (d *store) Relations(string) []domain.Relation { return nil }
func (d *store) FollowedRuns() ([]string, bool)     { return d.busy, true }
func (d *store) Records(kind string) iter.Seq[domain.Record] {
	if kind == "pipeline" && d.search != "" { // the app leaves out those that the search does not find
		return slices.Values([]domain.Record(nil))
	}
	return slices.Values(d.recs[kind])
}
func (d *store) StepRecords(domain.Record) []domain.Record { return d.recs["step"] }
func (d *store) Steps(domain.Record) []page.Step {
	var out []page.Step
	for _, r := range d.recs["step"] {
		out = append(out, page.Step{ID: r.ID, Name: r.Title(), Kind: r.StringProp("stepKind"), Harness: r.StringProp("harness"), Expect: r.StringProp("expect")})
	}
	return out
}
func (d *store) Run(r domain.Record) page.RunInfo {
	return page.RunInfo{Task: r.StringProp("taskTitle"), Results: d.results[r.ID]}
}

func (d *store) add(kind, id string, old time.Duration, props map[string]any) {
	d.recs[kind] = append(d.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: now.Add(-old - time.Minute), UpdatedAt: now.Add(-old)})
}

func (d *store) run(id, status string, old time.Duration, summary string, steps ...page.StepResult) {
	d.add("run", id, old, map[string]any{"pipelineId": "p", "taskId": id, "taskTitle": "Work " + id, "status": status, "summary": summary})
	d.results[id] = steps
}

func newStore() *store {
	d := &store{recs: map[string][]domain.Record{}, results: map[string][]page.StepResult{}}
	d.add("pipeline", "p", time.Hour, map[string]any{"title": "Build and check"})
	d.add("step", "build", time.Hour, map[string]any{"title": "1. Build it", "name": "1. Build it", "stepKind": "agent", "harness": "claude", "prompt": "Do {{taskTitle}}"})
	d.add("step", "test", time.Hour, map[string]any{"title": "Test", "name": "Test", "stepKind": "shell", "command": "go test", "loopBackTo": "build", "maxRetries": 9})
	d.add("step", "look", time.Hour, map[string]any{"title": "Look", "name": "Look", "stepKind": "gate", "expect": "APPROVE"})
	return d
}

func newPage(t *testing.T, d *store) (*Page, func(page.Intent) []page.Effect) {
	t.Helper()
	p := Spec().New().(*Page)
	do := func(in page.Intent) []page.Effect { return p.Do(in, d) }
	do(page.Settle{W: 140, H: 40})
	return p, do
}

func screen(p *Page, d *store) string { return screenOf(p, d) }

func screenOf(p *Page, d page.Snapshot) string { return screenAt(p, d, 140, 40) }

func screenAt(p *Page, d page.Snapshot, w, h int) string {
	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, d)
	var out strings.Builder
	for y := range h {
		for x := range w {
			if cell := scr.CellAt(x, y); cell.Rune != 0 {
				out.WriteRune(cell.Rune)
			} else {
				out.WriteByte(' ')
			}
		}
		out.WriteString("\n")
	}
	return out.String()
}

const goTests = "ok\n--- FAIL: TestAge (0.02s)\n    lanes_test.go:41: age is 0\n--- FAIL: TestNight (0.01s)\nFAIL\n"

func TestRunsAreSortedByWhatTheyNeed(t *testing.T) {
	d := newStore()
	step := func(name, kind, status, out string) page.StepResult {
		return page.StepResult{ID: strings.ToLower(name), Name: name, Kind: kind, Status: status, Output: out}
	}
	d.busy = []string{"waits", "slow", "next"}
	d.run("next", "queued", 5*time.Hour, `Waits until "Bring in" is done`, step("Build", "agent", "pending", ""))
	d.run("broken", "failed", time.Minute, "Failed at Test: exit status 1", step("Build", "agent", "passed", "ok"), step("Test", "shell", "failed", goTests))
	d.run("left", "running", time.Hour, "", step("Build", "agent", "running", ""))
	d.run("waits", "needs_input", 50*time.Hour, "Waiting", step("Look", "gate", "needs_input", ""))
	d.run("forgotten", "needs_input", 50*time.Hour, "Waiting", step("Look", "gate", "needs_input", ""))
	d.run("slow", "running", 3*time.Hour, "", step("Test", "shell", "running", ""))
	d.run("good", "passed", time.Hour, "", step("Test", "shell", "passed", "ok"))
	d.run("old", "passed", 40*time.Hour, "", step("Test", "shell", "passed", "ok"))
	d.run("again", "failed", 3*time.Hour, "Failed at Test: exit status 1", step("Test", "shell", "failed", ""))
	d.run("again", "passed", 2*time.Hour, "", step("Test", "shell", "passed", ""))
	d.results["again"] = nil

	p, _ := newPage(t, d)
	got := map[string]string{}
	for _, l := range p.data.rows() {
		if r, ok := l.ofRun(); ok {
			got[r.id()] = string(l.section()) + " | " + r.sentence()
		}
	}
	for id, want := range map[string]string{
		"broken":    "NEEDS YOU | Test: 2 tests fail",
		"left":      "NEEDS YOU | Build: no sign of life for 60 minutes",
		"waits":     "NEEDS YOU | You check it: Look",
		"next":      `AT WORK | Waits 5 hours until "Bring in" is done`,
		"forgotten": "NEEDS YOU | Look: no sign of life for 2 days",
		"slow":      "AT WORK | Test: the command runs",
		"good":      "DONE TODAY | All steps are done",
	} {
		if got[id] != want {
			t.Errorf("%s: %q, want %q", id, got[id], want)
		}
	}
	if n := p.data.count(earlier); n != 2 { // the old one, and the failure that a newer run settled
		t.Errorf("%d earlier runs, want 2", n)
	}
	if out := screen(p, d); !strings.Contains(out, "4 need you · 2 at work · 2 done today") {
		t.Error(out)
	}
	if n := NeedYou(d); n != p.data.count(needsYou) || n != 4 {
		t.Errorf("the number beside the page: %d, want %d", n, p.data.count(needsYou))
	}
	for mode, want := range map[string]int{"substring": 0, "fuzzy": 1, "regex": 0} {
		d.search, d.mode = "wrk brkn", mode
		p.Do(page.Settle{W: 140, H: 40}, d)
		if n := p.data.count(needsYou); n != want {
			t.Errorf("%s: %d runs, want %d", mode, n, want)
		}
		if n := p.data.count(canStart); n != 0 {
			t.Errorf("%s: %d pipelines that it does not find", mode, n)
		}
		if r, _ := p.data.runByID("broken"); r.pipeline() != "Build and check" {
			t.Errorf("%s: the pipeline of a run is %q", mode, r.pipeline())
		}
	}
}

// The owner did not stop a run that a restart of Mabuchii cut off.
func TestARunThatARestartCutOffSaysSo(t *testing.T) {
	d := newStore()
	at := page.StepResult{Name: "Test", Kind: "shell", Status: "cancelled"}
	d.run("mine", "cancelled", time.Hour, "Stopped", at)
	d.run("cut", "cancelled", time.Hour, "A restart cut it off. It goes on as the run run-5", at)
	d.recs["run"][1].Props["goesOnAs"] = "run-5"
	d.run("child", "cancelled", time.Hour, "A restart cut it off. The run run-4 that started it begins again, and starts it anew", at)
	p, _ := newPage(t, d)
	for id, want := range map[string][2]string{
		"mine":  {"You stopped it at Test", "you stopped it at step 1 of 1"},
		"cut":   {"Mabuchii restarted at Test. It goes on in a new run", "a restart cut it off at step 1 of 1"},
		"child": {"Mabuchii restarted at Test. The run that started it starts it anew", "a restart cut it off at step 1 of 1"},
	} {
		if r, ok := p.data.runByID(id); !ok || r.sentence() != want[0] || r.standing() != want[1] {
			t.Errorf("%s: %q, %q", id, r.sentence(), r.standing())
		}
	}
}

// Nor one that waited for its turn until a newer run took its place.
func TestARunThatANewerOneReplacedSaysSo(t *testing.T) {
	d := newStore()
	at := page.StepResult{Name: "Test", Kind: "shell", Status: "pending"}
	d.run("fresh", "queued", time.Minute, "", at)
	d.recs["run"][0].Props["title"] = "Build and check · Work fresh"
	for _, id := range []string{"old", "orphan"} {
		d.run(id, "cancelled", time.Hour, "Whatever it says", at)
	}
	d.recs["run"][1].Props["replacedById"] = "fresh"
	d.recs["run"][2].Props["replacedById"] = "deleted"
	p, _ := newPage(t, d)
	for id, want := range map[string]string{
		"old":    "A newer run took its place: Build and check · Work fresh",
		"orphan": "A newer run took its place",
	} {
		if r, ok := p.data.runByID(id); !ok || r.sentence() != want || r.standing() != "a newer run took its place" {
			t.Errorf("%s: %q, %q", id, r.sentence(), r.standing())
		}
	}
}

func TestWhyARunStopped(t *testing.T) {
	step := page.StepResult{Name: "Test", Kind: "shell", Status: "failed"}
	for _, c := range []struct{ summary, output, brief string }{
		{"Failed at Test: exit status 1", goTests, "2 tests fail"},
		{"Failed at Test: exit status 1", "a/b.go:3:4: undefined: x\n", "1 mistake in the code"},
		{"Failed at Test: exit status 3", "begin\nno such branch\n", "no such branch"},
		{"Failed at Test: exit status 2", "", "the command ended with error 2"},
		{`Failed at Test: gate failed: expected "PASS" in prior output`, "", "“PASS” is not in what came out before"},
		{"Failed at Test: requireCleanTree: working tree is not clean", "", "some changes are not committed"},
	} {
		if got := whyFailed(step, c.summary, c.output); got.brief() != c.brief || len(got.full()) == 0 {
			t.Errorf("%s: %q %q", c.summary, got.brief(), got.full())
		}
	}
	text := strings.Join(whyFailed(step, "Failed at Test: exit status 1", goTests).full(), "\n")
	if text != "2 tests fail:\n✗ TestAge\n  age is 0\n✗ TestNight" {
		t.Error(text)
	}
}

func TestARunOffersOnlyWhatCanBeDone(t *testing.T) {
	d := newStore()
	d.busy = []string{"waits"}
	d.run("waits", "needs_input", time.Hour, "Waiting", page.StepResult{ID: "look", Name: "Look", Kind: "gate", Status: "needs_input"})
	d.recs["run"][0].Props["branch"] = "fix/doors"
	p, do := newPage(t, d)
	do(page.Command{Name: "activate"})
	for command, action := range map[string]string{"activate": "pipeline.advance", "stop": "pipeline.cancel"} {
		got := do(page.Command{Name: command})
		if len(got) != 1 {
			t.Fatalf("%s: %v", command, got)
		}
		q, ok := got[0].(page.Confirm)
		run, _ := q.Then.(page.Run)
		if !ok || run.Action != action || run.Args["runId"] != "waits" || !strings.Contains(q.Target, "Build and check") || !strings.Contains(q.Target, "Work waits") || q.Detail != "fix/doors" || !strings.Contains(q.Body, "Look") {
			t.Errorf("%s: %+v", command, got)
		}
	}
	if _, ok := do(page.Command{Name: "note"})[0].(page.Prompt); !ok {
		t.Error("note should prompt directly")
	}
	d.off = "pipelines.confirm_actions"
	if got := do(page.Command{Name: "activate"}); fmt.Sprint(got) != fmt.Sprint([]page.Effect{page.Run{Action: "pipeline.advance", Args: map[string]any{"runId": "waits"}}}) {
		t.Errorf("enter on the first choice: %v", got)
	}
	d.busy, p.stamp = nil, ""
	do(page.Settle{W: 140, H: 40})
	r, _ := p.onRun()
	var names []string
	for _, c := range r.choices() {
		names = append(names, c.label())
	}
	if want := []string{"Run it again", "Put it away"}; !slices.Equal(names, want) {
		t.Errorf("a run that nobody follows: %v, want %v", names, want)
	}
	if got := do(page.Command{Name: "stop"}); len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]), "Nothing runs here") {
		t.Errorf("x on it: %v", got)
	}
}

func TestChangeAPipeline(t *testing.T) {
	d := newStore()
	p, do := newPage(t, d)
	do(page.Command{Name: "activate"})
	out := screen(p, d)
	for _, want := range []string{
		"Claude does “Build it”.", "(back to “Build it” if it fails, at most 5 times).", "Then you check “Look”.",
	} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Errorf("%q is not in\n%s", want, out)
		}
	}
	for _, word := range []string{"gate", "harness", "{{", "stepKind"} {
		if strings.Contains(out, word) {
			t.Errorf("%q is on the screen", word)
		}
	}
	do(page.Command{Name: "focus"}) // nothing on the right of the pipeline's own rows
	do(page.Select{Index: 3})       // the test step
	do(page.Command{Name: "activate"})
	at := slices.IndexFunc(p.edit.settings(), func(s setting) bool { return s.id() == "fails" })
	do(page.Select{Index: at})
	do(page.Column{Step: -1})
	saved := do(page.Command{Name: "space"})
	want := page.Patch{Ref: domain.Ref{Kind: "step", ID: "test"}, Props: map[string]any{"loopBackTo": "test"}, Status: true, Action: "patch"}
	if len(saved) != 1 || fmt.Sprint(saved[0]) != fmt.Sprint(want) {
		t.Errorf("do it again: %v", saved)
	}
	if clicked := do(page.Click{Kind: "setting", Index: at, Sub: 2}); fmt.Sprint(clicked) != fmt.Sprint(saved) {
		t.Errorf("a click on it: %v", clicked)
	}
	undone := do(page.Command{Name: "undo"})
	if back := (page.Patch{Ref: want.Ref, Props: map[string]any{"loopBackTo": "build"}}); fmt.Sprint(undone[0]) != fmt.Sprint(back) {
		t.Errorf("u: %v", undone)
	}
	if text := "Do {{taskTitle}} in {{own}}"; stored(shown(text)) != text || strings.Contains(shown(text), "{") {
		t.Errorf("the blanks do not come back: %q", shown(text))
	}
}

func TestAVersionIsOneRow(t *testing.T) {
	d := newStore()
	passed := page.StepResult{ID: "test", Name: "Test", Kind: "shell", Status: "passed", Output: `{"id":"run-1"}`, Started: now.Add(-time.Hour)}
	run := func(id, status string, props map[string]any) {
		d.run(id, status, time.Hour, "", passed)
		r := d.recs["run"][len(d.recs["run"])-1]
		delete(r.Props, "taskTitle")
		for name, v := range props {
			r.Props[name] = v
		}
	}
	d.add("queue", "q", time.Hour, map[string]any{"repoId": "bright"})
	d.add("queue_entry", "e1", 2*time.Hour, map[string]any{"title": "Night mode", "queueId": "q", "state": "done"})
	d.add("queue_entry", "e2", 2*time.Hour, map[string]any{"title": "Needs a word", "queueId": "q", "state": "waits_for_you", "reason": "it changes a locked file"})
	d.add("queue_entry", "e3", 2*time.Hour, map[string]any{"title": "Is repaired", "queueId": "q", "state": "given_back", "reason": "a test failed"})
	d.add("release", "r1", time.Hour, map[string]any{"version": "v1.2.0", "tag": "v1.2.0", "summary": "Night comes", "state": "out", "tries": 2, "repoId": "bright", "madeBy": "queue", "releasedAt": now.Add(-time.Hour).Format(time.RFC3339)})
	d.add("release_part", "p1", time.Hour, map[string]any{"title": "Night mode", "releaseId": "r1", "entryId": "e1", "runId": "try", "try": 2, "outcome": "went_out"})
	run("ready", "passed", map[string]any{"values": map[string]any{"entryId": "e1"}})
	run("cut", "interrupted", map[string]any{"releaseId": "r1", "goesOnAs": "try"})
	run("try", "passed", map[string]any{"releaseId": "r1", "goesOnFrom": "cut"})
	run("install", "passed", map[string]any{"values": map[string]any{"tag": "v1.2.0"}})
	run("other", "passed", nil)
	d.recs["release_part"][0].CreatedAt = now

	p, do := newPage(t, d)
	got := screen(p, d)
	if n := strings.Count(got, "Build and check"); n != 2 { // the other run, and the pipeline to start
		t.Errorf("%d rows for runs, want only the one that belongs to nothing:\n%s", n, got)
	}
	for _, want := range []string{"NEEDS YOU  1", "Waits for you: it changes", "v1.2.0", "Night comes", "Out at the 2nd try"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if n := NeedYou(d); n != 1 {
		t.Errorf("%d need you beside the name of the page, want 1", n)
	}

	do(page.Show{Record: d.recs["release"][0]})
	do(page.Command{Name: "space"})
	got = screen(p, d)
	for _, want := range []string{"Make ready", "2nd try", "went on", "Night mode"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q inside the version:\n%s", want, got)
		}
	}
	if strings.Contains(got, "stopped") || strings.Contains(got, "run-1") {
		t.Errorf("the run that was cut has a row, or data is shown:\n%s", got)
	}

	d.off = domain.PipelinesGroupSetting
	p, _ = newPage(t, d)
	if got = screen(p, d); strings.Contains(got, "v1.2.0") || strings.Contains(got, "Night comes") || strings.Count(got, "Build and check") != 6 {
		t.Errorf("grouping is off, and it is not a row for each run:\n%s", got)
	}
}

// dotted is a store in which every record has one dot.
type dotted struct{ *store }

func (dotted) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return []domain.DotSpec{{Kind: "pr", Glyph: "⌥", Color: "pink"}}, render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}
}

func TestAVersionKeepsItsLabelAndNameBesideItsDots(t *testing.T) {
	d := newStore()
	d.add("release", "r1", time.Hour, map[string]any{"version": "v1.2.0", "tag": "v1.2.0", "summary": strings.Repeat("Night comes ", 9), "state": "out", "repoId": "bright", "madeBy": "queue", "releasedAt": now.Add(-time.Hour).Format(time.RFC3339)})
	d.run("try", "passed", time.Hour, "", page.StepResult{ID: "test", Name: "Test", Status: "passed"})
	d.recs["run"][0].Props["releaseId"] = "r1"
	p, _ := newPage(t, d)
	got := screenOf(p, dotted{d})
	for row := range strings.Lines(got) {
		if label, name, dot := strings.Index(row, "v1.2.0"), strings.Index(row, "Night comes"), strings.Index(row, "⌥"); label >= 0 && label < name && name < dot {
			return
		}
	}
	t.Errorf("no row with the label, the name and the dot:\n%s", got)
}

func TestAKeyOnAVersionNeverMeansAnotherOne(t *testing.T) {
	d := newStore()
	d.busy = []string{"live", "next"}
	add := func(id, version, state, runID, status string) {
		d.add("release", id, time.Hour, map[string]any{"version": version, "state": state, "repoId": "bright", "releasedAt": now.Add(-time.Hour).Format(time.RFC3339)})
		d.run(runID, status, time.Minute, "", page.StepResult{ID: "test", Name: "Test", Kind: "shell", Status: "pending"})
		d.recs["run"][len(d.recs["run"])-1].Props["releaseId"] = id
	}
	add("r1", "v1.1.0", "out", "over", "passed")
	add("r2", "v1.2.0", "at_work", "live", "running")
	add("r3", "v1.3.0", "out", "next", "queued") // its install waits for its turn
	p, do := newPage(t, d)

	do(page.Show{Record: d.recs["release"][0]})
	for _, key := range []string{"stop", "pause", "resume", "yes", "agent"} {
		if got := do(page.Command{Name: key}); fmt.Sprint(got) != fmt.Sprint(say("Nothing runs here any more")) {
			t.Errorf("%s on a version that is out: %v", key, got)
		}
	}
	do(page.Show{Record: d.recs["release"][1]})
	if got := do(page.Command{Name: "stop"}); len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]), "runId:live") {
		t.Errorf("x on the version at work: %v", got)
	}
	if n := p.data.count(atWork); n != 2 {
		t.Errorf("%d at work, want the running one and the one that waits for its turn", n)
	}
}

func TestAtWorkOrderStaysStableAcrossUpdates(t *testing.T) {
	d := newStore()
	d.busy = []string{"first", "second", "third"}
	step := page.StepResult{ID: "build", Name: "Build", Kind: "agent", Status: "running"}
	d.run("first", "running", 30*time.Minute, "", step)
	d.run("second", "running", 20*time.Minute, "", step)
	d.run("third", "running", 10*time.Minute, "", step)

	atWorkIDs := func(p *Page) []string {
		var ids []string
		for _, l := range p.data.rows() {
			if l.section() == atWork {
				if r, ok := l.ofRun(); ok {
					ids = append(ids, r.id())
				}
			}
		}
		return ids
	}

	p, do := newPage(t, d)
	want := []string{"first", "second", "third"}
	if got := atWorkIDs(p); !slices.Equal(got, want) {
		t.Fatalf("initial at work order = %v, want %v", got, want)
	}

	// Simulate volatile output updates rewriting UpdatedAt on the oldest and newest runs.
	d.recs["run"][0].UpdatedAt = now.Add(-1 * time.Second)
	d.recs["run"][2].UpdatedAt = now
	p.stamp = ""
	do(page.Settle{W: 140, H: 40})
	if got := atWorkIDs(p); !slices.Equal(got, want) {
		t.Fatalf("at work order jumped after UpdatedAt tick = %v, want %v", got, want)
	}

	// Opting out via ui.runs_stable_pane_order=false restores most-recently-updated ordering.
	d.off = stableAtWorkSetting
	p.stamp = ""
	do(page.Settle{W: 140, H: 40})
	if got := atWorkIDs(p); !slices.Equal(got, []string{"third", "first", "second"}) {
		t.Fatalf("opt-out at work order = %v, want [third first second]", got)
	}
}

func TestDirectStartsConfirmButTaskPickerAlreadyAsks(t *testing.T) {
	for _, kind := range []string{"fixed", "again", "picker"} {
		d := newStore()
		if kind == "fixed" {
			d.recs["pipeline"][0].Props["taskId"] = "door"
		}
		if kind == "again" {
			d.run("door", "passed", time.Minute, "", page.StepResult{Name: "Check", Status: "passed"})
		}
		_, do := newPage(t, d)
		if kind == "again" {
			do(page.Reveal{Record: d.recs["run"][0]})
		}
		got := do(page.Command{Name: "again"})
		if len(got) != 1 {
			t.Fatalf("%s: %v", kind, got)
		}
		if kind == "picker" {
			pick, ok := got[0].(page.Pick)
			if !ok {
				t.Fatalf("expected picker, got %v", got)
			}
			got = do(page.Command{Name: pick.Arg, Arg: "door"})
		} else {
			q, ok := got[0].(page.Confirm)
			if !ok || q.Target != "Build and check" || !strings.Contains(q.Body, "Task door") {
				t.Fatalf("%s: %+v", kind, got)
			}
			got = []page.Effect{q.Then}
		}
		start, ok := got[0].(page.Bound)
		if !ok || start.Action != "pipeline.run" || start.Args["id"] != "p" || (kind == "fixed" && start.Args["taskId"] != nil) || (kind != "fixed" && start.Args["taskId"] != "door") {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}

func TestMinorModeGuardsAndEscReturnFromSubViews(t *testing.T) {
	if Spec().KeysFirst {
		t.Fatal("runs Spec must not set KeysFirst")
	}
	d := newStore()
	d.run("door", "passed", time.Minute, "", page.StepResult{Name: "Check", Status: "passed"})
	p, do := newPage(t, d)

	f := p.Facts(d)
	if f.Guards["runsActive"] != "true" || f.Guards["runsView"] != viewList || f.Extra["nestedNav"] != "" {
		t.Fatalf("list facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	do(page.Command{Name: "change"})
	f = p.Facts(d)
	if f.Guards["runsView"] != viewChange || f.Guards["runsFocus"] != "steps" || f.Extra["nestedNav"] != "true" {
		t.Fatalf("change facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	do(page.Command{Name: "esc"})
	if got := p.Facts(d).Guards["runsView"]; got != viewList {
		t.Fatalf("after esc from change view, runsView = %q, want %q", got, viewList)
	}
}

func TestRunsFactsExposeFocusedStepRecord(t *testing.T) {
	d := newStore()
	d.recs["step"] = []domain.Record{{
		Kind: "step", ID: "s-check",
		Props: map[string]any{"name": "Check", "stepKind": "shell", "command": "go test ./..."},
	}}
	d.run("door", "passed", time.Minute, "", page.StepResult{ID: "s-check", Name: "Check", Kind: "shell", Status: "passed", DurationMs: 500})
	p, do := newPage(t, d)

	// Open run detail view: left side focuses step 0 -> exposes step:s-check record.
	do(page.Command{Name: "activate"})
	f := p.Facts(d)
	if f.Extra["view"] != viewRun || !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "step", ID: "s-check"}) {
		t.Fatalf("viewRun step focus = %v (has=%v) extra=%v, want step:s-check", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
	if f.Focused.StringProp("status") != "passed" || f.Focused.StringProp("command") != "go test ./..." {
		t.Fatalf("step props = %v", f.Focused.Props)
	}

	// Back to list view, expand the run to show step rows, select the step row -> exposes step:s-check.
	do(page.Command{Name: "esc"})
	do(page.Column{Step: 1})
	do(page.Select{Index: 1})
	f = p.Facts(d)
	if !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "step", ID: "s-check"}) {
		t.Fatalf("expanded list step focus = %v (has=%v), want step:s-check", f.Focused.Ref(), f.HasFocused)
	}
}
