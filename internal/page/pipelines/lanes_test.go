package pipelines

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakePipeSnap struct {
	page.Snapshot
	pipes      []domain.Record
	runs       []domain.Record
	lanes      []domain.Record
	docs       []domain.Record
	graphs     map[domain.Ref]page.Graph
	steps      []page.Step
	paneTitles map[string]string
	flags      map[string]bool
}

func (fakePipeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (fakePipeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (f *fakePipeSnap) Records(kind string) iter.Seq[domain.Record] {
	switch kind {
	case "pipeline":
		return slices.Values(f.pipes)
	case "run":
		return slices.Values(f.runs)
	case "lane":
		return slices.Values(f.lanes)
	case "document":
		return slices.Values(f.docs)
	default:
		return slices.Values([]domain.Record(nil))
	}
}
func (f *fakePipeSnap) Graph(ref domain.Ref, _ int) page.Graph {
	if f.graphs != nil {
		return f.graphs[ref]
	}
	return page.Graph{}
}
func (f *fakePipeSnap) StepRecords(domain.Record) []domain.Record { return nil }
func (f *fakePipeSnap) Steps(domain.Record) []page.Step           { return f.steps }
func (f *fakePipeSnap) Run(domain.Record) page.RunInfo            { return page.RunInfo{} }
func (f *fakePipeSnap) Starred(domain.Record) bool                { return false }
func (f *fakePipeSnap) Style(string) (string, string)             { return "⚡", "emerald" }
func (f *fakePipeSnap) Search() string                            { return "" }
func (f *fakePipeSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.DefaultFilterModes()[0]
}
func (f *fakePipeSnap) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (f *fakePipeSnap) PaneTitle(id string) string              { return f.paneTitles[id] }
func (f *fakePipeSnap) Flag(k string, fallback bool) bool {
	if v, ok := f.flags[k]; ok {
		return v
	}
	return fallback
}

func TestPipelinesLanesAccordionAndSegmentedBar(t *testing.T) {
	p := Spec().New().(*Page)
	s := &fakePipeSnap{
		pipes: []domain.Record{
			{Kind: "pipeline", ID: "pipe-1", Props: map[string]any{"title": "TDD Flow", "description": "Standard 6-step pipeline"}},
		},
		steps: []page.Step{
			{Name: "Spec", Kind: "agent", Harness: "claude", Detail: "Write spec"},
			{Name: "Build", Kind: "agent", Harness: "codex", Detail: "Implement"},
		},
		lanes: []domain.Record{
			{Kind: "lane", ID: "l-root", Props: map[string]any{"title": "Ship Mouse & UI", "laneStatus": "running"}},
			{Kind: "lane", ID: "l-sub-1", Props: map[string]any{"title": "SGR Mouse Core", "laneStatus": "done", "parentId": "l-root", "paneId": "pane-1"}},
			{Kind: "lane", ID: "l-sub-2", Props: map[string]any{"title": "Tasks Hub Polish", "laneStatus": "running", "parentId": "l-root", "paneId": "pane-2"}},
			{Kind: "lane", ID: "l-sub-3", Props: map[string]any{"title": "Pipelines Accordion", "laneStatus": "planned", "parentId": "l-root"}},
			{Kind: "lane", ID: "l-root-2", Props: map[string]any{"title": "Secondary Cleanup", "laneStatus": "planned"}},
		},
		paneTitles: map[string]string{
			"pane-1": "Claude Worker 1",
			"pane-2": "Codex Worker 2",
		},
		flags: map[string]bool{
			"ui.pipelines_lanes_first": true,
		},
	}

	scr := render.NewScreen(130, 34)
	pal := render.DefaultPalette()
	draw := func() []string {
		scr.BeginFrame(pal.Bg)
		p.Do(page.Settle{W: 130, H: 34}, s)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 130, H: 34}, Palette: pal, Live: true}, s)
		lines := make([]string, 34)
		for y := 0; y < 34; y++ {
			var b strings.Builder
			for x := 0; x < 130; x++ {
				r := scr.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				b.WriteRune(r)
			}
			lines[y] = strings.TrimRight(b.String(), " ")
		}
		return lines
	}

	// 1. Collapsed by default: shows root lanes + segmented bar + completion ratio (1/3), NOT children yet.
	lines := draw()
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "LANES · FOCUSED") || !strings.Contains(joined, "Ship Mouse & UI") || !strings.Contains(joined, "1/3") {
		t.Fatalf("expected Lanes accordion header + root lane + 1/3 ratio:\n%s", joined)
	}
	if strings.Contains(joined, "SGR Mouse Core") {
		t.Fatalf("expected child sublanes collapsed initially:\n%s", joined)
	}
	// Verify segmented bar cells exist on root lane row with distinct horizontal bar glyphs & status colors (done=Emerald ━, running=Amber ━, planned=Muted ─).
	rootY := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Ship Mouse & UI") })
	if rootY < 0 {
		t.Fatalf("root lane row missing")
	}
	seenDone, seenRun, seenPlan := false, false, false
	for x := 40; x < 125; x++ {
		c := scr.CellAt(x, rootY)
		if c.Rune == '━' && c.FG == pal.StatusColor("done") {
			seenDone = true
		}
		if c.Rune == '━' && c.FG == pal.StatusColor("running") {
			seenRun = true
		}
		if c.Rune == '─' && c.FG == pal.Muted {
			seenPlan = true
		}
	}
	if !seenDone || !seenRun || !seenPlan {
		t.Errorf("segmented bar missing status colors (done=%v run=%v planned=%v) on row: %q", seenDone, seenRun, seenPlan, lines[rootY])
	}
	// Uniform unit width + left alignment: 3-sublane root and 1-sublane root share the exact same unit width
	// and start at the same left column, with the 1-sublane lane ending early.
	root2Y := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Secondary Cleanup") })
	if root2Y < 0 {
		t.Fatalf("second root lane row missing")
	}
	firstBarCol := func(y int) (first, count int) {
		first = -1
		for x := 40; x < 120; x++ {
			r := scr.CellAt(x, y).Rune
			if r == '━' || r == '─' || r == '┄' {
				if first < 0 {
					first = x
				}
				count++
			}
		}
		return first, count
	}
	c1, n1 := firstBarCol(rootY)
	c2, n2 := firstBarCol(root2Y)
	if c1 != c2 || c1 < 0 {
		t.Errorf("expected left-aligned uniform bars: root1 col=%d root2 col=%d", c1, c2)
	}
	if n1 != n2*3 {
		t.Errorf("expected uniform unit width (3-unit bar %d cells == 3 * 1-unit bar %d cells)", n1, n2)
	}

	// 2. Click chevron toggle (lane_toggle) expands accordion tree, revealing child rows with status on LEFT then name + pane!
	var toggleZ render.HitZone
	foundToggle := false
	for x := 0; x < 40; x++ {
		if z, ok := scr.HitAt(x, rootY); ok && z.Kind == "lane_toggle" {
			toggleZ = z
			foundToggle = true
			break
		}
	}
	if !foundToggle {
		t.Fatalf("expected lane_toggle hit zone on root lane chevron row %d: %q", rootY, lines[rootY])
	}
	p.Do(page.Click{Kind: toggleZ.Kind, ID: toggleZ.ID, Index: toggleZ.Index}, s)
	lines = draw()
	joined = strings.Join(lines, "\n")
	for _, want := range []string{"SGR Mouse Core", "Tasks Hub Polish", "Pipelines Accordion", "Claude Worker 1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expanded accordion missing %q:\n%s", want, joined)
		}
	}
	// Verify child layout has status on the LEFT of the sublane name!
	subLine := lines[slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Tasks Hub Polish") })]
	stPos := strings.Index(subLine, "running")
	namePos := strings.Index(subLine, "Tasks Hub Polish")
	if stPos < 0 || namePos < 0 || stPos >= namePos {
		t.Errorf("expected status ('running') to the LEFT of sublane name in %q", subLine)
	}

	// 3. JumpRoot moves cleanly between root lanes.
	p.Do(page.JumpRoot{Delta: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "l-root-2" {
		t.Errorf("JumpRoot(+1) focused %q, want l-root-2", f.Focused.ID)
	}

	// 4. Tab still focuses Steps immediately (preserving TestAddStepForm contract).
	p.Do(page.Command{Name: "focus"}, s)
	if f := p.Facts(s); f.Extra["focus"] != "steps" {
		t.Errorf("tab focus = %q, want steps", f.Extra["focus"])
	}
}

func TestPipelinesLanesInlineDossierPreview(t *testing.T) {
	p := Spec().New().(*Page)
	doc := domain.Record{
		Kind: "document",
		ID:   "doc-plan-1",
		Props: map[string]any{
			"title": "Wave 4D Dossier",
			"body":  "# Plan\nVerify contractSHA and loopback hooks cleanly.",
		},
	}
	rootRef := domain.Ref{Kind: "lane", ID: "l-root"}
	s := &fakePipeSnap{
		pipes: []domain.Record{
			{Kind: "pipeline", ID: "pipe-1", Props: map[string]any{"title": "TDD Flow"}},
		},
		lanes: []domain.Record{
			{Kind: "lane", ID: "l-root", Props: map[string]any{"title": "Wave 4D Lane", "laneStatus": "running"}},
			{Kind: "lane", ID: "l-sub-1", Props: map[string]any{"title": "Contract Hooks", "laneStatus": "done", "parentId": "l-root", "summary": "SHA-256 lock + loopback cap"}},
			{Kind: "lane", ID: "l-other", Props: map[string]any{"title": "Unfocused Lane", "laneStatus": "planned", "summary": "Should stay hidden until focused"}},
		},
		graphs: map[domain.Ref]page.Graph{
			rootRef: {
				Direct: []page.Neighbor{
					{Record: doc, Direction: "out", Edge: "plan"},
				},
			},
		},
		flags: map[string]bool{
			"ui.pipelines_lanes_first": true,
		},
	}

	scr := render.NewScreen(130, 34)
	pal := render.DefaultPalette()
	draw := func() string {
		scr.BeginFrame(pal.Bg)
		p.Do(page.Settle{W: 130, H: 34}, s)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 130, H: 34}, Palette: pal, Live: true}, s)
		var out strings.Builder
		for y := 0; y < 34; y++ {
			for x := 0; x < 130; x++ {
				r := scr.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				out.WriteRune(r)
			}
			out.WriteByte('\n')
		}
		return out.String()
	}

	// Focused root lane shows linked dossier preview; unfocused collapsed lane's summary stays hidden.
	frame := draw()
	if !strings.Contains(frame, "▤ Wave 4D Dossier") || !strings.Contains(frame, "Plan") {
		t.Fatalf("expected inline dossier preview for focused root lane:\n%s", frame)
	}
	if strings.Contains(frame, "Should stay hidden until focused") {
		t.Fatalf("unfocused collapsed lane should not render dossier preview:\n%s", frame)
	}

	// Expand root lane and focus child sublane -> both expanded root dossier AND focused child summary show!
	p.Do(page.Command{Name: "toggle_lane"}, s)
	p.Do(page.Select{Index: 1}, s)
	frame = draw()
	if !strings.Contains(frame, "▤ Wave 4D Dossier") {
		t.Fatalf("expected expanded root lane to keep showing inline dossier preview:\n%s", frame)
	}
	if !strings.Contains(frame, "SHA-256 lock + loopback cap") {
		t.Fatalf("expected focused child sublane summary preview:\n%s", frame)
	}
}

func TestPipelinesLanesEffectiveRankAndDistinctDoneVsMergedSegments(t *testing.T) {
	p := Spec().New().(*Page)
	s := &fakePipeSnap{
		pipes: []domain.Record{
			{Kind: "pipeline", ID: "pipe-1", Props: map[string]any{"title": "TDD Flow"}},
		},
		lanes: []domain.Record{
			{Kind: "lane", ID: "l-idle", Props: map[string]any{"title": "Idle Planned", "laneStatus": "planned"}},
			{Kind: "lane", ID: "l-parent", Props: map[string]any{"title": "Planned Root With Active Child", "laneStatus": "planned"}},
			{Kind: "lane", ID: "l-kid-run", Props: map[string]any{"title": "Active Worker", "laneStatus": "running", "parentId": "l-parent"}},
			{Kind: "lane", ID: "l-kid-done", Props: map[string]any{"title": "Done Worker", "laneStatus": "done", "parentId": "l-parent"}},
			{Kind: "lane", ID: "l-kid-merged", Props: map[string]any{"title": "Merged Worker", "laneStatus": "merged", "parentId": "l-parent"}},
		},
		flags: map[string]bool{"ui.pipelines_lanes_first": true},
	}

	rows := p.buildLaneRows(s)
	if len(rows) != 2 {
		t.Fatalf("expected 2 root rows, got %d", len(rows))
	}
	if rows[0].lane.ID != "l-parent" {
		t.Fatalf("expected planned root with running child ranked first, got %q", rows[0].lane.ID)
	}
	if rows[0].doneCount != 2 || rows[0].totalCount != 3 || rows[0].allMerged || !rows[0].hasRunning {
		t.Fatalf("unexpected row stats: done=%d total=%d allMerged=%v hasRunning=%v", rows[0].doneCount, rows[0].totalCount, rows[0].allMerged, rows[0].hasRunning)
	}

	scr := render.NewScreen(130, 24)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: 130, H: 24}, s)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 130, H: 24}, Palette: pal, Live: true}, s)

	// Find row with Planned Root With Active Child and assert distinct done vs merged segment colors.
	var rowY = -1
	for y := 0; y < 24; y++ {
		var line strings.Builder
		for x := 0; x < 130; x++ {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			line.WriteRune(r)
		}
		if strings.Contains(line.String(), "Planned Root With Active Child") {
			rowY = y
			break
		}
	}
	if rowY < 0 {
		t.Fatal("root lane row not rendered")
	}
	seenDone, seenMerged, seenRun := false, false, false
	for x := 40; x < 125; x++ {
		c := scr.CellAt(x, rowY)
		if c.Rune == '━' && c.FG == pal.StatusColor("done") {
			seenDone = true
		}
		if c.Rune == '━' && c.FG == pal.StatusColor("merged") {
			seenMerged = true
		}
		if c.Rune == '━' && c.FG == pal.StatusColor("running") {
			seenRun = true
		}
	}
	if !seenDone || !seenMerged || !seenRun {
		t.Fatalf("expected distinct done=%v merged=%v running=%v segment colors", seenDone, seenMerged, seenRun)
	}
}

func TestPipelinesLanesHeaderShowsMergedReadyBadgeOnlyForFullyMergedTrees(t *testing.T) {
	renderHeader := func(lanes []domain.Record) string {
		p := Spec().New().(*Page)
		s := &fakePipeSnap{
			pipes: []domain.Record{{Kind: "pipeline", ID: "pipe-1", Props: map[string]any{"title": "TDD Flow"}}},
			lanes: lanes,
			flags: map[string]bool{"ui.pipelines_lanes_first": true},
		}
		scr := render.NewScreen(140, 24)
		pal := render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		p.Do(page.Settle{W: 140, H: 24}, s)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 24}, Palette: pal, Live: true}, s)
		var out strings.Builder
		for y := 0; y < 10; y++ {
			for x := 0; x < 140; x++ {
				r := scr.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				out.WriteRune(r)
			}
			out.WriteByte('\n')
		}
		return out.String()
	}

	// Done-only & partial merge trees must NOT show merged ready badge.
	noReady := renderHeader([]domain.Record{
		{Kind: "lane", ID: "d-root", Props: map[string]any{"title": "Done Root", "laneStatus": "done"}},
		{Kind: "lane", ID: "p-root", Props: map[string]any{"title": "Partial Root", "laneStatus": "running"}},
		{Kind: "lane", ID: "p-kid", Props: map[string]any{"title": "Merged Kid", "laneStatus": "merged", "parentId": "p-root"}},
	})
	if strings.Contains(noReady, "merged ready (A)") {
		t.Fatalf("done-only and partial trees must not show merged ready badge:\n%s", noReady)
	}

	// Two fully merged trees show `2 merged ready (A)` badge.
	twoReady := renderHeader([]domain.Record{
		{Kind: "lane", ID: "m1-root", Props: map[string]any{"title": "Merged Tree One", "laneStatus": "merged"}},
		{Kind: "lane", ID: "m1-kid", Props: map[string]any{"title": "Merged Kid One", "laneStatus": "merged", "parentId": "m1-root"}},
		{Kind: "lane", ID: "m2-root", Props: map[string]any{"title": "Merged Tree Two", "laneStatus": "merged"}},
		{Kind: "lane", ID: "d-root", Props: map[string]any{"title": "Still Done Only", "laneStatus": "done"}},
	})
	if !strings.Contains(twoReady, "2 merged ready (A)") {
		t.Fatalf("expected `2 merged ready (A)` badge in Pipelines Lanes header:\n%s", twoReady)
	}
}
