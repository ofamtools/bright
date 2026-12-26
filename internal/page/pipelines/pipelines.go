// Package pipelines is the Pipelines page: a tab per pipeline, a matrix of its runs, and
// the steps of the selected run.
package pipelines

import (
	"cmp"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

// Page holds the state. A search can hide rows for a while, so pipe, run and step stay as
// chosen and are only fitted to the rows when read. The lists hold the scroll positions.
type Page struct {
	pipe, run, step, lane       int
	stepsFocus                  bool
	runsFocus                   bool // true when explicitly focused on pipeline runs while lanes are visible
	expanded                    map[string]bool
	laneRows, runRows, stepRows list.List
	lastW, lastH                int
	wake                        time.Time
	lanesOnly                   bool // the Lanes tab: no pipelines, runs or steps
}

// WakeAt asks for a redraw while the duration of a running step is on the screen.
func (p *Page) WakeAt() time.Time { return p.wake }

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{expanded: map[string]bool{}} },
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "focus"}},
			{Name: "space", Mode: "normal", When: "focus==lanes", EndsCount: true, Intent: page.Command{Name: "toggle_lane"}},
			{Name: "enter", Mode: "normal", When: "focus==lanes && laneHasChildren==true", EndsCount: true, Intent: page.Command{Name: "toggle_lane"}},
			{Name: "o", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: AddStep()},
			{Name: "a", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: PickStepKind()},
			{Name: "enter", Mode: "normal", When: "focus==steps && !dotFocused", EndsCount: true, Intent: EditStep()},
			{Name: "J", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: page.Command{Name: "move", N: 1}},
			{Name: "K", Mode: "normal", When: "focus==steps", EndsCount: true, Intent: page.Command{Name: "move", N: -1}},
			{Name: "P", Mode: "normal", When: "focus==runs", EndsCount: true, Intent: TogglePause()},
		},
	}
}

// LanesSpec registers the lanes as a page of their own.
func LanesSpec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{expanded: map[string]bool{}, lanesOnly: true} },
		Keys: []page.Key{
			{Name: "space", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "toggle_lane"}},
			{Name: "enter", Mode: "normal", When: "laneHasChildren==true", EndsCount: true, Intent: page.Command{Name: "toggle_lane"}},
		},
	}
}

func (p *Page) lanesFocusActive(s page.Snapshot) bool {
	if !p.lanesFirstEnabled(s) || p.stepsFocus || p.runsFocus {
		return false
	}
	return len(p.buildLaneRows(s)) > 0
}

// AddStep is the command that asks for a new step of the selected pipeline.
func AddStep() page.Command { return page.Command{Name: "add"} }

// PickStepKind opens the guided visual step-kind picker (agent, shell, gate, record)
// so users can add steps without ever editing raw JSON.
func PickStepKind() page.Command { return page.Command{Name: "pick_step_kind"} }

// EditStep opens the structured record form for the focused step (zero raw JSON).
func EditStep() page.Command { return page.Command{Name: "edit_step"} }

// TogglePause pauses a running pipeline run or resumes a paused one.
func TogglePause() page.Command { return page.Command{Name: "pause_toggle"} }

// Switch is the command that selects the pipeline at index and keeps the rest as it is.
// Show also goes to its first run.
func Switch(index int) page.Command { return page.Command{Name: "pipeline", N: index} }

// Facts names the selected pipeline and run in Extra, for the shell's own actions.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	if p.lanesOnly {
		return p.laneFacts(s)
	}
	pipes := pipelines(s)
	runs := p.runs(s)
	f := page.Facts{ModeFor: "*", Extra: map[string]string{}}
	if len(pipes) > 0 {
		f.Focused, f.HasFocused = pipes[at(p.pipe, len(pipes))], true
		f.Extra["pipeline"] = f.Focused.ID
	}
	if len(runs) > 0 {
		f.Extra["run"] = runs[at(p.run, len(runs))].ID
	}
	f.Cursor = page.Cursor{Chrome: 12, RowHeight: 1, HasViewport: true}
	lanes := p.buildLaneRows(s)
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
	case p.lanesFirstEnabled(s) && len(lanes) > 0 && !p.runsFocus:
		idx := at(p.lane, len(lanes))
		cur := lanes[idx]
		f.Focused, f.HasFocused = cur.lane, true
		f.Extra["focus"] = "lanes"
		if cur.hasChildren {
			f.Extra["laneHasChildren"] = "true"
		}
		vt, vb := p.laneRows.ViewRange(len(lanes))
		f.Cursor.At, f.Cursor.Size = idx, len(lanes)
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
		case p.lanesFocusActive(s):
			p.lane = in.Index
		case len(p.runs(s)) > 0:
			p.run = in.Index
		default:
			p.pipe = in.Index
		}
		if fits(p.lastW, p.lastH) {
			p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
		}
	case page.JumpRoot:
		if p.lanesFocusActive(s) {
			lanes := p.buildLaneRows(s)
			if len(lanes) > 0 {
				p.lane = list.JumpRootIndex(at(p.lane, len(lanes)), len(lanes), in.Delta, func(i int) bool {
					return lanes[i].depth == 0
				})
				if fits(p.lastW, p.lastH) {
					p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
				}
			}
		}
	case page.Column:
		if p.lanesOnly {
			p.foldLane(in.Step > 0, s)
			return nil
		}
		if n := len(pipelines(s)); n > 0 {
			p.selectPipeline(((p.pipe+in.Step)%n + n) % n)
		}
	case page.Click:
		switch in.Kind {
		case "tab":
			if n := len(pipelines(s)); n > 0 && in.Index >= 0 && in.Index < n {
				p.stepsFocus = false
				p.selectPipeline(in.Index)
				if fits(p.lastW, p.lastH) {
					p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
				}
			}
		case "region":
			switch in.ID {
			case "steps":
				p.stepsFocus = true
				p.runsFocus = false
			case "lanes":
				p.stepsFocus = false
				p.runsFocus = false
			case "runs":
				p.stepsFocus = false
				p.runsFocus = true
			case "pipelines":
				p.stepsFocus = false
			}
		case "lane_toggle":
			p.stepsFocus = false
			p.runsFocus = false
			lanes := p.buildLaneRows(s)
			if len(lanes) > 0 {
				p.lane = at(in.Index, len(lanes))
				p.toggleLaneAt(lanes, p.lane)
			}
			if fits(p.lastW, p.lastH) {
				p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
			}
		case "row":
			switch in.ID {
			case "lane":
				p.stepsFocus = false
				p.runsFocus = false
				lanes := p.buildLaneRows(s)
				if len(lanes) > 0 {
					p.lane = at(in.Index, len(lanes))
					if in.Double {
						p.toggleLaneAt(lanes, p.lane)
					}
				}
			case "step":
				p.stepsFocus = true
				p.runsFocus = false
				if steps := p.stepRecords(s); len(steps) > 0 {
					p.step = at(in.Index, len(steps))
				}
			case "run":
				p.stepsFocus = false
				p.runsFocus = true
				if runs := p.runs(s); len(runs) > 0 {
					p.run = at(in.Index, len(runs))
				}
			}
			if fits(p.lastW, p.lastH) {
				p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
			}
		}
	case page.Show:
		p.stepsFocus = false
		if i := slices.IndexFunc(pipelines(s), func(r domain.Record) bool { return r.ID == in.Record.ID }); i >= 0 {
			p.selectPipeline(i)
		}
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Settle:
		p.settle(in, s)
	}
	return nil
}

// reveal selects a pipeline, or the pipeline of a run or a step with that run or step. A
// lane is selected in the lanes above them.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "lane" {
		p.revealLane(rec, s)
		return
	}
	for i, pipe := range pipelines(s) {
		p.selectPipeline(i)
		p.stepsFocus, p.runsFocus = false, true
		switch rec.Kind {
		case "pipeline":
			if pipe.ID == rec.ID {
				return
			}
		case "run":
			if at := slices.IndexFunc(p.runs(s), func(r domain.Record) bool { return r.ID == rec.ID }); at >= 0 {
				p.run = at
				return
			}
		case "step":
			if at := slices.IndexFunc(p.stepRecords(s), func(r domain.Record) bool { return r.ID == rec.ID }); at >= 0 {
				p.step, p.stepsFocus = at, true
				return
			}
		}
	}
	p.selectPipeline(0)
}

func (p *Page) toggleLaneAt(lanes []laneRow, idx int) {
	if idx < 0 || idx >= len(lanes) {
		return
	}
	lr := lanes[idx]
	if !lr.hasChildren {
		return
	}
	if p.expanded == nil {
		p.expanded = map[string]bool{}
	}
	p.expanded[lr.lane.ID] = !p.expanded[lr.lane.ID]
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "focus":
		p.stepsFocus = !p.stepsFocus
		if !p.stepsFocus {
			p.runsFocus = false
		}
		if p.stepsFocus {
			return []page.Effect{page.Status{Text: "Pipelines -> Step Editor (a add · enter/e edit · J/K reorder · x detach · d del)"}}
		}
		if p.lanesFocusActive(s) {
			return []page.Effect{page.Status{Text: "Pipelines -> Lanes Accordion (space/enter expand · j/k navigate · {/} roots · tab steps)"}}
		}
		return []page.Effect{page.Status{Text: "Pipelines -> Runs Matrix (P pause/resume · r run · a approve · v pane · x cancel)"}}
	case "toggle_lane":
		lanes := p.buildLaneRows(s)
		if len(lanes) > 0 {
			p.toggleLaneAt(lanes, at(p.lane, len(lanes)))
			if fits(p.lastW, p.lastH) {
				p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
			}
		}
	case "pipeline":
		p.pipe = c.N
	case "add":
		if pipe, ok := p.selected(s); ok {
			return []page.Effect{page.Ask{Action: "step.create", Args: map[string]any{"pipelineId": pipe.ID}}}
		}
	case "pick_step_kind":
		if pipe, ok := p.selected(s); ok {
			return []page.Effect{page.Pick{
				Title: "Add Step to " + pipe.Title(),
				Hint:  "Choose step kind (no JSON editing required)",
				Arg:   "add_kind",
				Choices: []page.Choice{
					{ID: "agent", Label: "Agent Stage", Badge: "agent", Detail: "Spawn an AI agent harness (claude, codex, antigravity, omp) with a prompt", Color: "violet"},
					{ID: "shell", Label: "Shell Command", Badge: "shell", Detail: "Run a deterministic shell command (tests, build, lint, script)", Color: "blue"},
					{ID: "gate", Label: "Approval / Check Gate", Badge: "gate", Detail: "Pause for human QA approval (APPROVE) or match output text", Color: "amber"},
					{ID: "record", Label: "Catalog Action", Badge: "record", Detail: "Invoke any built-in bright action (e.g. task.complete, pr.create)", Color: "emerald"},
				},
			}}
		}
	case "add_kind":
		if pipe, ok := p.selected(s); ok {
			kind := c.Arg
			if kind == "" {
				kind = "agent"
			}
			args := map[string]any{"pipelineId": pipe.ID, "stepKind": kind}
			if kind == "gate" {
				args["expect"] = "APPROVE"
			}
			return []page.Effect{page.Ask{Action: "pipeline.add_step", Args: args}}
		}
	case "edit_step":
		steps := p.stepRecords(s)
		if len(steps) > 0 {
			step := steps[at(p.step, len(steps))]
			return []page.Effect{page.Form{Record: step}}
		}
		if pipe, ok := p.selected(s); ok {
			return []page.Effect{page.Ask{Action: "pipeline.add_step", Args: map[string]any{"pipelineId": pipe.ID}}}
		}
	case "pause_toggle":
		return p.togglePauseRun(s)
	case "move":
		return p.moveStep(c.N, s)
	}
	return nil
}

func (p *Page) togglePauseRun(s page.Snapshot) []page.Effect {
	runs := p.runs(s)
	if len(runs) == 0 {
		return []page.Effect{page.Status{Text: "No pipeline run selected to pause or resume", IsErr: true}}
	}
	run := runs[at(p.run, len(runs))]
	if run.StringProp("status") == "paused" {
		return []page.Effect{page.Run{Action: "pipeline.resume", Args: map[string]any{"runId": run.ID}}}
	}
	return []page.Effect{page.Run{Action: "pipeline.pause", Args: map[string]any{"runId": run.ID}}}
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
	if p.lanesOnly {
		rows := p.buildLaneRows(s)
		p.lane = at(p.lane, len(rows))
		p.laneRows.Select(p.lane, len(rows))
		p.laneRows.SettleWithScrolloff(len(rows), max(1, in.H-lanesAround), in.Scrolloff)
		return
	}
	pipe, ok := p.selected(s)
	if !ok || !fits(in.W, in.H) {
		return
	}
	lanes := p.buildLaneRows(s)
	runs, steps := len(p.runs(s)), len(s.Steps(pipe))
	lay := p.layoutMetrics(in.H, len(lanes), runs, p.lanesFirstEnabled(s))
	if len(lanes) > 0 && lay.laneRows > 0 {
		p.laneRows.Select(p.lane, len(lanes))
		p.laneRows.Settle(len(lanes), max(1, lay.laneRows))
	}
	p.runRows.Select(p.run, runs)
	p.runRows.Settle(runs, max(1, lay.runRows))
	p.stepRows.Select(p.step, steps)
	p.stepRows.Settle(steps, max(1, lay.stepRows))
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
