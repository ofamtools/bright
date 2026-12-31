package onerelease

import (
	"encoding/json"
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
	search string
	alive  string // the pane that is open
	recs   map[string][]domain.Record
	runs   map[string][]page.StepResult
}

func (d *store) Now() time.Time               { return now }
func (d *store) Epoch() int64                 { return 1 }
func (d *store) Version() int64               { return 1 }
func (d *store) Search() string               { return d.search }
func (d *store) Flag(string, bool) bool       { return true }
func (d *store) Starred(domain.Record) bool   { return false }
func (d *store) PaneAlive(id string) bool     { return id != "" && id == d.alive }
func (d *store) Schemas() []domain.NounSchema { return nil }
func (d *store) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}
func (d *store) Records(kind string) iter.Seq[domain.Record] { return slices.Values(d.recs[kind]) }
func (d *store) Find(kind, _ string) []domain.Record         { return d.recs[kind] }
func (d *store) Record(ref domain.Ref) (domain.Record, bool) {
	i := slices.IndexFunc(d.recs[ref.Kind], func(r domain.Record) bool { return r.ID == ref.ID })
	if i < 0 {
		return domain.Record{}, false
	}
	return d.recs[ref.Kind][i], true
}
func (d *store) Run(run domain.Record) page.RunInfo { return page.RunInfo{Results: d.runs[run.ID]} }

func (d *store) add(kind, id string, old time.Duration, props map[string]any) {
	d.recs[kind] = append(d.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: now.Add(-old), UpdatedAt: now.Add(-old)})
}

func newStore() *store {
	d := &store{recs: map[string][]domain.Record{}, runs: map[string][]page.StepResult{}}
	d.add("repo", "one", time.Hour, map[string]any{"title": "first-repo"})
	d.add("queue", "q", time.Hour, map[string]any{"repoId": "one"})
	d.add("queue_entry", "red", time.Hour, map[string]any{"title": "Red buttons", "branch": "red", "queueId": "q", "state": "waits_for_you", "reason": "it changes a locked file"})
	d.add("queue_entry", "wave", time.Hour, map[string]any{"title": "Big wave", "branch": "wave", "queueId": "q", "state": "taken"})
	rel := func(id, state string, old time.Duration, more map[string]any) {
		more["version"], more["state"], more["repoId"], more["madeBy"] = id, state, "one", "queue"
		if state == "out" {
			more["releasedAt"] = now.Add(-old).Format(time.RFC3339)
		}
		d.add("release", id, old, more)
	}
	rel("v1.3.0", "at_work", time.Minute, map[string]any{"summary": "Waves", "tries": 1, "runId": "third", "news": "- Waves roll", "brings": "new setting · Waves · ui.waves · on"})
	rel("v1.2.0", "out", 2*time.Hour, map[string]any{"summary": "Night comes", "tries": 2, "runId": "second"})
	rel("v1.1.0", "out", 50*time.Hour, map[string]any{"summary": "Long ago", "madeBy": "tag"})
	d.add("change", "c-1", time.Hour, map[string]any{"title": "Nights are dark", "version": "v1.2.0", "releaseId": "v1.2.0", "state": "seen"})
	d.add("lane", "l", time.Hour, map[string]any{"title": "The sky", "laneStatus": "merged"})
	d.add("release_part", "p1", 2*time.Hour, map[string]any{"title": "Night mode", "releaseId": "v1.2.0", "try": 2, "outcome": "went_out", "runId": "second", "laneId": "l", "taskId": "gone"})
	d.add("release_part", "p2", 3*time.Hour, map[string]any{"title": "Red buttons", "branch": "red", "entryId": "red", "releaseId": "v1.2.0", "try": 1, "outcome": "stopped", "reason": `The try failed at "Which"`, "runId": "first"})
	d.add("release_part", "p3", time.Minute, map[string]any{"title": "Big wave", "branch": "wave", "entryId": "wave", "releaseId": "v1.3.0", "try": 1, "outcome": "taken", "runId": "third"})
	d.add("run", "first", 3*time.Hour, map[string]any{"status": "failed"})
	d.add("run", "second", 2*time.Hour, map[string]any{"status": "passed"})
	d.add("run", "third", time.Minute, map[string]any{"status": "running"})
	d.runs["first"] = []page.StepResult{{ID: "a", Name: "Which", Status: "failed", Output: `{"breaking":[],"failsOn":{"name":"origin/main"}}`}}
	d.runs["third"] = []page.StepResult{
		{ID: "a", Name: "1. Take what is ready", Status: "passed", Output: `{"answer":"1 branch"}`, DurationMs: 1000},
		{ID: "b", Name: "2. The full test", Status: "running", DurationMs: 120_000},
		{ID: "c", Name: "3. Push it", Status: "pending"},
	}
	return d
}

type tester struct {
	t *testing.T
	d *store
	p *Page
}

func open(t *testing.T, id string) tester {
	x := tester{t, newStore(), Spec().New().(*Page)}
	x.do(page.Settle{W: 140, H: 44})
	rec, _ := x.d.Record(domain.Ref{Kind: "release", ID: id})
	x.do(page.Reveal{Record: rec})
	return x
}

func (x tester) do(in page.Intent) []page.Effect { return x.p.Do(in, x.d) }

func (x tester) screen() string {
	scr := render.NewScreen(140, 44)
	x.p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 44}, Palette: render.DefaultPalette(), Live: true}, x.d)
	var out strings.Builder
	for y := range 44 {
		for at := range 140 {
			if cell := scr.CellAt(at, y); cell.Rune != 0 {
				out.WriteRune(cell.Rune)
			} else {
				out.WriteByte(' ')
			}
		}
		out.WriteString("\n")
	}
	return out.String()
}

func (x tester) line(text string) string {
	x.t.Helper()
	all := x.screen()
	for line := range strings.Lines(all) {
		if strings.Contains(line, text) {
			return line
		}
	}
	x.t.Fatalf("no line with %q:\n%s", text, all)
	return ""
}

// onto puts the cursor on the row with a text, and enter says what that opens.
func (x tester) enter(text string) page.Effect {
	x.t.Helper()
	for i := range 60 {
		x.do(page.Select{Index: i})
		if strings.Contains(x.line("▌"), text) {
			return x.do(page.Command{Name: "open"})[0]
		}
	}
	x.t.Fatalf("no row %q:\n%s", text, x.screen())
	return nil
}

func column(line, text string) int {
	before, _, _ := strings.Cut(line, text)
	return len([]rune(before))
}

func TestAReleaseSaysWhatBecameOfEachBranch(t *testing.T) {
	x := open(t, "v1.2.0")
	if row := x.line("DID NOT GO OUT"); !strings.Contains(row, "it is not to blame: a test fails on main too") {
		t.Errorf("the reason comes from what the run found: %s", row)
	}
	out, left, try := x.line("Night mode"), x.line("Red buttons"), x.line("1st  ")
	at := column(out, "with the 2nd try")
	if at != column(left, "waits for you") || at != column(try, "1 branch: a test fails on main too") {
		t.Errorf("all sections have the same edges:\n%s%s%s", out, left, try)
	}
	for text, want := range map[string]domain.Ref{
		"Red buttons": {Kind: "queue_entry", ID: "red"}, "Night mode": {Kind: "release_part", ID: "p1"}, "The sky": {Kind: "lane", ID: "l"},
		"1st  ": {Kind: "run", ID: "first"}, "Nights are dark": {Kind: "change", ID: "c-1"},
	} {
		if got, _ := x.enter(text).(page.Open); got.Ref != want {
			t.Errorf("enter on %q opens %v, not %v", text, got.Ref, want)
		}
	}
	if strings.Contains(x.screen(), "Task") {
		t.Error("a task that is gone has no row")
	}
}

func TestAReleaseAtWorkShowsItsStepsAndNoLinksToWhatIsNotHere(t *testing.T) {
	x := open(t, "v1.3.0")
	for text, want := range map[string]string{
		"at work · 1st try": "Waves", "1 of 3": "The full test: 2 minutes", "Take what is ready": "1 branch", "Push it": "next",
		"Big wave": "●", "Red buttons": "it changes a locked file", "Waves roll": "·",
	} {
		if row := x.line(text); !strings.Contains(row, want) {
			t.Errorf("%q stands with %q: %s", text, want, row)
		}
	}
	if said, _ := x.enter("comes with v1.3.0").(page.Status); !strings.Contains(said.Text, "Waves comes with v1.3.0") {
		t.Errorf("a setting that is not here yet opens nothing: %q", said.Text)
	}
	if said, ok := x.enter("Waves roll").(page.Status); !ok {
		t.Errorf("a line of news that is not here yet opens nothing: %v", said)
	}
}

func TestTheKeysOfAReleaseAtWorkReachItsRunAndTheBranchesThatStayOut(t *testing.T) {
	x := open(t, "v1.3.0")
	x.d.runs["third"][1].Pane, x.d.alive = "pane-1", "pane-1"
	if to, _ := x.do(page.Command{Name: "agent"})[0].(page.Bound); to.Action != "pipeline.open_pane" || to.Args["runId"] != "third" {
		t.Errorf("v opens the agent of its own run: %v", to)
	}
	for text, id := range map[string]string{"Red buttons": "red", "Big wave": "wave"} {
		x.enter(text)
		if back := x.p.Facts(x.d).Extra["back"]; back != "true" || !strings.Contains(x.screen(), "b give it back") {
			t.Errorf("%q can be given back: %q", text, back)
		}
		if ask, _ := x.do(page.Command{Name: "give_back"})[0].(page.Prompt); ask.Action != "queue.give_back" || ask.Args["id"] != id {
			t.Errorf("b on %q gives back %v", text, ask.Args)
		}
	}
}

func TestASearchThatFindsNothingLeavesTheProgressInSight(t *testing.T) {
	x := open(t, "v1.3.0")
	bar := x.line("1 of 3")
	x.d.search = "zebra"
	x.do(page.Settle{W: 140, H: 44})
	if got := x.line("1 of 3"); got != bar {
		t.Errorf("the progress is\n%snot\n%s", got, bar)
	}
	x.line("Nothing in it has “zebra” in its name")
}

func TestTheOlderReleaseOpensAndComesBackAfterAnUpdate(t *testing.T) {
	x := open(t, "v1.2.0")
	x.do(page.Command{Name: "older"})
	if s := x.screen(); !strings.Contains(s, "Long ago") || !strings.Contains(s, "not known: it was made before the queue") || !strings.Contains(s, "K v1.2.0") {
		t.Fatalf("J goes to the older one:\n%s", s)
	}
	kept, _ := json.Marshal(x.p.Keep(x.d))
	x.p = Spec().New().(*Page)
	x.p.Resume(kept, x.d)
	if f := x.p.Facts(x.d); f.Extra["release"] != "v1.1.0" {
		t.Errorf("it comes back to the release that was open, not to %q", f.Extra["release"])
	}
	x.do(page.Command{Name: "newer"})
	x.do(page.Command{Name: "newer"})
	if said, _ := x.do(page.Command{Name: "newer"})[0].(page.Status); said.Text == "" {
		t.Error("K says that there is no newer one")
	}
	if f := x.p.Facts(x.d); f.Extra["nestedNav"] != "true" || f.Guards["atWork"] == "" {
		t.Errorf("facts guards=%v extra=%v", f.Guards, f.Extra)
	}
	if back, _ := x.do(page.Command{Name: "esc"})[0].(page.Back); back.Page != "releases" {
		t.Error("esc goes to all releases")
	}
}

// Even when an older release record has tries: 1 from a single run, a test with 2 attempts
// must display as 2 tries with per-try timing and sent-back branch details.
func TestInRunRetryShowsHonestTryCountAndEarlierFailure(t *testing.T) {
	d := newStore()
	d.add("release", "v1.4.0", 30*time.Minute, map[string]any{
		"version": "v1.4.0", "summary": "Retried in one run", "state": "out", "repoId": "one",
		"madeBy": "queue", "tries": 1, "runId": "inrun", "releasedAt": now.Add(-30 * time.Minute).Format(time.RFC3339),
	})
	d.add("release_part", "ir-good", 30*time.Minute, map[string]any{
		"title": "Good fix", "branch": "good", "releaseId": "v1.4.0", "try": 1, "outcome": "went_out", "runId": "inrun",
	})
	d.add("release_part", "ir-bad", 40*time.Minute, map[string]any{
		"title": "Bad fix", "branch": "bad", "releaseId": "v1.4.0", "try": 1, "outcome": "went_back", "reason": "The test fails with it", "runId": "inrun",
	})
	d.add("run", "inrun", 45*time.Minute, map[string]any{"status": "passed", "steps": []any{
		map[string]any{"id": "wash", "answers": map[string]any{"failed": map[string]any{"go": "on", "to": "look"}}},
		map[string]any{"id": "look", "action": "branch.find_breaking"},
	}})
	d.runs["inrun"] = []page.StepResult{
		{
			ID: "wash", Name: "The full test, once", Status: "passed", Attempts: 2, DurationMs: 60_000,
			History: []page.StepAttempt{
				{Attempt: 1, StartedAt: now.Add(-45 * time.Minute), EndedAt: now.Add(-42 * time.Minute), Status: "failed", Error: "exit status 1"},
				{Attempt: 2, StartedAt: now.Add(-32 * time.Minute), EndedAt: now.Add(-31 * time.Minute), Status: "passed"},
			},
		},
	}

	rec, _ := d.Record(domain.Ref{Kind: "release", ID: "v1.4.0"})
	x := tester{t, d, Spec().New().(*Page)}
	x.do(page.Settle{W: 140, H: 44})
	x.do(page.Reveal{Record: rec})

	if row := x.line("Good fix"); !strings.Contains(row, "with the 2nd try") {
		t.Errorf("went-out branch should say 2nd try: %s", row)
	}
	if row := x.line("1st  "); !strings.Contains(row, "3m 00s") || !strings.Contains(row, "Bad fix: The test fails with it") || !strings.Contains(row, "went back") {
		t.Errorf("1st try row missing duration or sent-back detail: %s", row)
	}
	if row := x.line("2nd  "); !strings.Contains(row, "1m 00s") || !strings.Contains(row, "1 branch went out") {
		t.Errorf("2nd try row missing duration or went-out detail: %s", row)
	}
}

func TestOneReleaseFactsExposeFocusedStepRecord(t *testing.T) {
	x := open(t, "v1.3.0")
	x.d.add("step", "b", time.Hour, map[string]any{"name": "2. The full test", "stepKind": "shell", "command": "scripts/release/test.sh"})
	x.do(page.Select{Index: 1}) // step "b" (2. The full test)
	f := x.p.Facts(x.d)
	if !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "step", ID: "b"}) || f.Focused.StringProp("status") != "running" || f.Focused.StringProp("runId") != "third" {
		t.Fatalf("onStep focused = %v (has=%v) props=%v, want step:b", f.Focused.Ref(), f.HasFocused, f.Focused.Props)
	}
	// Enter on the step row still opens its owning run.
	if op, ok := x.do(page.Command{Name: "open"})[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "run", ID: "third"}) {
		t.Fatalf("enter on step row opened %v, want run:third", op)
	}
}
