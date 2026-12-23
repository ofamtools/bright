package pipelines

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

// world has pipelines p0 and p1. Only p0 has runs, and each has the same steps.
type world struct {
	page.Snapshot // unused methods
	runs, steps   int
}

func (w world) Records(kind string) iter.Seq[domain.Record] {
	if kind == "pipeline" {
		return slices.Values([]domain.Record{{Kind: kind, ID: "p0"}, {Kind: kind, ID: "p1"}})
	}
	return slices.Values(records("run", w.runs))
}

func (w world) StepRecords(domain.Record) []domain.Record { return records("step", w.steps) }
func (w world) Steps(domain.Record) []page.Step           { return make([]page.Step, w.steps) }
func (w world) Run(domain.Record) page.RunInfo            { return page.RunInfo{} }
func (w world) Starred(domain.Record) bool                { return false }
func (w world) Style(string) (icon, color string)         { return "◆", "cyan" }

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
