package releases

import (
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
	recs     map[string][]domain.Record
	runSteps map[string][]page.StepResult
	search   string
	runs     string // the version of the window
	noLines  bool   // the setting is off
	flags    map[string]bool
}

func (d *store) Now() time.Time { return now }
func (d *store) Epoch() int64   { return 1 }
func (d *store) Version() int64 { return 1 }
func (d *store) Search() string { return d.search }
func (d *store) Flag(k string, _ bool) bool {
	if d.flags != nil {
		if v, ok := d.flags[k]; ok {
			return v
		}
	}
	return !d.noLines
}
func (d *store) RunningVersion() string { return d.runs }
func (d *store) KeyFor(string) string   { return "g U" }
func (d *store) OwnRepo(repo domain.Record) bool {
	return repo.ID == "one"
}
func (d *store) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}
func (d *store) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(d.recs[kind])
}
func (d *store) Run(run domain.Record) page.RunInfo {
	if steps, ok := d.runSteps[run.ID]; ok {
		return page.RunInfo{Results: steps}
	}
	return page.RunInfo{Results: []page.StepResult{
		{ID: "a", Name: "1. Take what is ready", Status: "passed"},
		{ID: "b", Name: "2. The full test", Status: "running", DurationMs: 120_000, Started: now.Add(-2 * time.Minute)},
		{ID: "c", Name: "3. Push it", Status: "pending"},
	}}
}

func (d *store) add(kind, id string, old time.Duration, props map[string]any) {
	d.recs[kind] = append(d.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: now.Add(-old), UpdatedAt: now.Add(-old)})
}

func (d *store) release(id, repo, state string, old time.Duration, summary string) {
	d.add("release", id, old, map[string]any{"version": id, "summary": summary, "state": state, "tries": 2, "repoId": repo, "madeBy": "queue", "runId": "run-" + id, "releasedAt": now.Add(-old).Format(time.RFC3339)})
	d.add("run", "run-"+id, old, map[string]any{"status": "running", "releaseId": id})
}

func newStore() *store {
	d := &store{recs: map[string][]domain.Record{}}
	d.add("repo", "one", time.Hour, map[string]any{"title": "first-repo"})
	d.add("repo", "two", time.Hour, map[string]any{"title": "second-repo"})
	d.add("queue", "q", time.Hour, map[string]any{"repoId": "one"})
	d.add("queue_entry", "waits", time.Hour, map[string]any{"title": "Red buttons", "queueId": "q", "state": "waits_for_you", "reason": "it changes a locked file"})
	d.add("queue_entry", "late", time.Hour, map[string]any{"title": "Big wave", "queueId": "q", "state": "taken", "releaseId": "v1.3.0"})
	d.release("v1.3.0", "one", "at_work", time.Minute, "Waves")
	d.release("v1.2.0", "one", "out", 2*time.Hour, "Night comes")
	d.release("v1.1.0", "one", "out", 50*time.Hour, "Long ago")
	d.release("v7.0.0", "two", "out", 3*time.Hour, "Elsewhere")
	d.add("release_part", "p1", 2*time.Hour, map[string]any{"title": "Night mode", "releaseId": "v1.2.0", "try": 2, "outcome": "went_out"})
	d.add("release_part", "p2", 3*time.Hour, map[string]any{"title": "Big wave", "releaseId": "v1.2.0", "entryId": "late", "try": 1, "outcome": "went_back", "reason": "TestAge failed"})
	d.add("release_part", "p3", time.Minute, map[string]any{"title": "Big wave", "releaseId": "v1.3.0", "entryId": "late", "try": 1, "outcome": "taken"})
	return d
}

func open(d *store) (*Page, func(page.Intent) []page.Effect, func() string) {
	p := Spec().New().(*Page)
	do := func(in page.Intent) []page.Effect { return p.Do(in, d) }
	do(page.Settle{W: 140, H: 40})
	return p, do, func() string {
		_, h := p.host.Size()
		scr := render.NewScreen(140, h)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: h}, Palette: render.DefaultPalette(), Live: true}, d)
		var out strings.Builder
		for y := range h {
			for x := range 140 {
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
}

// inOrder fails for the first text that does not come after the ones before it.
func inOrder(t *testing.T, screen string, texts ...string) {
	t.Helper()
	at := 0
	for _, text := range texts {
		i := strings.Index(screen[at:], text)
		if i < 0 {
			t.Fatalf("no %q in its place:\n%s", text, screen)
		}
		at += i + len(text)
	}
}

func TestReleasesAreSortedByHowFarTheyAre(t *testing.T) {
	_, do, screen := open(newStore())
	inOrder(t, screen(), "AT WORK", "v1.3.0", "Waves", "1 of 3 · The full test: 2 minutes",
		"NOT OUT YET", "Red buttons", "it changes a locked file", "waits for you",
		"OUT TODAY", "v1.2.0", "Night comes", "Big wave", "1st try", "TestAge failed", "goes into v1.3.0", "EARLIER", "1 release")
	if got := screen(); strings.Contains(got, "Long ago") || strings.Contains(got, "Elsewhere") || strings.Contains(got, "Night mode") {
		t.Errorf("an old release, one of another repo, or what went along is shown at once:\n%s", got)
	}

	do(page.Command{Name: "fold"})
	do(page.Select{Index: 99})
	do(page.Command{Name: "fold"})
	inOrder(t, screen(), "EARLIER", "v1.1.0", "Long ago")
}

func TestAReleaseOpens(t *testing.T) {
	d := newStore()
	_, do, screen := open(d)
	do(page.Show{Record: d.recs["release"][1]})
	do(page.Command{Name: "fold"})
	inOrder(t, screen(), "v1.2.0", "Night mode", "went out", "Big wave")
	out := do(page.Command{Name: "open"})
	if len(out) != 1 || out[0].(page.Open).Ref != d.recs["release"][1].Ref() {
		t.Errorf("enter gives %v", out)
	}
}

func TestOtherReposAndOldReleasesAreFound(t *testing.T) {
	d := newStore()
	_, do, screen := open(d)
	if out := do(page.Command{Name: "repo"}); len(out) != 1 || len(out[0].(page.Pick).Choices) != 2 {
		t.Fatalf("f gives %v", out)
	}
	do(page.Command{Name: "show repo", Arg: "two"})
	if got := screen(); !strings.Contains(got, "Elsewhere") || strings.Contains(got, "Night comes") {
		t.Errorf("not the other repo:\n%s", got)
	}
	do(page.Command{Name: "show repo", Arg: "one"})
	d.search = "long ago"
	do(page.Settle{W: 140, H: 40})
	if got := screen(); !strings.Contains(got, "v1.1.0") || strings.Contains(got, "Night comes") {
		t.Errorf("the search does not look through old releases:\n%s", got)
	}
}

func TestARepoWithoutReleasesIsLeft(t *testing.T) {
	d := newStore()
	p, _, _ := open(d)
	p.Resume([]byte(`{"repo":"gone"}`), d)
	if p.repo != "one" {
		t.Errorf("on the repo %q, want the one with the newest release", p.repo)
	}
}

func TestTheLineStandsBelowWhatTheWindowDoesNotHave(t *testing.T) {
	for _, c := range []struct {
		name, runs, search, repo string
		off, newer               bool
		want                     []string // in this order; none means no line
	}{
		{name: "behind", runs: "v1.2.0", newer: true, want: []string{"OUT TODAY", "v1.2.5", "You are on v1.2.0 · 1 newer release above · g U to update", "v1.2.0  "}},
		{name: "newest, branches coming", runs: "v1.2.0", want: []string{"Red buttons", "You are on v1.2.0, the newest · 2 branches are coming ━", "OUT TODAY", "Night comes"}},
		{name: "in the closed earlier ones", runs: "v1.1.0", want: []string{"Night comes", "You are on v1.1.0 · 1 newer release above", "EARLIER"}},
		{name: "older than all that is listed", runs: "v1.0.0", search: "night comes", want: []string{"Night comes", "You are on v1.0.0 · 2 newer releases above"}},
		{name: "nothing above", runs: "v1.2.0", search: "night comes"},
		{name: "another repo", runs: "v1.2.0", repo: "two"},
		{name: "the setting is off", runs: "v1.2.0", off: true},
		{name: "a development build"},
	} {
		d := newStore()
		d.runs, d.noLines = c.runs, c.off
		if c.newer {
			d.release("v1.2.5", "one", "out", time.Hour, "Newer still")
		}
		_, do, screen := open(d)
		if c.repo != "" {
			do(page.Command{Name: "show repo", Arg: c.repo})
		}
		d.search = c.search
		do(page.Settle{W: 140, H: 40})
		got := screen()
		t.Log(c.name + "\n" + got)
		if len(c.want) == 0 {
			if strings.Contains(got, "You are on") {
				t.Errorf("%s: there is a line:\n%s", c.name, got)
			}
			continue
		}
		inOrder(t, got, c.want...)
	}
}

func TestTheLineBelowGoesWithTheRowAboveIt(t *testing.T) {
	d := newStore()
	d.runs = "v1.0.0" // older than all that is listed, so the line follows the last row
	_, do, screen := open(d)
	with, without := 0, 0
	for h := 40; h > 10; h-- {
		do(page.Settle{W: 140, H: h})
		got := screen()
		if !strings.Contains(got, "You are on") {
			without++
			continue
		}
		with++
		inOrder(t, got, "EARLIER", "You are on v1.0.0")
	}
	if with == 0 || without == 0 {
		t.Errorf("the line shows at %d heights and is cut off at %d, want some of both", with, without)
	}
}

func TestReleasesCountsInRunRetriesHonestly(t *testing.T) {
	d := newStore()
	d.runSteps = map[string][]page.StepResult{
		"run-v1.2.5": {{ID: "wash", Name: "The full test, once", Status: "passed", Attempts: 2}},
	}
	d.add("release", "v1.2.5", time.Hour, map[string]any{
		"version": "v1.2.5", "summary": "Retried release", "state": "out", "tries": 1,
		"repoId": "one", "madeBy": "queue", "runId": "run-v1.2.5", "releasedAt": now.Add(-time.Hour).Format(time.RFC3339),
	})
	d.add("run", "run-v1.2.5", time.Hour, map[string]any{"status": "passed", "releaseId": "v1.2.5", "steps": []any{
		map[string]any{"id": "wash", "answers": map[string]any{"failed": map[string]any{"go": "on", "to": "look"}}},
		map[string]any{"id": "look", "action": "branch.find_breaking"},
	}})
	d.add("release_part", "p-ok", time.Hour, map[string]any{"title": "Good branch", "branch": "good", "releaseId": "v1.2.5", "try": 1, "outcome": "went_out", "runId": "run-v1.2.5"})
	d.add("release_part", "p-bad", time.Hour, map[string]any{"title": "Bad branch", "branch": "bad", "releaseId": "v1.2.5", "try": 1, "outcome": "went_back", "reason": "The test fails with it", "runId": "run-v1.2.5"})

	_, do, screen := open(d)
	do(page.Show{Record: domain.Record{Kind: "release", ID: "v1.2.5"}})
	do(page.Command{Name: "fold"})
	got := screen()
	if !strings.Contains(got, "went out at the 2nd try") {
		t.Fatalf("expected went-out branch to report 2nd try:\n%s", got)
	}
	if !strings.Contains(got, "1st try: The test fails with it") {
		t.Fatalf("expected sent-back branch to report 1st try reason:\n%s", got)
	}
}

func TestReleasesProgressBarSlantedAndOptOut(t *testing.T) {
	findProgressLine := func(t *testing.T, scr *render.Screen) (int, string) {
		t.Helper()
		w, h := scr.Size()
		for y := range h {
			var b strings.Builder
			for x := range w {
				r := scr.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				b.WriteRune(r)
			}
			line := b.String()
			if strings.Contains(line, "1 of 3 · The full test") {
				return y, line
			}
		}
		t.Fatalf("progress line not found")
		return -1, ""
	}

	draw := func(d *store) (*render.Screen, render.Palette) {
		p := Spec().New().(*Page)
		p.Do(page.Settle{W: 140, H: 40}, d)
		_, h := p.host.Size()
		pal := render.DefaultPalette()
		scr := render.NewScreen(140, h)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: h}, Palette: pal, Live: true}, d)
		return scr, pal
	}

	// Default (slanted = true): passed=▰(Emerald), running=▰(Amber), pending=▱(Muted).
	scrDefault, pal := draw(newStore())
	y, lineDefault := findProgressLine(t, scrDefault)
	_, barDefault, ok := strings.Cut(lineDefault, "└─ ")
	if !ok {
		t.Fatalf("expected tree arm '└─ ' on progress line:\n%s", lineDefault)
	}
	if !strings.Contains(barDefault, "▰ ▰ ▱") {
		t.Fatalf("expected slanted release segments '▰ ▰ ▱', got:\n%s", lineDefault)
	}
	if strings.ContainsAny(barDefault, "━─") {
		t.Fatalf("unexpected classic bar characters on slanted progress bar:\n%s", lineDefault)
	}
	var colors []string
	for x := range 140 {
		cell := scrDefault.CellAt(x, y)
		switch cell.Rune {
		case '▰':
			switch cell.FG {
			case pal.Emerald:
				colors = append(colors, "emerald")
			case pal.Amber:
				colors = append(colors, "amber")
			}
		case '▱':
			if cell.FG == pal.Muted {
				colors = append(colors, "muted")
			}
		}
	}
	if !slices.Equal(colors, []string{"emerald", "amber", "muted"}) {
		t.Fatalf("slanted segment colors = %v, want [emerald amber muted]", colors)
	}

	// Opt-out (slanted = false): classic ━ / ─ segments.
	dOff := newStore()
	dOff.flags = map[string]bool{domain.SlantedProgressBarsSetting: false}
	scrClassic, _ := draw(dOff)
	_, lineClassic := findProgressLine(t, scrClassic)
	if !strings.Contains(lineClassic, "━ ━ ─") {
		t.Fatalf("expected classic release segments '━ ━ ─' when opted out, got:\n%s", lineClassic)
	}
	if strings.ContainsAny(lineClassic, "▰▱") {
		t.Fatalf("unexpected slanted characters on progress line when opted out:\n%s", lineClassic)
	}
}
