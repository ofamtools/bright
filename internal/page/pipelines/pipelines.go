// Package pipelines is the Pipelines page: a tab per pipeline, a matrix of its runs, and
// the steps of the selected run.
package pipelines

import (
	"cmp"
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

// Page holds the state. A search can hide rows for a while, so pipe, run and step stay as
// chosen and are only fitted to the rows when read. The lists hold the scroll positions.
type Page struct {
	pipe, run, step   int
	stepsFocus        bool
	runRows, stepRows list.List
	lastW, lastH      int
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{} },
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "focus"}},
			{Name: "o", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: AddStep()},
			{Name: "J", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: page.Command{Name: "move", N: 1}},
			{Name: "K", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: page.Command{Name: "move", N: -1}},
		},
	}
}

// AddStep is the command that asks for a new step of the selected pipeline.
func AddStep() page.Command { return page.Command{Name: "add"} }

// Switch is the command that selects the pipeline at index and keeps the rest as it is.
// Show also goes to its first run.
func Switch(index int) page.Command { return page.Command{Name: "pipeline", N: index} }

// Facts names the selected pipeline and run in Extra, for the shell's own actions.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	pipes := pipelines(s)
	runs := p.runs(s)
	f := page.Facts{Extra: map[string]string{}}
	if len(pipes) > 0 {
		f.Focused, f.HasFocused = pipes[at(p.pipe, len(pipes))], true
		f.Extra["pipeline"] = f.Focused.ID
	}
	if len(runs) > 0 {
		f.Extra["run"] = runs[at(p.run, len(runs))].ID
	}
	f.Cursor = page.Cursor{Chrome: 12, RowHeight: 1, HasViewport: true}
	switch {
	case p.stepsFocus:
		steps := p.stepRecords(s)
		if len(steps) > 0 {
			f.Focused = steps[at(p.step, len(steps))]
		}
		f.Extra["focus"] = "steps"
		vt, vb := p.stepRows.ViewRange(len(steps))
		f.Cursor.At, f.Cursor.Size = p.step, len(steps)
		f.Cursor.ViewTop, f.Cursor.ViewBottom = vt, vb
	case len(runs) > 0:
		f.Extra["focus"] = "runs"
		vt, vb := p.runRows.ViewRange(len(runs))
		f.Cursor.At, f.Cursor.Size = p.run, len(runs)
		f.Cursor.ViewTop, f.Cursor.ViewBottom = vt, vb
	default:
		f.Extra["focus"] = "pipelines"
		f.Cursor.At, f.Cursor.Size = p.pipe, len(pipes)
		if len(pipes) > 0 {
			f.Cursor.ViewTop, f.Cursor.ViewBottom = 0, len(pipes)-1
		}
	}
	if !p.stepsFocus {
		f.NewKind = "pipeline"
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		switch {
		case p.stepsFocus:
			p.step = in.Index
		case len(p.runs(s)) > 0:
			p.run = in.Index
		default:
			p.pipe = in.Index
		}
		if fits(p.lastW, p.lastH) {
			p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
		}
	case page.Column:
		if n := len(pipelines(s)); n > 0 {
			p.selectPipeline(((p.pipe+in.Step)%n + n) % n)
		}
	case page.Show:
		p.stepsFocus = false
		if i := slices.IndexFunc(pipelines(s), func(r domain.Record) bool { return r.ID == in.Record.ID }); i >= 0 {
			p.selectPipeline(i)
		}
	case page.Settle:
		p.settle(in, s)
	}
	return nil
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "focus":
		p.stepsFocus = !p.stepsFocus
		return []page.Effect{page.Status{Text: fmt.Sprintf("Pipelines focus -> steps=%v", p.stepsFocus)}}
	case "pipeline":
		p.pipe = c.N
	case "add":
		if pipe, ok := p.selected(s); ok {
			return []page.Effect{page.Ask{Action: "step.create", Args: map[string]any{"pipelineId": pipe.ID}}}
		}
	case "move":
		return p.moveStep(c.N, s)
	}
	return nil
}

// moveStep reorders the focused step, and the cursor follows it.
func (p *Page) moveStep(delta int, s page.Snapshot) []page.Effect {
	steps := p.stepRecords(s)
	if len(steps) == 0 {
		return nil
	}
	pipe, _ := p.selected(s)
	step := steps[at(p.step, len(steps))]
	p.step = at(p.step+delta, len(steps))
	direction := "down"
	if delta < 0 {
		direction = "up"
	}
	return []page.Effect{page.Run{Action: "step.move", Args: map[string]any{"id": step.ID, "direction": direction, "pipelineId": pipe.ID}}}
}

func (p *Page) selectPipeline(index int) { p.pipe, p.run, p.step = index, 0, 0 }

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	p.lastW, p.lastH = in.W, in.H
	pipe, ok := p.selected(s)
	if !ok || !fits(in.W, in.H) {
		return
	}
	runs, steps := len(p.runs(s)), len(s.Steps(pipe))
	p.runRows.Select(p.run, runs)
	p.runRows.Settle(runs, max(1, runLines(in.H)))
	p.stepRows.Select(p.step, steps)
	p.stepRows.Settle(steps, max(1, in.H-1-p.stepsTop(in.H, runs)))
}

func (p *Page) selected(s page.Snapshot) (domain.Record, bool) {
	pipes := pipelines(s)
	if len(pipes) == 0 {
		return domain.Record{}, false
	}
	return pipes[at(p.pipe, len(pipes))], true
}

// runs are the selected pipeline's runs, in ID order.
func (p *Page) runs(s page.Snapshot) []domain.Record {
	pipe, ok := p.selected(s)
	if !ok {
		return nil
	}
	var out []domain.Record
	for run := range s.Records("run") {
		if run.StringProp("pipelineId") == pipe.ID {
			out = append(out, run)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Record) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func (p *Page) stepRecords(s page.Snapshot) []domain.Record {
	pipe, ok := p.selected(s)
	if !ok {
		return nil
	}
	return s.StepRecords(pipe)
}

func pipelines(s page.Snapshot) []domain.Record { return slices.Collect(s.Records("pipeline")) }

// at is row i of n, or the nearest one.
func at(i, n int) int { return max(0, min(i, n-1)) }
