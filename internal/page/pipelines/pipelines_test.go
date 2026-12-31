package pipelines

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// world has pipelines p0 and p1. Only p0 has runs, and each has the same steps.
type world struct {
	page.Snapshot // unused methods
	runs, steps   int
}

func (world) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (world) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w world) Records(kind string) iter.Seq[domain.Record] {
	if kind == "pipeline" {
		return slices.Values([]domain.Record{{Kind: kind, ID: "p0"}, {Kind: kind, ID: "p1"}})
	}
	if kind == "run" {
		return slices.Values(records("run", w.runs))
	}
	return slices.Values([]domain.Record(nil))
}

func (w world) StepRecords(domain.Record) []domain.Record { return records("step", w.steps) }
func (w world) Steps(domain.Record) []page.Step           { return make([]page.Step, w.steps) }
func (w world) Run(domain.Record) page.RunInfo            { return page.RunInfo{} }
func (w world) Starred(domain.Record) bool                { return false }
func (w world) Style(string) (icon, color string)         { return "◆", "cyan" }
func (w world) Flag(_ string, fallback bool) bool         { return fallback }
func (w world) Search() string                            { return "" }
func (w world) FilterMode(string) domain.FilterModeSpec   { return domain.DefaultFilterModes()[0] }
func (w world) Record(domain.Ref) (domain.Record, bool)   { return domain.Record{}, false }
func (w world) PaneTitle(string) string                   { return "" }

func records(kind string, n int) []domain.Record {
	var out []domain.Record
	for i := range n {
		out = append(out, domain.Record{Kind: kind, ID: fmt.Sprintf("%s-%02d", kind, i), Props: map[string]any{"pipelineId": "p0"}})
	}
	return out
}

var focus = page.Command{Name: "focus"}

func TestMotionsFollowTheFocus(t *testing.T) {
	s, p := world{runs: 4, steps: 3}, Spec().New()
	p.Do(page.Select{Index: 2}, s)
	if f := p.Facts(s); f.Extra["focus"] != "runs" || f.Extra["run"] != "run-02" || f.Focused.ID != "p0" || f.NewKind != "pipeline" {
		t.Fatalf("the page must open on the runs, got %+v", f)
	}
	p.Do(focus, s)
	p.Do(page.Select{Index: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "step-01" || f.Extra["run"] != "run-02" || f.Cursor.Size != 3 || f.NewKind != "" {
		t.Fatalf("the steps must have their own cursor, got %+v", f)
	}
	p.Do(page.Column{Step: -1}, s)
	if f := p.Facts(s); f.Extra["pipeline"] != "p1" || f.Cursor.At != 0 || f.Extra["focus"] != "steps" {
		t.Fatalf("a column motion must wrap to the last pipeline and its first step, got %+v", f)
	}
	p.Do(focus, s)
	if f := p.Facts(s); f.Extra["focus"] != "pipelines" || f.Cursor.Size != 2 {
		t.Fatalf("without runs, motions must go through the pipelines, got %+v", f)
	}
}

func TestShowStartsOverAndSwitchDoesNot(t *testing.T) {
	s, p := world{runs: 4, steps: 3}, Spec().New()
	p.Do(page.Select{Index: 2}, s)
	p.Do(focus, s)
	p.Do(Switch(1), s)
	p.Do(Switch(0), s)
	if f := p.Facts(s); f.Extra["run"] != "run-02" || f.Extra["focus"] != "steps" {
		t.Fatalf("Switch must keep the run and the focus, got %+v", f)
	}
	p.Do(page.Show{Record: domain.Record{ID: "p0"}}, s)
	if f := p.Facts(s); f.Extra["run"] != "run-00" || f.Extra["focus"] != "runs" {
		t.Fatalf("Show must go to the first run, got %+v", f)
	}
}

func TestStepCommandsAskTheShell(t *testing.T) {
	s, p := world{steps: 3}, Spec().New()
	p.Do(focus, s)
	want := []page.Effect{page.Ask{Action: "step.create", Args: map[string]any{"pipelineId": "p0"}}}
	if got := p.Do(AddStep(), s); !reflect.DeepEqual(got, want) {
		t.Fatalf("add asked for %v, want %v", got, want)
	}
	want = []page.Effect{page.Run{Action: "step.move", Args: map[string]any{"id": "step-00", "direction": "down", "pipelineId": "p0"}}}
	if got := p.Do(page.Command{Name: "move", N: 1}, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("move asked for %v, want %v", got, want)
	}
	if at := p.Facts(s).Cursor.At; at != 1 {
		t.Fatalf("the cursor must follow the moved step, got row %d", at)
	}
	if got := p.Do(page.Command{Name: "move", N: 1}, world{}); got != nil {
		t.Fatalf("there is no step to move, got %v", got)
	}
}

// The shell sends Settle before Draw, and Draw then shows the cursor's row.
func TestRunsAndStepsScrollToTheirCursors(t *testing.T) {
	const w, h = 100, 30
	s, p, sc := world{runs: 50, steps: 50}, Spec().New(), render.NewScreen(w, h)
	last := func(y int) {
		t.Helper()
		p.Do(page.Select{Index: 49}, s)
		p.Do(page.Settle{W: w, H: h}, s)
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
		if got := sc.CellAt(3, y).Rune; got != '▌' {
			t.Fatalf("line %d must be the focused last row, got %q", y, got)
		}
	}
	last(h - belowRun - 1)
	p.Do(focus, s)
	last(h - 2)
}

type richWorld struct {
	page.Snapshot
	runList   []domain.Record
	stepRecs  []domain.Record
	stepSpecs []page.Step
}

func (richWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (richWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w richWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "pipeline" {
		return slices.Values([]domain.Record{{Kind: "pipeline", ID: "p0", Props: map[string]any{"title": "Ship Feature"}}})
	}
	if kind == "run" {
		return slices.Values(w.runList)
	}
	return slices.Values([]domain.Record(nil))
}
func (w richWorld) StepRecords(domain.Record) []domain.Record { return w.stepRecs }
func (w richWorld) Steps(domain.Record) []page.Step           { return w.stepSpecs }
func (w richWorld) Run(r domain.Record) page.RunInfo {
	return page.RunInfo{Task: r.Title(), Header: "Run " + r.ID}
}
func (w richWorld) Starred(domain.Record) bool              { return false }
func (w richWorld) Style(string) (icon, color string)       { return "⚡", "emerald" }
func (w richWorld) Flag(_ string, fallback bool) bool       { return fallback }
func (w richWorld) Search() string                          { return "" }
func (w richWorld) FilterMode(string) domain.FilterModeSpec { return domain.DefaultFilterModes()[0] }
func (w richWorld) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (w richWorld) PaneTitle(string) string                 { return "" }

func TestGuidedStepPickerEditAndVisualBadges(t *testing.T) {
	s := richWorld{
		stepRecs: []domain.Record{
			{Kind: "step", ID: "st-1", Props: map[string]any{"name": "Implement feature", "stepKind": "agent", "harness": "claude"}},
			{Kind: "step", ID: "st-2", Props: map[string]any{"name": "Run tests", "stepKind": "shell", "command": "go test ./..."}},
		},
		stepSpecs: []page.Step{
			{Name: "Implement feature", Kind: "agent", Harness: "claude", Detail: "Build cleanly"},
			{Name: "Run tests", Kind: "shell", Detail: "go test ./..."},
		},
	}
	p := Spec().New()
	p.Do(focus, s)

	// Guided step kind picker (a)
	effs := p.Do(PickStepKind(), s)
	if len(effs) != 1 {
		t.Fatalf("PickStepKind returned %d effects, want 1", len(effs))
	}
	pk, ok := effs[0].(page.Pick)
	if !ok || pk.Arg != "add_kind" || len(pk.Choices) != 4 {
		t.Fatalf("unexpected step kind picker: %+v", effs[0])
	}

	// Choosing a step kind asks for pipeline.add_step with stepKind pre-populated
	wantAsk := []page.Effect{page.Ask{Action: "pipeline.add_step", Args: map[string]any{"pipelineId": "p0", "stepKind": "shell"}}}
	if got := p.Do(page.Command{Name: "add_kind", Arg: "shell"}, s); !reflect.DeepEqual(got, wantAsk) {
		t.Fatalf("add_kind asked for %+v, want %+v", got, wantAsk)
	}

	// Edit focused step opens structured record Form (no raw JSON)
	wantForm := []page.Effect{page.Form{Record: s.stepRecs[0]}}
	if got := p.Do(EditStep(), s); !reflect.DeepEqual(got, wantForm) {
		t.Fatalf("EditStep asked for %+v, want %+v", got, wantForm)
	}

	// Visual badge format matches human-friendly "[agent · claude]" and "[shell]"
	if got := formatStepBadge(s.stepSpecs[0]); got != "[agent · claude]" {
		t.Fatalf("agent badge = %q, want [agent · claude]", got)
	}
	if got := formatStepBadge(s.stepSpecs[1]); got != "[shell]" {
		t.Fatalf("shell badge = %q, want [shell]", got)
	}
}

func TestTogglePauseDispatchesPauseAndResumeForFocusedRun(t *testing.T) {
	s := richWorld{
		runList: []domain.Record{
			{Kind: "run", ID: "run-01", Props: map[string]any{"pipelineId": "p0", "status": "running"}},
			{Kind: "run", ID: "run-02", Props: map[string]any{"pipelineId": "p0", "status": "paused"}},
		},
	}
	p := Spec().New()

	// Focused on running run-01 -> pipeline.pause
	wantPause := []page.Effect{page.Run{Action: "pipeline.pause", Args: map[string]any{"runId": "run-01"}}}
	if got := p.Do(TogglePause(), s); !reflect.DeepEqual(got, wantPause) {
		t.Fatalf("pause effect = %+v, want %+v", got, wantPause)
	}

	// Select paused run-02 -> pipeline.resume
	p.Do(page.Select{Index: 1}, s)
	wantResume := []page.Effect{page.Run{Action: "pipeline.resume", Args: map[string]any{"runId": "run-02"}}}
	if got := p.Do(TogglePause(), s); !reflect.DeepEqual(got, wantResume) {
		t.Fatalf("resume effect = %+v, want %+v", got, wantResume)
	}
}

func TestClickTabsRunsAndStepsMovesFocusAndCursor(t *testing.T) {
	const w, h = 110, 28
	s, p, sc := world{runs: 3, steps: 3}, Spec().New(), render.NewScreen(w, h)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: w, H: h}, s)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)

	// Click step row 2 -> moves focus to steps and selects step 2.
	var stepHit, runHit, tabHit render.HitZone
	for y := range h {
		for x := range w {
			hz, ok := sc.HitAt(x, y)
			if !ok {
				continue
			}
			if hz.Kind == "row" && hz.ID == "step" && hz.Index == 2 && stepHit.Kind == "" {
				stepHit = hz
			}
			if hz.Kind == "row" && hz.ID == "run" && hz.Index == 1 && runHit.Kind == "" {
				runHit = hz
			}
			if hz.Kind == "tab" && hz.Index == 1 && tabHit.Kind == "" {
				tabHit = hz
			}
		}
	}
	if stepHit.Kind == "" || runHit.Kind == "" || tabHit.Kind == "" {
		t.Fatalf("missing hit zones: step=%+v run=%+v tab=%+v", stepHit, runHit, tabHit)
	}

	p.Do(page.Click{Kind: stepHit.Kind, ID: stepHit.ID, Index: stepHit.Index}, s)
	if f := p.Facts(s); f.Extra["focus"] != "steps" || f.Cursor.At != 2 || f.Focused.ID != "step-02" {
		t.Fatalf("after clicking step 2: %+v", f)
	}

	// Click run row 1 -> moves focus back to runs and selects run 1.
	p.Do(page.Click{Kind: runHit.Kind, ID: runHit.ID, Index: runHit.Index}, s)
	if f := p.Facts(s); f.Extra["focus"] != "runs" || f.Cursor.At != 1 || f.Extra["run"] != "run-01" {
		t.Fatalf("after clicking run 1: %+v", f)
	}

	// Click pipeline tab 1 -> switches to p1.
	p.Do(page.Click{Kind: tabHit.Kind, ID: tabHit.ID, Index: tabHit.Index}, s)
	if f := p.Facts(s); f.Extra["pipeline"] != "p1" {
		t.Fatalf("after clicking pipeline tab 1: %+v", f)
	}
}

func TestDelayedRevealOfRemovedRunKeepsCursor(t *testing.T) {
	p := Spec().New()
	s := world{runs: 30}
	room := page.Settle{W: 100, H: 24}
	p.Do(room, s)
	p.Do(page.Select{Index: 29}, s)
	before := p.Facts(s)
	s.runs--
	p.Do(page.Reveal{Record: domain.Record{Kind: "run", ID: before.Extra["run"]}}, s)
	p.Do(room, s)
	if got := p.Facts(s); got.Cursor.At != 28 || got.Extra["run"] != "run-28" || got.Cursor.ViewTop != before.Cursor.ViewTop {
		t.Fatalf("after removing run 29: %+v, want run 28 with top %d", got, before.Cursor.ViewTop)
	}
}
