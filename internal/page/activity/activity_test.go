package activity

import (
	"errors"
	"iter"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type fakeSnap struct {
	page.Snapshot
	now      time.Time
	records  []domain.Record
	latest   map[string][]domain.Record
	starred  map[domain.Ref]bool
	flags    map[string]bool
	tasks    map[string]string
	panes    map[string]string
	projects map[domain.Ref]string
	runs     map[string]page.RunInfo
}

func (fakeSnap) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (fakeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (f fakeSnap) Now() time.Time {
	if f.now.IsZero() {
		return time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	}
	return f.now
}

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range f.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}

func (f fakeSnap) Latest(kind string, limit int) []domain.Record {
	recs := f.latest[kind]
	if limit > 0 && len(recs) > limit {
		return recs[:limit]
	}
	return recs
}

func (f fakeSnap) Starred(rec domain.Record) bool {
	return f.starred[rec.Ref()]
}

func (f fakeSnap) Flag(setting string, fallback bool) bool {
	if v, ok := f.flags[setting]; ok {
		return v
	}
	return fallback
}

func (f fakeSnap) Style(kind string) (string, string) {
	switch kind {
	case "summary_report":
		return "◈", "cyan"
	case "run":
		return "⟳", "blue"
	case "turn":
		return "●", "cyan"
	case "question":
		return "?", "amber"
	case "link":
		return "↗", "cyan"
	case "pr":
		return "⎇", "magenta"
	case "document":
		return "▤", "emerald"
	case "snippet":
		return "⌘", "violet"
	default:
		return "◆", "blue"
	}
}

func (f fakeSnap) TaskTitle(id string) string { return f.tasks[id] }
func (f fakeSnap) PaneTitle(id string) string { return f.panes[id] }
func (f fakeSnap) ProjectMark(rec domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: f.projects[rec.Ref()], Assigned: true}
}
func (f fakeSnap) Run(rec domain.Record) page.RunInfo { return f.runs[rec.ID] }

func screenText(scr *render.Screen) string {
	w, h := scr.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			c := scr.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func sampleSnapshot() fakeSnap {
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	return fakeSnap{
		now: now,
		records: []domain.Record{
			{
				Kind: "turn", ID: "turn-old",
				CreatedAt: now.Add(-3 * time.Hour),
				UpdatedAt: now.Add(-2 * time.Hour),
				Props: map[string]any{
					"title":      "Inspect auth middleware",
					"status":     "done",
					"harness":    "claude",
					"model":      "claude-sonnet-4",
					"paneId":     "pane-1",
					"taskId":     "task-auth",
					"durationMs": 4200,
					"prompt":     "Audit auth token validation",
					"response":   "Verified JWT signature check and expiry handling.",
				},
			},
			{
				Kind: "run", ID: "run-newest",
				CreatedAt: now.Add(-10 * time.Minute),
				UpdatedAt: now.Add(-2 * time.Minute),
				Props: map[string]any{
					"title":       "Deploy Staging Pipeline",
					"pipelineId":  "pipe-deploy",
					"taskId":      "task-deploy",
					"status":      "running",
					"currentStep": "verify-smoke",
					"summary":     "Running staging smoke suite",
				},
			},
			{
				Kind: "summary_report", ID: "sum-1",
				CreatedAt: now.Add(-45 * time.Minute),
				UpdatedAt: now.Add(-15 * time.Minute),
				Props: map[string]any{
					"title":        "Auth Refactor Status",
					"sourceKind":   "pane",
					"sourceId":     "pane-1",
					"paneId":       "pane-1",
					"read":         false,
					"turnCount":    4,
					"docCount":     1,
					"serviceCount": 1,
					"outline":      "Auth middleware tests green",
					"body":         "All 18 unit tests pass and staging health check succeeded.",
				},
			},
			{
				Kind: "question", ID: "q-1",
				CreatedAt: now.Add(-30 * time.Minute),
				Props: map[string]any{
					"title":   "Use strict CORS in preview?",
					"status":  "open",
					"taskId":  "task-auth",
					"details": "Should preview deployments allow localhost origins?",
				},
			},
			{
				Kind: "pr", ID: "pr-42",
				CreatedAt: now.Add(-26 * time.Hour),
				UpdatedAt: now.Add(-25 * time.Hour),
				Props: map[string]any{
					"title":  "Fix token refresh race",
					"repo":   "acme/api",
					"number": 42,
					"branch": "fix/token-race",
					"status": "open",
					"checks": "failing",
					"url":    "https://github.com/acme/api/pull/42",
				},
			},
			{
				Kind: "link", ID: "lnk-1",
				CreatedAt: now.Add(-5 * time.Hour),
				Props: map[string]any{
					"title":   "Staging Grafana Dashboard",
					"url":     "https://grafana.internal/d/staging",
					"topic":   "observability",
					"status":  "saved",
					"summary": "Latency and error rate panels for staging.",
				},
			},
			{
				Kind: "document", ID: "doc-1",
				CreatedAt: now.Add(-1 * time.Hour),
				Props: map[string]any{
					"title":  "Migration Plan",
					"path":   "docs/migration.md",
					"format": "md",
					"status": "final",
					"body":   "Step 1: backfill indices. Step 2: flip read flag.",
				},
			},
		},
		latest: map[string][]domain.Record{
			"artifact": {
				{
					Kind: "artifact", ID: "art-1",
					CreatedAt: now.Add(-5 * time.Minute),
					Props: map[string]any{
						"title":   "Coverage Report",
						"status":  "captured",
						"summary": "94.2% statement coverage",
						"path":    "artifacts/coverage.html",
					},
				},
			},
		},
		starred: map[domain.Ref]bool{
			{Kind: "run", ID: "run-newest"}: true,
		},
		tasks: map[string]string{
			"task-auth":   "Harden Auth",
			"task-deploy": "Ship v2.4",
		},
		panes: map[string]string{
			"pane-1": "claude-auth",
		},
		projects: map[domain.Ref]string{
			{Kind: "run", ID: "run-newest"}:       "Bright Core",
			{Kind: "summary_report", ID: "sum-1"}: "Bright Core",
		},
		runs: map[string]page.RunInfo{
			"run-newest": {
				Task:   "Ship v2.4",
				Header: "Deploy Staging · step 2/3 running",
				Results: []page.StepResult{
					{Status: "passed", Output: "build ok", DurationMs: 1200},
					{Status: "running", Output: "smoke checks", DurationMs: 2500},
				},
			},
		},
	}
}

func TestChronologicalSortingNewestFirst(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 24}, s)

	var got []string
	n := p.Facts(s).Cursor.Size
	for i := range n {
		p.Do(page.Select{Index: i}, s)
		got = append(got, p.Facts(s).Focused.ID)
	}
	want := []string{
		"run-newest", // -2m
		"art-1",      // -5m
		"sum-1",      // -15m
		"q-1",        // -30m
		"doc-1",      // -1h
		"turn-old",   // -2h (UpdatedAt)
		"lnk-1",      // -5h
		"pr-42",      // -25h
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestCategoryFilteringAndCycling(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 24}, s)

	// Start on All (8 items)
	if f := p.Facts(s); f.Cursor.Size != 8 || f.Extra["category"] != "all" {
		t.Fatalf("initial facts = size:%d cat:%q, want 8 all", f.Cursor.Size, f.Extra["category"])
	}

	// Cycle with `f` (filter): All -> Summaries -> Turns -> Runs -> Signals -> All
	cases := []struct {
		cat     string
		wantIDs []string
	}{
		{"summaries", []string{"sum-1"}},
		{"turns", []string{"turn-old"}},
		{"runs", []string{"run-newest"}},
		{"signals", []string{"art-1", "q-1", "doc-1", "lnk-1", "pr-42"}},
		{"all", []string{"run-newest", "art-1", "sum-1", "q-1", "doc-1", "turn-old", "lnk-1", "pr-42"}},
	}
	for _, tc := range cases {
		eff := p.Do(page.Command{Name: "filter"}, s)
		if len(eff) == 0 {
			t.Fatalf("filter command should emit status effect")
		}
		f := p.Facts(s)
		if f.Extra["category"] != tc.cat {
			t.Fatalf("category = %q, want %q", f.Extra["category"], tc.cat)
		}
		var ids []string
		for i := range f.Cursor.Size {
			p.Do(page.Select{Index: i}, s)
			ids = append(ids, p.Facts(s).Focused.ID)
		}
		if strings.Join(ids, ",") != strings.Join(tc.wantIDs, ",") {
			t.Fatalf("category %s ids = %v, want %v", tc.cat, ids, tc.wantIDs)
		}
	}

	// Backward cycle with Column{-1} wraps All -> Signals
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Extra["category"]; got != "signals" {
		t.Fatalf("Column(-1) from all = %q, want signals", got)
	}

	// Direct jump with Category(3) -> Runs
	p.Do(Category(3), s)
	if got := p.Facts(s).Extra["category"]; got != "runs" {
		t.Fatalf("Category(3) = %q, want runs", got)
	}
}

func TestSearchFilteringAndClear(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 24}, s)

	// Type "auth" via Search Rune intents -> matches sum-1, q-1, turn-old
	for _, ch := range "auth" {
		p.Do(page.Search{Rune: ch}, s)
	}
	f := p.Facts(s)
	if f.Search == nil || f.Search.Text != "auth" {
		t.Fatalf("search box = %+v, want auth", f.Search)
	}
	if f.Cursor.Size != 3 {
		t.Fatalf("search 'auth' size = %d, want 3 (sum-1, q-1, turn-old)", f.Cursor.Size)
	}

	// Multi-token search narrows further: "auth sonnet" -> turn-old only
	p.Do(page.Search{Paste: " sonnet"}, s)
	f = p.Facts(s)
	if f.Cursor.Size != 1 || f.Focused.ID != "turn-old" {
		t.Fatalf("search 'auth sonnet' = size:%d id:%q, want 1 turn-old", f.Cursor.Size, f.Focused.ID)
	}

	// Clear restores all 8 rows
	p.Do(page.Search{Op: "clear"}, s)
	if got := p.Facts(s).Cursor.Size; got != 8 {
		t.Fatalf("after clear size = %d, want 8", got)
	}
}

func TestEnterOpensShowAndRefreshReruns(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 24}, s)

	// Row 0 is run-newest
	eff := p.Do(page.Command{Name: "open"}, s)
	if len(eff) != 1 {
		t.Fatalf("open effects = %v, want 1", eff)
	}
	open, ok := eff[0].(page.Open)
	if !ok || open.Ref != (domain.Ref{Kind: "run", ID: "run-newest"}) {
		t.Fatalf("open effect = %#v, want Open{run:run-newest}", eff[0])
	}

	// Pressing `r` on a pipeline run re-runs its pipeline with taskId
	eff = p.Do(page.Command{Name: "refresh"}, s)
	runEff, ok := eff[0].(page.Run)
	if !ok || runEff.Action != "pipeline.run" || runEff.Args["id"] != "pipe-deploy" || runEff.Args["taskId"] != "task-deploy" {
		t.Fatalf("refresh on run = %#v, want pipeline.run for pipe-deploy", eff)
	}

	// Row 2 is sum-1 (summary_report with paneId=pane-1)
	p.Do(page.Select{Index: 2}, s)
	eff = p.Do(page.Command{Name: "refresh"}, s)
	runEff, ok = eff[0].(page.Run)
	if !ok || runEff.Action != "summary.refresh" || runEff.Args["paneId"] != "pane-1" {
		t.Fatalf("refresh on summary = %#v, want summary.refresh pane-1", eff)
	}

	// Row 4 is doc-1 (generic signal) -> global summary.refresh
	p.Do(page.Select{Index: 4}, s)
	eff = p.Do(page.Command{Name: "refresh"}, s)
	runEff, ok = eff[0].(page.Run)
	if !ok || runEff.Action != "summary.refresh" || len(runEff.Args) != 0 {
		t.Fatalf("refresh on doc = %#v, want global summary.refresh", eff)
	}

	// Finished with error reports status error
	eff = p.Do(page.Finished{Action: "pipeline.run", Err: errors.New("boom")}, s)
	st, ok := eff[0].(page.Status)
	if !ok || !st.IsErr || !strings.Contains(st.Text, "boom") {
		t.Fatalf("Finished err = %#v, want error status", eff)
	}
}

func TestViewportJumpRootAndShow(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	// Height 11 -> listAvail = 11 - 6 - 1 = 4 visible rows out of 8
	p.Do(page.Settle{W: 120, H: 11}, s)

	c := p.Facts(s).Cursor
	if !c.HasViewport || !c.InHistory || c.ViewTop != 0 || c.ViewBottom != 3 {
		t.Fatalf("initial viewport = [%d,%d] has=%v hist=%v, want [0,3] true true", c.ViewTop, c.ViewBottom, c.HasViewport, c.InHistory)
	}

	// Select bottom row -> viewport shifts to [4, 7]
	p.Do(page.Select{Index: 7}, s)
	c = p.Facts(s).Cursor
	if c.At != 7 || c.ViewTop != 4 || c.ViewBottom != 7 {
		t.Fatalf("bottom viewport = at:%d [%d,%d], want at:7 [4,7]", c.At, c.ViewTop, c.ViewBottom)
	}

	// JumpRoot(-1) jumps from pr-42 (yesterday) back to row 0 (today)
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Focused.ID; got != "run-newest" {
		t.Fatalf("JumpRoot(-1) = %q, want run-newest", got)
	}
	// JumpRoot(+1) jumps to pr-42 (yesterday)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "pr-42" {
		t.Fatalf("JumpRoot(+1) = %q, want pr-42", got)
	}

	// Filter to Runs, then Show a signal record -> switches to All and selects it
	p.Do(Category(int(catRuns)), s)
	p.Do(page.Show{Record: domain.Record{Kind: "document", ID: "doc-1"}}, s)
	if f := p.Facts(s); f.Extra["category"] != "all" || f.Focused.ID != "doc-1" {
		t.Fatalf("Show cross-category = cat:%q id:%q, want all doc-1", f.Extra["category"], f.Focused.ID)
	}
}

func TestOptOutFeatureFlag(t *testing.T) {
	s := sampleSnapshot()
	s.flags = map[string]bool{"ui.activity_page": false}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 24}, s)

	f := p.Facts(s)
	if f.HasFocused || f.Cursor.Size != 0 || f.Extra["disabled"] != "true" {
		t.Fatalf("disabled facts = focused:%v size:%d extra:%v", f.HasFocused, f.Cursor.Size, f.Extra)
	}

	// Enter opens setting:ui.activity_page so user can re-enable it
	eff := p.Do(page.Command{Name: "open"}, s)
	open, ok := eff[0].(page.Open)
	if !ok || open.Ref != (domain.Ref{Kind: "setting", ID: "ui.activity_page"}) {
		t.Fatalf("disabled enter = %#v, want Open{setting:ui.activity_page}", eff)
	}

	// Draw renders the opt-out notice
	scr := render.NewScreen(120, 24)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 120, H: 24}, Palette: pal, Live: true}, s)
	out := screenText(scr)
	if !strings.Contains(out, "ui.activity_page") {
		t.Fatalf("disabled draw missing setting notice:\n%s", out)
	}
}

func TestDrawWideDetailPreviewStarGutterAndFocusColorHygiene(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	p.Do(page.Settle{W: 130, H: 28}, s)

	scr := render.NewScreen(130, 28)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 130, H: 28}, Palette: pal, Live: true}, s)
	out := screenText(scr)

	for _, want := range []string{
		"Activity & Background History",
		"All (8)",
		"Summaries (1)",
		"Turns (1)",
		"Runs (1)",
		"Signals (5)",
		"★ ", // fixed 2-cell star gutter for starred run-newest
		"Deploy Staging Pipeline",
		"2m ago",
		"running",
		// Right-hand detail preview pane content
		"run:run-newest",
		"Bright Core",
		"Ship v2.4",
		"3.7s", // summed durationMs (1200 + 2500)
		"PREVIEW",
		"Step 1 [passed]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("wide draw missing %q\n%s", want, out)
		}
	}

	// Verify exclusive Focus color hygiene: when Live=false, zero cells may use Focus or FocusBg
	scrUnfocused := render.NewScreen(130, 28)
	scrUnfocused.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scrUnfocused, Area: render.Rect{X: 0, Y: 0, W: 130, H: 28}, Palette: pal, Live: false}, s)
	for y := range 28 {
		for x := range 130 {
			cell := scrUnfocused.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.FG == pal.FocusBg || cell.BG == pal.FocusBg {
				t.Fatalf("unfocused draw leaked exclusive Focus color at (%d,%d): %+v", x, y, cell)
			}
		}
	}
}

func TestDrawNarrowAndEmptyStates(t *testing.T) {
	// Empty snapshot on wide screen
	empty := fakeSnap{}
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 20}, empty)
	scr := render.NewScreen(120, 20)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 120, H: 20}, Palette: pal, Live: true}, empty)
	out := screenText(scr)
	if !strings.Contains(out, "No activity recorded yet") {
		t.Fatalf("empty state draw missing message:\n%s", out)
	}
	if !strings.Contains(out, "EVENT DETAILS") {
		t.Fatalf("wide empty state missing preview placeholder:\n%s", out)
	}

	// Narrow screen with populated snapshot omits right preview cleanly
	s := sampleSnapshot()
	p.Do(page.Settle{W: 72, H: 18}, s)
	scrNarrow := render.NewScreen(72, 18)
	scrNarrow.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scrNarrow, Area: render.Rect{X: 0, Y: 0, W: 72, H: 18}, Palette: pal, Live: true}, s)
	narrowOut := screenText(scrNarrow)
	if !strings.Contains(narrowOut, "Deploy Staging Pipeline") {
		t.Fatalf("narrow draw missing timeline item:\n%s", narrowOut)
	}
	if strings.Contains(narrowOut, "PREVIEW") {
		t.Fatalf("narrow draw should hide right-hand preview pane:\n%s", narrowOut)
	}

	// Search empty state
	for _, ch := range "zzzz-nomatch" {
		p.Do(page.Search{Rune: ch}, s)
	}
	scrSearchEmpty := render.NewScreen(100, 18)
	scrSearchEmpty.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scrSearchEmpty, Area: render.Rect{X: 0, Y: 0, W: 100, H: 18}, Palette: pal, Live: true}, s)
	if got := screenText(scrSearchEmpty); !strings.Contains(got, "zzzz-nomatch") {
		t.Fatalf("search empty state missing query hint:\n%s", got)
	}
}

func TestSpecKeysAndEncapsulationSanity(t *testing.T) {
	spec := Spec()
	keys := map[string]bool{}
	for _, k := range spec.Keys {
		keys[k.Name] = true
		if k.Mode != "normal" {
			t.Errorf("key %q mode = %q, want normal", k.Name, k.Mode)
		}
	}
	for _, want := range []string{"enter", "f", "tab", "backtab", "r", "R"} {
		if !keys[want] {
			t.Errorf("missing expected page-local key %q", want)
		}
	}
	// Verify zero-value Page does not panic before Settle
	var zero Page
	s := sampleSnapshot()
	_ = zero.Facts(s)
	_ = zero.Do(page.Command{Name: "filter"}, s)
	scr := render.NewScreen(100, 20)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	zero.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 100, H: 20}, Palette: pal, Live: true}, s)
	if zero.Facts(s).Cursor.Size == 0 {
		t.Fatalf("zero-value Page should still render summaries category after filter")
	}
	_ = vt.AttrBold
}

func TestClickCategoryChipsAndTimelineRows(t *testing.T) {
	s := sampleSnapshot()
	p := Spec().New()
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 120, H: 24}, s)

	sc := render.NewScreen(120, 24)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 120, H: 24}, Palette: pal, Live: true}, s)

	var rowHit, sigTab render.HitZone
	for y := range 24 {
		for x := range 120 {
			hz, ok := sc.HitAt(x, y)
			if !ok {
				continue
			}
			if hz.Kind == "row" && hz.Index == 3 && rowHit.Kind == "" {
				rowHit = hz
			}
			if hz.Kind == "tab" && hz.ID == "signals" && sigTab.Kind == "" {
				sigTab = hz
			}
		}
	}
	if rowHit.Kind != "row" || sigTab.Kind != "tab" {
		t.Fatalf("missing hits: row=%+v sigTab=%+v", rowHit, sigTab)
	}
	p.Do(page.Click{Kind: rowHit.Kind, ID: rowHit.ID, Index: rowHit.Index}, s)
	if got := p.Facts(s).Cursor.At; got != 3 {
		t.Fatalf("after clicking row 3: at=%d, want 3", got)
	}
	p.Do(page.Click{Kind: sigTab.Kind, ID: sigTab.ID, Index: sigTab.Index}, s)
	if f := p.Facts(s); f.Extra["category"] != "signals" || f.Cursor.At != 0 {
		t.Fatalf("after clicking signals tab: cat=%q at=%d, want signals/0", f.Extra["category"], f.Cursor.At)
	}
}

func TestARunningStepKeepsItsDurationMoving(t *testing.T) {
	run := domain.Record{Kind: "run", ID: "run-1", Props: map[string]any{"title": "Build", "status": "running"}}
	s := fakeSnap{records: []domain.Record{run}, latest: map[string][]domain.Record{"run": {run}}, runs: map[string]page.RunInfo{"run-1": {Ticking: true}}}
	p := Spec().New()
	draw := func() time.Time {
		p.Do(page.Settle{W: 120, H: 20}, s)
		scr, pal := render.NewScreen(120, 20), render.DefaultPalette()
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 20}, Palette: pal, Live: true}, s)
		return p.(page.Waker).WakeAt()
	}
	if at := draw(); !at.Equal(s.Now().Add(time.Second)) {
		t.Errorf("next redraw at %v", at)
	}
	s.runs["run-1"] = page.RunInfo{}
	if at := draw(); !at.IsZero() {
		t.Errorf("a finished run still redraws, at %v", at)
	}
}
