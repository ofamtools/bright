package pipelines

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

type fakePipeSnap struct {
	page.Snapshot
	pipes      []domain.Record
	runs       []domain.Record
	lanes      []domain.Record
	steps      []page.Step
	paneTitles map[string]string
	flags      map[string]bool
}

func (f *fakePipeSnap) Records(kind string) iter.Seq[domain.Record] {
	switch kind {
	case "pipeline":
		return slices.Values(f.pipes)
	case "run":
		return slices.Values(f.runs)
	case "lane":
		return slices.Values(f.lanes)
	default:
		return slices.Values([]domain.Record(nil))
	}
}
func (f *fakePipeSnap) StepRecords(domain.Record) []domain.Record { return nil }
func (f *fakePipeSnap) Steps(domain.Record) []page.Step           { return f.steps }
func (f *fakePipeSnap) Run(domain.Record) page.RunInfo            { return page.RunInfo{} }
func (f *fakePipeSnap) Starred(domain.Record) bool                { return false }
func (f *fakePipeSnap) Style(string) (string, string)             { return "⚡", "emerald" }
func (f *fakePipeSnap) Search() string                            { return "" }
func (f *fakePipeSnap) Record(domain.Ref) (domain.Record, bool)   { return domain.Record{}, false }
func (f *fakePipeSnap) PaneTitle(id string) string                { return f.paneTitles[id] }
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
