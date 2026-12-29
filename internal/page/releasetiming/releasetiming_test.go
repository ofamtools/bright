package releasetiming

import (
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
)

var testNow = time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)

type fakeSnap struct {
	page.Snapshot
	recs    map[string][]domain.Record
	runs    map[string][]page.StepResult
	search  string
	starred map[string]bool
}

func (f *fakeSnap) Now() time.Time                           { return testNow }
func (f *fakeSnap) Epoch() int64                             { return 1 }
func (f *fakeSnap) Version() int64                           { return 1 }
func (f *fakeSnap) Search() string                           { return f.search }
func (f *fakeSnap) Flag(string, bool) bool                   { return true }
func (f *fakeSnap) Starred(rec domain.Record) bool           { return f.starred[rec.ID] }
func (f *fakeSnap) Records(k string) iter.Seq[domain.Record] { return slices.Values(f.recs[k]) }
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range f.recs[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (f *fakeSnap) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}
func (f *fakeSnap) Run(run domain.Record) page.RunInfo {
	return page.RunInfo{Results: f.runs[run.ID]}
}

func (f *fakeSnap) add(kind, id string, age time.Duration, props map[string]any) {
	t := testNow.Add(-age)
	f.recs[kind] = append(f.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: t, UpdatedAt: t})
}

func newFixture() *fakeSnap {
	f := &fakeSnap{
		recs:    map[string][]domain.Record{},
		runs:    map[string][]page.StepResult{},
		starred: map[string]bool{"rel-227": true},
	}
	f.add("repo", "repo-bright", 10*24*time.Hour, map[string]any{"title": "bright"})

	// Release 1 (oldest, 10 days ago): passed on 1st try, 200s total (120s test, 20s wait).
	f.add("release", "rel-224", 10*24*time.Hour, map[string]any{
		"version": "v0.3.224", "state": "out", "tries": 1, "repoId": "repo-bright",
		"runId": "run-224", "summary": "Fast baseline", "releasedAt": testNow.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
	})
	f.add("release_part", "part-224", 10*24*time.Hour, map[string]any{"title": "feat/alpha", "releaseId": "rel-224", "try": 1, "outcome": "went_out", "runId": "run-224"})
	f.add("run", "run-224", 10*24*time.Hour, map[string]any{"status": "passed", "releaseId": "rel-224"})
	f.runs["run-224"] = []page.StepResult{
		{ID: "out-merge", Name: "Merge them", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 20_000, WaitMs: 5_000}}},
		{ID: "out-test", Name: "The full test, once", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 120_000, WaitMs: 10_000}}},
		{ID: "out-write-news", Name: "Write the news", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 20_000}}},
		{ID: "out-build", Name: "Build it", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 20_000, WaitMs: 5_000}}},
	}

	// Release 2 (3 days ago): retried 2x on full test, 400s total (240s test, 80s wait).
	f.add("release", "rel-225", 3*24*time.Hour, map[string]any{
		"version": "v0.3.225", "state": "out", "tries": 2, "repoId": "repo-bright",
		"runId": "run-225", "summary": "Retry heavy lock", "releasedAt": testNow.Add(-3 * 24 * time.Hour).Format(time.RFC3339),
	})
	f.add("release_part", "part-225", 3*24*time.Hour, map[string]any{"title": "feat/timing-bar", "releaseId": "rel-225", "try": 2, "outcome": "went_out", "runId": "run-225"})
	f.add("run", "run-225", 3*24*time.Hour, map[string]any{"status": "passed", "releaseId": "rel-225"})
	f.runs["run-225"] = []page.StepResult{
		{ID: "out-merge", Name: "Merge them", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 30_000, WaitMs: 20_000}}},
		{ID: "out-test", Name: "The full test, once", Status: "passed", Attempts: 2, History: []page.StepAttempt{
			{Attempt: 1, Status: "failed", WorkMs: 120_000, WaitMs: 40_000, Error: "flake"},
			{Attempt: 2, Status: "passed", WorkMs: 120_000, WaitMs: 20_000},
		}},
		{ID: "out-write-news", Name: "Write the news", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 25_000}}},
		{ID: "out-sign", Name: "Sign it", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 25_000}}},
	}

	// Release 3 (6 hours ago): failed / waits, 150s total (60s test, 50s wait).
	f.add("release", "rel-226", 6*time.Hour, map[string]any{
		"version": "v0.3.226", "state": "waits", "tries": 1, "repoId": "repo-bright",
		"runId": "run-226", "summary": "Broken sign step", "releasedAt": testNow.Add(-6 * time.Hour).Format(time.RFC3339),
	})
	f.add("release_part", "part-226", 6*time.Hour, map[string]any{"title": "fix/broken-sign", "releaseId": "rel-226", "try": 1, "outcome": "went_back", "runId": "run-226"})
	f.add("run", "run-226", 6*time.Hour, map[string]any{"status": "failed", "releaseId": "rel-226"})
	f.runs["run-226"] = []page.StepResult{
		{ID: "out-merge", Name: "Merge them", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 20_000, WaitMs: 10_000}}},
		{ID: "out-test", Name: "The full test, once", Status: "failed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "failed", WorkMs: 60_000, WaitMs: 40_000}}},
		{ID: "out-sign", Name: "Sign it", Status: "failed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "failed", WorkMs: 20_000}}},
	}

	// Release 4 (1 hour ago): passed on 1st try, 120s total (50s test, 10s wait).
	f.add("release", "rel-227", 1*time.Hour, map[string]any{
		"version": "v0.3.227", "state": "out", "tries": 1, "repoId": "repo-bright",
		"runId": "run-227", "summary": "Crisp release", "releasedAt": testNow.Add(-1 * time.Hour).Format(time.RFC3339),
	})
	f.add("release_part", "part-227", 1*time.Hour, map[string]any{"title": "feat/clean-ui", "releaseId": "rel-227", "try": 1, "outcome": "went_out", "runId": "run-227"})
	f.add("run", "run-227", 1*time.Hour, map[string]any{"status": "passed", "releaseId": "rel-227"})
	f.runs["run-227"] = []page.StepResult{
		{ID: "out-merge", Name: "Merge them", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 15_000, WaitMs: 5_000}}},
		{ID: "out-test", Name: "The full test, once", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 50_000, WaitMs: 5_000}}},
		{ID: "out-write-news", Name: "Write the news", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 20_000}}},
		{ID: "out-build", Name: "Build it", Status: "passed", Attempts: 1, History: []page.StepAttempt{{Attempt: 1, Status: "passed", WorkMs: 25_000}}},
	}
	return f
}

func drawPage(p *Page, f *fakeSnap, w, h int) (*render.Screen, string) {
	p.Do(page.Settle{W: w, H: h}, f)
	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, f)
	var b strings.Builder
	for y := range h {
		for x := range w {
			if c := scr.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return scr, b.String()
}

func TestMetricAggregationAndHonestTries(t *testing.T) {
	f := newFixture()
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, f)

	if p.summary.shown != 4 || p.summary.total != 4 {
		t.Fatalf("shown/total = %d/%d, want 4/4", p.summary.shown, p.summary.total)
	}
	// Totals: 120s, 150s, 200s, 400s -> median = (150+200)/2 = 175s.
	if p.summary.medianMs != 175_000 {
		t.Errorf("medianMs = %d, want 175000", p.summary.medianMs)
	}
	if !p.summary.hasMedianDelta || p.summary.medianDeltaMs >= 0 {
		t.Errorf("expected negative median delta (recent faster than earlier), got has=%v delta=%d", p.summary.hasMedianDelta, p.summary.medianDeltaMs)
	}
	// Full test avg: (120 + 240 + 60 + 50)/4 = 117.5s = 117500ms.
	if p.summary.testAvgMs != 117_500 {
		t.Errorf("testAvgMs = %d, want 117500", p.summary.testAvgMs)
	}
	// Wait vs work: wait = 20+80+50+10 = 160s, total = 870s -> waitPct = round(160*100/870) = 18%.
	if p.summary.waitPct != 18 {
		t.Errorf("waitPct = %d, want 18", p.summary.waitPct)
	}
	// First-try pass: rel-224 and rel-227 passed on 1st try; rel-225 retried; rel-226 failed -> 2 of 4 = 50%.
	if p.summary.firstTryPassed != 2 || p.summary.doneN != 4 || p.summary.firstTryPassPct != 50 {
		t.Errorf("first-try = %d/%d (%d%%), want 2/4 (50%%)", p.summary.firstTryPassed, p.summary.doneN, p.summary.firstTryPassPct)
	}
	if p.summary.slowestPhase != "Full Test" {
		t.Errorf("slowestPhase = %q, want Full Test", p.summary.slowestPhase)
	}
}

func TestWaterfallStackedBarProportions(t *testing.T) {
	pal := render.DefaultPalette()
	e := releaseEntry{phaseMs: [5]int64{10_000, 50_000, 10_000, 10_000, 20_000}, workMs: 80_000, totalMs: 100_000}
	segs := waterfallSegments(e, 100_000, 20, pal)
	if len(segs) != 20 {
		t.Fatalf("len(segs) = %d, want 20", len(segs))
	}
	counts := map[any]int{}
	for _, s := range segs {
		counts[s.FG]++
	}
	if counts[pal.Amber] != 10 || counts[pal.Muted] != 4 || counts[pal.Sky] != 2 || counts[pal.Violet] != 2 || counts[pal.Emerald] != 2 {
		t.Errorf("unexpected phase cell distribution: sky=%d amber=%d violet=%d emerald=%d muted=%d",
			counts[pal.Sky], counts[pal.Amber], counts[pal.Violet], counts[pal.Emerald], counts[pal.Muted])
	}
	// Half-duration release gets half the width relative to maxMs.
	half := waterfallSegments(e, 200_000, 20, pal)
	if len(half) != 10 {
		t.Errorf("scaled len = %d, want 10", len(half))
	}
}

func TestFilterChipsSortModesAndLiveSearch(t *testing.T) {
	f := newFixture()
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, f)

	// Filter chips via click.
	for _, tc := range []struct {
		id   string
		want []string
	}{
		{"retried", []string{"rel-225"}},
		{"failed", []string{"rel-226", "rel-225"}},
		{"24h", []string{"rel-227", "rel-226"}},
		{"7d", []string{"rel-227", "rel-226", "rel-225"}},
		{"slowest", []string{"rel-225", "rel-224"}},
		{"all", []string{"rel-227", "rel-226", "rel-225", "rel-224"}},
	} {
		p.Do(page.Click{Kind: "filter", ID: tc.id}, f)
		var got []string
		for _, e := range p.entries {
			got = append(got, e.rel.ID())
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("filter %q -> %v, want %v", tc.id, got, tc.want)
		}
	}

	// Keyboard cycle filter.
	p.Do(page.Command{Name: "filter", N: 1}, f)
	if p.filter != filterSlowest {
		t.Errorf("filter cycle = %d, want %d", p.filter, filterSlowest)
	}
	p.Do(page.Click{Kind: "filter", ID: "all"}, f)

	// Sort modes via click & keyboard.
	for _, tc := range []struct {
		id        string
		firstWant string
	}{
		{"slowest", "rel-225"},
		{"test", "rel-225"},
		{"wait", "rel-225"},
		{"retries", "rel-225"},
		{"newest", "rel-227"},
	} {
		p.Do(page.Click{Kind: "sort", ID: tc.id}, f)
		if len(p.entries) == 0 || p.entries[0].rel.ID() != tc.firstWant {
			t.Errorf("sort %q first = %v, want %s", tc.id, p.entries, tc.firstWant)
		}
	}
	p.Do(page.Command{Name: "sort", N: 1}, f)
	if p.sortBy != sortSlowest {
		t.Errorf("sort cycle = %d, want %d", p.sortBy, sortSlowest)
	}

	// Live / search by branch, version, and step name.
	for _, tc := range []struct {
		q    string
		want string
	}{
		{"broken-sign", "rel-226"},
		{"v0.3.224", "rel-224"},
		{"timing-bar", "rel-225"},
	} {
		f.search = tc.q
		p.Do(page.Settle{W: 140, H: 40}, f)
		if len(p.entries) != 1 || p.entries[0].rel.ID() != tc.want {
			t.Errorf("search %q -> %d entries, want only %s", tc.q, len(p.entries), tc.want)
		}
	}
}

func TestRenderHitZonesAndDrillDownActions(t *testing.T) {
	f := newFixture()
	p := Spec().New().(*Page)
	scr, out := drawPage(p, f, 140, 40)

	for _, want := range []string{
		"Release & Test Timing", "MEDIAN RELEASE", "FULL TEST AVG", "WAIT: HAND-IN→OUT",
		"FIRST-TRY PASS", "SLOWEST PHASE", "RELEASES SHOWN",
		"v0.3.227", "STEP & ATTEMPT BREAKDOWN", "Review / Prep", "Full Test",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("wide render missing %q:\n%s", want, out)
		}
	}

	// Verify hit zones exist for cards, filters, sorts, rows, and detail actions.
	for _, hz := range []struct{ kind, id string }{
		{"card", "median"}, {"card", "wait"}, {"filter", "retried"}, {"sort", "wait"},
		{"action", "open_release"}, {"action", "open_run"}, {"action", "open_record"},
	} {
		if _, ok := scr.FindHit("page", hz.kind, hz.id, 0); !ok {
			t.Errorf("missing hit zone kind=%q id=%q", hz.kind, hz.id)
		}
	}

	// Narrow viewport renders cleanly without panics.
	_, narrow := drawPage(p, f, 84, 30)
	if !strings.Contains(narrow, "v0.3.227") || !strings.Contains(narrow, "STEP & ATTEMPT BREAKDOWN") {
		t.Errorf("narrow render missing expected content:\n%s", narrow)
	}

	// Enter -> opens Release page (onerelease via page.Open on release ref).
	eff := p.Do(page.Command{Name: "open_release"}, f)
	if len(eff) != 1 {
		t.Fatalf("open_release effects = %#v", eff)
	}
	if op, ok := eff[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "release", ID: "rel-227"}) {
		t.Errorf("open_release effect = %#v, want Open release:rel-227", eff[0])
	}

	// r -> opens pipeline run.
	eff = p.Do(page.Command{Name: "open_run"}, f)
	if op, ok := eff[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "run", ID: "run-227"}) {
		t.Errorf("open_run effect = %#v, want Open run:run-227", eff[0])
	}

	// o -> opens release record via record.show.
	eff = p.Do(page.Command{Name: "open_record"}, f)
	if b, ok := eff[0].(page.Bound); !ok || b.Action != "record.show" || b.Args["id"] != "rel-227" {
		t.Errorf("open_record effect = %#v, want Bound record.show rel-227", eff[0])
	}

	// Clicking detail action button and metric card works directly.
	eff = p.Do(page.Click{Kind: "action", ID: "open_run"}, f)
	if len(eff) != 1 {
		t.Errorf("click action open_run -> %#v", eff)
	}
	p.Do(page.Click{Kind: "card", ID: "wait"}, f)
	if p.sortBy != sortWait {
		t.Errorf("click wait card -> sortBy=%d, want %d", p.sortBy, sortWait)
	}

	// Keep/Resume round-trip.
	p.Do(page.Click{Kind: "filter", ID: "retried"}, f)
	raw, err := json.Marshal(p.Keep(f))
	if err != nil {
		t.Fatal(err)
	}
	p2 := Spec().New().(*Page)
	p2.Resume(raw, f)
	if p2.filter != filterRetried || p2.sortBy != sortWait {
		t.Errorf("Resume got filter=%d sort=%d, want %d/%d", p2.filter, p2.sortBy, filterRetried, sortWait)
	}
}

func TestOnlyAStepAtWorkIsTimedByTheClock(t *testing.T) {
	st := page.StepResult{ID: "a", Status: "passed", Attempts: 1, DurationMs: 90_000, Started: testNow.Add(-5 * 24 * time.Hour)}
	if got := measureStep(st, testNow).totalMs; got != 90_000 {
		t.Errorf("a finished step without history took %dms, want 90000", got)
	}
	for _, status := range []string{"running", "needs_input"} {
		st = page.StepResult{ID: "a", Status: status, Started: testNow.Add(-2 * time.Minute)}
		if got := measureStep(st, testNow).totalMs; got != 120_000 {
			t.Errorf("a step that is %s took %dms, want 120000", status, got)
		}
	}
}

func TestARunThatWasCutOffCountsOnce(t *testing.T) {
	f := newFixture()
	f.add("run", "run-227-on", 30*time.Minute, map[string]any{"status": "passed", "goesOnFrom": "run-227"})
	f.runs["run-227-on"] = f.runs["run-227"] // the steps before the cut are carried over
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, f)
	e, ok := p.current()
	if !ok || e.rel.ID() != "rel-227" {
		t.Fatalf("current = %v %v", e.rel.ID(), ok)
	}
	if e.run.ID != "run-227-on" || len(e.steps) != 4 || e.workMs != 110_000 || e.totalMs != 1_800_000 {
		t.Errorf("run %s, %d steps, work=%dms total=%dms; want run-227-on, 4 steps, work=110000ms total=1800000ms (30m hand-in->out incl restart gap)", e.run.ID, len(e.steps), e.workMs, e.totalMs)
	}
}

func TestDetailSaysHowManyStepsDoNotFit(t *testing.T) {
	f := newFixture()
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, f)
	for h, want := range map[int]string{6: "+4 more steps", 8: "+2 more steps", 9: ""} { // 5 rows stand above the steps
		scr := render.NewScreen(60, h)
		p.drawDetail(declarative.Place{Rect: render.Rect{W: 60, H: h}, Canvas: page.Canvas{Screen: scr, Palette: render.DefaultPalette()}})
		var b strings.Builder
		for x := range 60 {
			if c := scr.CellAt(x, h-1); c.Rune != 0 {
				b.WriteRune(c.Rune)
			}
		}
		last := strings.TrimSpace(b.String())
		if want == "" && !strings.Contains(last, "Build it") || want != "" && last != want+" · enter opens Release page" {
			t.Errorf("height %d ends with %q, want %q", h, last, want)
		}
	}
}

func TestShowingAReleaseOfAnotherRepoLeavesTheRepoFilter(t *testing.T) {
	f := newFixture()
	f.add("release", "rel-x", time.Hour, map[string]any{"version": "v1", "state": "out", "repoId": "repo-x"})
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, f)
	p.Do(page.Command{Name: "set_repo", Arg: "repo-x"}, f)
	rec, _ := f.Record(domain.Ref{Kind: "release", ID: "rel-225"})
	p.Do(page.Show{Record: rec}, f)
	if e, _ := p.current(); e.rel.ID() != "rel-225" {
		t.Errorf("current = %s, want rel-225", e.rel.ID())
	}
}

func TestHonestHandInToOutWaitIncludesQueueAndPreTestWait(t *testing.T) {
	f := &fakeSnap{
		recs: map[string][]domain.Record{},
		runs: map[string][]page.StepResult{},
	}
	f.add("repo", "repo-bright", 2*time.Hour, map[string]any{"title": "bright"})
	// Branch handed in 15m ago; final test started 4m ago; release went out 2m ago (13m wall time, 2m work -> 11m wait!).
	f.add("queue_entry", "entry-1", 15*time.Minute, map[string]any{"branch": "feat/honest-wait"})
	f.add("release", "rel-230", 2*time.Minute, map[string]any{
		"version": "v0.3.230", "state": "out", "tries": 1, "repoId": "repo-bright",
		"runId": "run-230", "releasedAt": testNow.Add(-2 * time.Minute).Format(time.RFC3339),
	})
	f.add("release_part", "part-230", 5*time.Minute, map[string]any{
		"title": "feat/honest-wait", "releaseId": "rel-230", "entryId": "entry-1",
		"try": 1, "outcome": "went_out", "runId": "run-230",
	})
	f.add("run", "run-230", 5*time.Minute, map[string]any{"status": "passed", "releaseId": "rel-230"})
	f.runs["run-230"] = []page.StepResult{
		{ID: "out-test", Name: "The full test, once", Status: "passed", Attempts: 1, Started: testNow.Add(-4 * time.Minute),
			History: []page.StepAttempt{{Attempt: 1, StartedAt: testNow.Add(-4 * time.Minute), EndedAt: testNow.Add(-3 * time.Minute), Status: "passed", WorkMs: 60_000, WaitMs: 8}}},
		{ID: "out-build", Name: "Build it", Status: "passed", Attempts: 1, Started: testNow.Add(-3 * time.Minute),
			History: []page.StepAttempt{{Attempt: 1, StartedAt: testNow.Add(-3 * time.Minute), EndedAt: testNow.Add(-2 * time.Minute), Status: "passed", WorkMs: 60_000}}},
	}

	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, f)
	if len(p.entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(p.entries))
	}
	e := p.entries[0]
	wantTotal := int64(13 * time.Minute / time.Millisecond)
	wantWait := int64(11 * time.Minute / time.Millisecond)
	wantToTest := int64(11 * time.Minute / time.Millisecond)
	if e.totalMs != wantTotal {
		t.Errorf("totalMs = %d, want %d (13m hand-in to out)", e.totalMs, wantTotal)
	}
	if e.phaseMs[phaseWait] != wantWait {
		t.Errorf("waitMs = %d, want %d (11m real wait, not 8ms!)", e.phaseMs[phaseWait], wantWait)
	}
	if e.handInToTestMs != wantToTest {
		t.Errorf("handInToTestMs = %d, want %d (11m hand-in to test)", e.handInToTestMs, wantToTest)
	}
}
