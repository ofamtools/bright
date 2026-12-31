// Package pipelines is the Pipelines (classic) and Lanes pages. How they look is in view.json.
package pipelines

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	runsTop  = 6
	belowRun = 10
)

// Page holds the declarative hosts and focus state for the classic Pipelines and Lanes pages.
type Page struct {
	shown                                          *projection
	pending                                        <-chan *projection
	requested, published                           string
	controls                                       string
	expansion, generation                          uint64
	resume                                         json.RawMessage
	revealAfter                                    page.Intent
	host, tabsHost, lanesHost, runsHost, stepsHost *declarative.Host
	pipe                                           int
	stepsFocus, runsFocus                          bool
	expanded                                       map[string]bool
	lastW, lastH, scrolloff                        int
	wake                                           time.Time
	lanesOnly                                      bool
}

// Spec registers the classic Pipelines page (`pipelines_before`).
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return newPage(false) },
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
		New: func() page.Page { return newPage(true) },
		Keys: []page.Key{
			{Name: "space", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "toggle_lane"}},
			{Name: "enter", Mode: "normal", When: "laneHasChildren==true", EndsCount: true, Intent: page.Command{Name: "toggle_lane"}},
		},
	}
}

func newPage(lanesOnly bool) *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("pipelines view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{expanded: map[string]bool{}, lanesOnly: lanesOnly}
	laneView := parts["lanes"]
	if lanesOnly {
		laneView = parts["lanes_only"]
	}
	p.lanesHost = declarative.New(declarative.Spec{
		View: laneView, Arrange: presenter.NewList, MinW: 30, MinH: 10, Chrome: lanesAround, Margin: lanesOnly,
		Read: p.readLanes, Stamp: p.laneStamp, Do: noop,
		Painters: map[string]declarative.Painter{"lane_dots": func(at declarative.Place) {
			rec := p.lanesHost.Record(at.Line)
			page.DrawRightDots(at.Canvas.Screen, at.Rect.X+12, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
		}},
	})
	if lanesOnly {
		p.host = p.lanesHost
		return p
	}
	p.tabsHost = declarative.New(declarative.Spec{
		View: parts["tabs"], Arrange: presenter.NewList, Read: p.readTabs, Do: noop,
		Painters: map[string]declarative.Painter{"tab_hit": func(at declarative.Place) {
			if pipes := p.pipelines(at.Snapshot); at.Line >= 0 && at.Line < len(pipes) {
				at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "page", Kind: "tab", ID: pipes[at.Line].ID, Index: at.Line})
			}
		}},
	})
	p.runsHost = declarative.New(declarative.Spec{
		View: parts["runs"], Arrange: presenter.NewList, Chrome: 2, Read: p.readRuns, Stamp: p.runStamp, Do: noop,
		Painters: map[string]declarative.Painter{"run_dots": func(at declarative.Place) {
			if runs := p.runs(at.Snapshot); at.Line >= 0 && at.Line < len(runs) {
				run := runs[at.Line]
				at.Canvas.Screen.MarkRecord(run, render.Rect{X: at.Canvas.Area.X + 3, Y: at.Rect.Y, W: at.Canvas.Area.W - 6, H: 1})
				page.DrawRightDots(at.Canvas.Screen, at.Rect.X+10, at.Rect.X+at.Rect.W-1, at.Rect.Y, run, at.Back, at.Canvas.Palette, at.Snapshot)
			}
		}},
	})
	p.stepsHost = declarative.New(declarative.Spec{View: parts["steps"], Arrange: presenter.NewList, Chrome: 3, Read: p.readSteps, Do: noop})
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, MinW: 30, MinH: 10, Chrome: 12, Read: p.readPage, Do: noop,
		Painters: map[string]declarative.Painter{"tabs": p.drawTabs, "sections": p.drawSections},
	})
	return p
}

func (p *Page) WakeAt() time.Time { return p.wake }
func AddStep() page.Command       { return page.Command{Name: "add"} }
func PickStepKind() page.Command  { return page.Command{Name: "pick_step_kind"} }
func EditStep() page.Command      { return page.Command{Name: "edit_step"} }
func TogglePause() page.Command   { return page.Command{Name: "pause_toggle"} }
func Switch(index int) page.Command {
	return page.Command{Name: "pipeline", N: index}
}

func fits(w, h int) bool { return w >= 30 && h >= 10 }

func (p *Page) lanesFocusActive(s page.Snapshot) bool {
	return (p.lanesOnly || (p.lanesFirstEnabled(s) && !p.stepsFocus && !p.runsFocus)) && len(p.buildLaneRows(s)) > 0
}

func hostIdx(h *declarative.Host, n int) int {
	if h != nil {
		if i, ok := h.Current(); ok {
			return at(i, n)
		}
	}
	return 0
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.prepare(s, false)
	if p.lanesOnly {
		return p.laneFacts(s)
	}
	p.lanesHost.Refresh(s)
	p.runsHost.Refresh(s)
	p.stepsHost.Refresh(s)
	pipes, runs, lanes := p.pipelines(s), p.runs(s), p.buildLaneRows(s)
	f := page.Facts{ModeFor: "*", Extra: map[string]string{}, Cursor: page.Cursor{Chrome: 12, RowHeight: 1, HasViewport: true}}
	if len(pipes) > 0 {
		f.Focused, f.HasFocused = pipes[at(p.pipe, len(pipes))], true
		f.Extra["pipeline"] = f.Focused.ID
	}
	if len(runs) > 0 {
		f.Extra["run"] = runs[hostIdx(p.runsHost, len(runs))].ID
	}
	switch {
	case p.stepsFocus:
		steps, cur := p.stepRecords(s), p.stepsHost.Facts(s).Cursor
		if len(steps) > 0 {
			f.Focused = steps[at(cur.At, len(steps))]
		}
		f.Extra["focus"] = "steps"
		f.Cursor.At, f.Cursor.Size, f.Cursor.ViewTop, f.Cursor.ViewBottom = cur.At, len(steps), cur.ViewTop, cur.ViewBottom
	case p.lanesFirstEnabled(s) && len(lanes) > 0 && !p.runsFocus:
		cur := p.lanesHost.Facts(s).Cursor
		idx := at(cur.At, len(lanes))
		f.Focused, f.HasFocused, f.Extra["focus"] = lanes[idx].lane, true, "lanes"
		if lanes[idx].hasChildren {
			f.Extra["laneHasChildren"] = "true"
		}
		f.Cursor.At, f.Cursor.Size, f.Cursor.ViewTop, f.Cursor.ViewBottom = idx, len(lanes), cur.ViewTop, cur.ViewBottom
	case len(runs) > 0:
		cur := p.runsHost.Facts(s).Cursor
		f.Extra["focus"] = "runs"
		f.Cursor.At, f.Cursor.Size, f.Cursor.ViewTop, f.Cursor.ViewBottom = cur.At, len(runs), cur.ViewTop, cur.ViewBottom
	default:
		f.Extra["focus"], f.Cursor.At, f.Cursor.Size = "pipelines", at(p.pipe, len(pipes)), len(pipes)
		if len(pipes) > 0 {
			f.Cursor.ViewBottom = len(pipes) - 1
		}
	}
	if !p.stepsFocus {
		f.NewKind = "pipeline"
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	settle, settling := in.(page.Settle)
	if settling {
		p.lastW = settle.W
	}
	switch action := in.(type) {
	case page.Show, page.Reveal:
		p.prepare(s, true)
		if p.pending != nil {
			p.revealAfter = in
			if reveal, ok := action.(page.Reveal); ok && reveal.Record.Kind == "lane" && p.lanesFirstEnabled(s) {
				p.expandParents(reveal.Record, s)
			}
			return nil
		}
	default:
		p.prepare(s, settling)
	}
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		switch {
		case p.lanesOnly || p.lanesFocusActive(s):
			p.lanesHost.Do(in, s)
		case p.stepsFocus:
			p.stepsHost.Do(in, s)
		case len(p.runs(s)) > 0:
			p.runsHost.Do(in, s)
		default:
			p.pipe = in.Index
		}
		p.resettle(s)
	case page.JumpRoot:
		if lanes := p.buildLaneRows(s); (p.lanesOnly || p.lanesFocusActive(s)) && len(lanes) > 0 {
			next := jumpRoot(hostIdx(p.lanesHost, len(lanes)), len(lanes), in.Delta, func(i int) bool { return lanes[i].depth == 0 })
			p.lanesHost.Do(page.Select{Index: next}, s)
			p.resettle(s)
		}
	case page.Column:
		if p.lanesOnly {
			p.foldLane(in.Step > 0, s)
		} else if n := len(p.pipelines(s)); n > 0 {
			p.selectPipeline(((p.pipe+in.Step)%n + n) % n)
		}
	case page.Click:
		return p.click(in, s)
	case page.Show, page.Reveal:
		p.position(in, s)
	case page.Settle:
		p.settle(in, s)
	}
	return nil
}

func (p *Page) position(in page.Intent, s page.Snapshot) {
	switch in := in.(type) {
	case page.Show:
		p.stepsFocus = false
		if i := slices.IndexFunc(p.pipelines(s), func(r domain.Record) bool { return r.ID == in.Record.ID }); i >= 0 {
			p.selectPipeline(i)
		}
	case page.Reveal:
		p.reveal(in.Record, s)
	}
}

func (p *Page) resettle(s page.Snapshot) {
	if fits(p.lastW, p.lastH) {
		p.settle(page.Settle{W: p.lastW, H: p.lastH, Scrolloff: p.scrolloff}, s)
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	if in.Kind == "action" && in.ID == "archive_merged" {
		return []page.Effect{page.Run{Action: "lane.archive_finished"}}
	}
	switch in.Kind {
	case "tab":
		if n := len(p.pipelines(s)); n > 0 && in.Index >= 0 && in.Index < n {
			p.stepsFocus = false
			p.selectPipeline(in.Index)
		}
	case "region":
		p.stepsFocus = in.ID == "steps"
		if in.ID != "pipelines" {
			p.runsFocus = in.ID == "runs"
		}
	case "lane_toggle":
		p.stepsFocus, p.runsFocus = false, false
		if lanes := p.buildLaneRows(s); len(lanes) > 0 {
			idx := findLaneIdx(lanes, in.ID, in.Index)
			p.lanesHost.Do(page.Select{Index: idx}, s)
			p.toggleLaneAt(lanes, idx)
		}
	case "row":
		switch in.ID {
		case "step":
			p.stepsFocus, p.runsFocus = true, false
			p.stepsHost.Do(page.Select{Index: in.Index}, s)
		case "run":
			p.stepsFocus, p.runsFocus = false, true
			p.runsHost.Do(page.Select{Index: in.Index}, s)
		default:
			p.stepsFocus, p.runsFocus = false, false
			if lanes := p.buildLaneRows(s); len(lanes) > 0 {
				idx := findLaneIdx(lanes, in.ID, in.Index)
				p.lanesHost.Do(page.Select{Index: idx}, s)
				if in.Double {
					p.toggleLaneAt(lanes, idx)
				}
			}
		}
	}
	p.resettle(s)
	return nil
}

func findLaneIdx(lanes []laneRow, id string, index int) int {
	if id != "" && id != "lane" {
		if found := slices.IndexFunc(lanes, func(r laneRow) bool { return r.lane.ID == id }); found >= 0 {
			return found
		}
	}
	return at(index, len(lanes))
}

func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "lane" {
		p.revealLane(rec, s)
		return
	}
	// A delayed reveal can refer to a row that has since disappeared.
	// Only switch pipelines and reset their cursors after finding it.
	match := func(r domain.Record) bool { return r.ID == rec.ID }
	for i, pipe := range p.pipelines(s) {
		var host *declarative.Host
		var index int
		switch rec.Kind {
		case "pipeline":
			if !match(pipe) {
				continue
			}
		case "run":
			host, index = p.runsHost, slices.IndexFunc(p.runsFor(pipe, s), match)
		case "step":
			host, index = p.stepsHost, slices.IndexFunc(p.stepsFor(pipe, s), match)
		default:
			return
		}
		if index < 0 {
			continue
		}
		p.selectPipeline(i)
		p.stepsFocus, p.runsFocus = rec.Kind == "step", true
		if host != nil {
			host.Do(page.Select{Index: index}, s)
		}
		return
	}
}

func (p *Page) toggleLaneAt(lanes []laneRow, idx int) {
	if idx < 0 || idx >= len(lanes) || !lanes[idx].hasChildren {
		return
	}
	if p.expanded == nil {
		p.expanded = map[string]bool{}
	}
	p.expansion++
	p.expanded[lanes[idx].lane.ID] = !p.expanded[lanes[idx].lane.ID]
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
		if lanes := p.buildLaneRows(s); len(lanes) > 0 {
			p.toggleLaneAt(lanes, hostIdx(p.lanesHost, len(lanes)))
			p.resettle(s)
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
				Title: "Add Step to " + pipe.Title(), Hint: "Choose step kind (no JSON editing required)", Arg: "add_kind",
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
			kind := cmp.Or(c.Arg, "agent")
			args := map[string]any{"pipelineId": pipe.ID, "stepKind": kind}
			if kind == "gate" {
				args["expect"] = "APPROVE"
			}
			return []page.Effect{page.Ask{Action: "pipeline.add_step", Args: args}}
		}
	case "edit_step":
		if steps := p.stepRecords(s); len(steps) > 0 {
			return []page.Effect{page.Form{Record: steps[hostIdx(p.stepsHost, len(steps))]}}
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
	run := runs[hostIdx(p.runsHost, len(runs))]
	action := "pipeline.pause"
	if run.StringProp("status") == "paused" {
		action = "pipeline.resume"
	}
	return []page.Effect{page.Run{Action: action, Args: map[string]any{"runId": run.ID}}}
}

func (p *Page) moveStep(delta int, s page.Snapshot) []page.Effect {
	steps := p.stepRecords(s)
	if len(steps) == 0 {
		return nil
	}
	pipe, _ := p.selected(s)
	cur := hostIdx(p.stepsHost, len(steps))
	p.stepsHost.Do(page.Select{Index: at(cur+delta, len(steps))}, s)
	dir := "down"
	if delta < 0 {
		dir = "up"
	}
	return []page.Effect{page.Run{Action: "step.move", Args: map[string]any{"id": steps[cur].ID, "direction": dir, "pipelineId": pipe.ID}}}
}

func (p *Page) selectPipeline(index int) {
	p.pipe = index
	if p.runsHost != nil {
		p.runsHost.Reset()
	}
	if p.stepsHost != nil {
		p.stepsHost.Reset()
	}
}

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	p.lastW, p.lastH, p.scrolloff = in.W, in.H, in.Scrolloff
	if p.lanesOnly {
		p.lanesHost.Do(in, s)
		return
	}
	p.host.Do(in, s)
	if _, ok := p.selected(s); !ok || !fits(in.W, in.H) {
		return
	}
	lanes, runs := p.buildLaneRows(s), p.runs(s)
	lay := p.layoutMetrics(s, in.H, len(lanes), len(runs), p.lanesFirstEnabled(s))
	if lay.showLanes && lay.laneRows > 0 {
		p.lanesHost.Do(page.Settle{W: in.W, H: lay.laneRows + 2}, s)
	}
	if len(runs) > 0 && lay.runRows > 0 {
		p.runsHost.Do(page.Settle{W: in.W, H: lay.runRows + 2}, s)
	}
	p.stepsHost.Do(page.Settle{W: in.W, H: max(4, in.H-lay.stepsHdrY)}, s)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.prepare(s, true)
	p.host.Draw(c, s)
}

func (p *Page) Keep(s page.Snapshot) any {
	p.prepare(s, false)
	if p.resume != nil {
		return p.resume
	}
	var exp []value.Field
	for k, v := range p.expanded {
		if v {
			exp = append(exp, declarative.Flag(k, true))
		}
	}
	out := p.lanesHost.Keep(s, value.Field{Name: "expanded", Value: value.ObjectOf(exp...)})
	if p.lanesOnly {
		return out
	}
	pipeID := ""
	if sel, ok := p.selected(s); ok {
		pipeID = sel.ID
	}
	return append(out,
		declarative.Text("pipe", pipeID), declarative.Flag("onSteps", p.stepsFocus), declarative.Flag("onRuns", p.runsFocus),
		value.Field{Name: "runs", Value: value.ObjectOf(p.runsHost.Keep(s)...)},
		value.Field{Name: "steps", Value: value.ObjectOf(p.stepsHost.Keep(s)...)},
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	if _, ok := page.Background(s); ok {
		p.resume = slices.Clone(raw)
		p.restore(raw, s, true)
		return
	}
	p.restore(raw, s, false)
}

func (p *Page) restore(raw json.RawMessage, s page.Snapshot, expandOnly bool) {
	var k struct {
		Pipe        string          `json:"pipe"`
		OnSteps     bool            `json:"onSteps"`
		OnRuns      bool            `json:"onRuns"`
		Expanded    map[string]bool `json:"expanded"`
		Runs, Steps json.RawMessage
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	if expandOnly || p.shown == nil {
		maps.Copy(p.expanded, k.Expanded)
		p.expansion++
		if expandOnly {
			return
		}
	}
	p.lanesHost.Resume(raw, s)
	if p.lanesOnly {
		return
	}
	if i := slices.IndexFunc(p.pipelines(s), func(r domain.Record) bool { return r.ID == k.Pipe }); i >= 0 {
		p.pipe = i
	}
	p.runsHost.Resume(k.Runs, s)
	p.stepsHost.Resume(k.Steps, s)
	p.stepsFocus, p.runsFocus = k.OnSteps, k.OnRuns
}

func (p *Page) selected(s page.Snapshot) (domain.Record, bool) {
	pipes := p.pipelines(s)
	if len(pipes) == 0 {
		return domain.Record{}, false
	}
	return pipes[at(p.pipe, len(pipes))], true
}

func (p *Page) runs(s page.Snapshot) []domain.Record {
	pipe, ok := p.selected(s)
	if !ok {
		return nil
	}
	return p.runsFor(pipe, s)
}

func (p *Page) runsFor(pipe domain.Record, s page.Snapshot) []domain.Record {
	if p.shown != nil {
		return p.shown.runs(pipe.ID)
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
	return p.stepsFor(pipe, s)
}

func (p *Page) stepsFor(pipe domain.Record, s page.Snapshot) []domain.Record {
	if p.shown != nil {
		return p.shown.stepRecords(pipe.ID)
	}
	if from, can := s.(page.StoredSteps); can {
		return from.StepRecords(pipe)
	}
	return nil
}

func (p *Page) pipelines(s page.Snapshot) []domain.Record {
	if p.shown != nil {
		return p.shown.pipelines()
	}
	return slices.Collect(s.Records("pipeline"))
}
func at(i, n int) int { return max(0, min(i, n-1)) }

func jumpRoot(cur, n, delta int, isRoot func(int) bool) int {
	step := 1
	if delta < 0 {
		step, delta = -1, -delta
	}
	for i := cur + step; i >= 0 && i < n && delta > 0; i += step {
		if isRoot(i) {
			cur = i
			delta--
		}
	}
	return cur
}
