// Package runs is the Pipelines page: every run of every pipeline by what it needs, one run
// with its steps and what can be done about it, and the choices that a pipeline is made of.
// How it looks is in view.json.
package runs

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	viewList, viewRun, viewChange, viewOutput = "list", "run", "change", "output"
	sideSteps, sideRight                      = "steps", "right"
)

// Page keeps the sorted runs, the declarative hosts, and where the owner is in them.
type Page struct {
	listHost, runHost, runStepsHost, runSideHost, outputHost    *declarative.Host
	changeHost, changeHeadHost, changeStepsHost, changeSideHost *declarative.Host
	ruler                                                       *render.Screen
	data                                                        board
	stamp, view, focus, runID, side, saved, asked               string
	known                                                       reasons
	came                                                        []string
	open                                                        map[string]bool
	wasAt, marked, lastW, lastH, areaH, scrolloff, stateSeq     int
	out                                                         output
	edit                                                        editor
	wake                                                        time.Time
}

// Spec registers the page. Keys that a focused noun also binds stay here; the others are in
// minor.page.pipelines.
func Spec() page.Spec {
	var keys []page.Key
	for _, k := range []struct{ name, when, cmd string }{
		{"space", "view!=output", "space"},
		{"a", "view!=change", "yes"}, {"r", "on!=step", "again"}, {"x", "on!=step", "stop"},
		{"v", "on!=step", "agent"}, {"P", "on!=step", "pause"}, {"R", "on!=step", "resume"},
		{"a", "view==change", "add-guided"},
	} {
		keys = append(keys, page.Key{Name: k.name, Mode: "normal", When: k.when + " && !counting", EndsCount: true, Intent: page.Command{Name: k.cmd}})
	}
	return page.Spec{
		New:    func() page.Page { return newRunsPage() },
		Cycles: cycles.All(cycles.Pair(cycles.Split, "runsView==list || runsView==run || runsView==change", "focus", "focus")),
		Keys:   keys,
	}
}

func newRunsPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("runs view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{ruler: render.NewScreen(1, 1), view: viewList, side: sideSteps, open: map[string]bool{}, known: reasons{}}
	sub := func(name string, chrome int, stamp func(page.Snapshot) string, read func(page.Snapshot) declarative.Reading, painters map[string]declarative.Painter) *declarative.Host {
		return declarative.New(declarative.Spec{View: parts[name], Arrange: presenter.NewList, Chrome: chrome, Stamp: stamp, Read: read, Do: noop, Painters: painters})
	}
	pageHost := func(name string, chrome int, stamp func(page.Snapshot) string, read func(page.Snapshot) declarative.Reading, painters map[string]declarative.Painter) *declarative.Host {
		return declarative.New(declarative.Spec{View: parts[name], Arrange: presenter.NewList, MinW: 40, MinH: 12, Chrome: chrome, Stamp: stamp, Read: read, Do: noop, Painters: painters})
	}
	p.listHost = declarative.New(declarative.Spec{
		View: parts["list"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, MinW: 40, MinH: 12, Chrome: 5, Margin: true, Stamp: p.listStamp, Read: p.readList, Do: noop,
		Painters: map[string]declarative.Painter{
			"row_dots": func(at declarative.Place) {
				if rec := p.listHost.Record(at.Line); !rec.Ref().IsZero() {
					page.DrawRightDots(at.Canvas.Screen, at.Rect.X+10, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
				}
			},
		},
	})
	p.runHost = pageHost("run", 0, p.runStamp, p.readRunView, map[string]declarative.Painter{
		"detail_dots": func(at declarative.Place) {
			if r, ok := p.onRun(); ok {
				dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, r.record(), at.Back, at.Canvas.Palette, at.Snapshot)
			}
		},
		"run_body": p.drawRunBody,
	})
	p.runStepsHost = sub("run_steps", 1, p.runStepsStamp, p.readRunSteps, nil)
	p.runSideHost = sub("run_side", 0, p.runSideStamp, p.readRunSide, nil)
	p.outputHost = pageHost("output", 5, p.outputStamp, p.readOutput, nil)
	p.changeHost = pageHost("change", 0, p.changeStamp, p.readChange, map[string]declarative.Painter{"change_head": p.drawChangeHead, "change_body": p.drawChangeBody})
	p.changeHeadHost = sub("settings", 0, p.changeHeadStamp, p.readChangeHead, nil)
	p.changeStepsHost = sub("change_steps", 1, p.changeStepsStamp, p.readChangeSteps, nil)
	p.changeSideHost = sub("settings", 0, p.changeSideStamp, p.readChangeSide, nil)
	return p
}

func (p *Page) listStamp(s page.Snapshot) string {
	ver, search := int64(0), ""
	if s != nil {
		ver, search = page.Version(s, nounsShown...), s.Search()
	}
	w, _ := p.listHost.Size()
	return fmt.Sprintf("%s|%d|%d|%d|%d|%d|%q|%s", p.stamp, ver, p.stateSeq, w, p.lastW, p.listHost.At(), search, p.focus)
}

func (p *Page) runStamp(s page.Snapshot) string {
	ver, tick := int64(0), int64(0)
	if s != nil {
		ver, tick = page.Version(s, nounsShown...), s.Now().Unix()/5
	}
	return fmt.Sprintf("%s|%d|%d|%s|%s|%d|%d|%d|%d", p.stamp, ver, p.stateSeq, p.runID, p.side, p.marked, p.lastW, p.lastH, tick)
}

func (p *Page) runStepsStamp(_ page.Snapshot) string {
	return fmt.Sprintf("%s|%d|%s|%s", p.stamp, p.stateSeq, p.runID, p.side)
}

func (p *Page) runSideStamp(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, nounsShown...)
	}
	w, h := p.runSideHost.Size()
	return fmt.Sprintf("%s|%d|%d|%s|%s|%d|%d|%d|%d", p.stamp, ver, p.stateSeq, p.runID, p.side, p.runStepsHost.At(), p.marked, w, h)
}

func (p *Page) outputStamp(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "binding", "setting")
	}
	at, n := p.out.cursor()
	return fmt.Sprintf("%s|%d|%d|%s|%d|%d|%d|%d|%d", p.stamp, ver, p.stateSeq, p.runID, p.out.step(), at, n, p.lastW, p.lastH)
}

func (p *Page) changeStamp(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, nounsShown...)
	}
	at, n := p.edit.cursor()
	return fmt.Sprintf("%s|%d|%d|%s|%t|%d|%d|%d|%d|%d|%d",
		p.stamp, ver, p.stateSeq, p.edit.pipeline(), p.edit.onRight(), p.edit.leftAt(), p.edit.option(), at, n, p.lastW, p.lastH)
}

func (p *Page) changeHeadStamp(s page.Snapshot) string {
	w, h := p.changeHeadHost.Size()
	return fmt.Sprintf("%s|%d|%d", p.changeStamp(s), w, h)
}

func (p *Page) changeStepsStamp(s page.Snapshot) string {
	w, h := p.changeStepsHost.Size()
	return fmt.Sprintf("%s|%d|%d", p.changeStamp(s), w, h)
}

func (p *Page) changeSideStamp(s page.Snapshot) string {
	w, h := p.changeSideHost.Size()
	return fmt.Sprintf("%s|%d|%d", p.changeStamp(s), w, h)
}

func (p *Page) WakeAt() time.Time { return p.wake }

// sized notes the area of the page: areaH is all of it, and lastH what is below the empty line.
func (p *Page) sized(w, h int) { p.lastW, p.lastH, p.areaH = w, h-gapAbove(h), h }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.sized(c.Area.W, c.Area.H)
	switch p.view {
	case viewRun:
		p.runHost.Draw(c, s)
	case viewOutput:
		p.outputHost.Draw(c, s)
	case viewChange:
		p.changeHost.Draw(c, s)
	default:
		p.listHost.Draw(c, s)
	}
}

func (p *Page) current() (line, bool) {
	rows := p.data.rows()
	if len(rows) == 0 {
		return line{}, false
	}
	idx, _ := p.listHost.Current()
	return rows[max(0, min(idx, len(rows)-1))], true
}

func (p *Page) partIdx(r run) int {
	if n := len(r.parts()); n > 0 {
		idx, _ := p.runStepsHost.Current()
		return max(0, min(idx, n-1))
	}
	return 0
}

func (p *Page) onRun() (run, bool) {
	switch p.view {
	case viewRun, viewOutput:
		return p.data.runByID(p.runID)
	case viewChange:
		return run{}, false
	}
	l, _ := p.current()
	if g, ok := l.ofBundle(); ok {
		if r, ok := g.main(); ok && r.live() {
			return r, true
		}
	}
	if r, ok := l.stepOwnerRun(); ok {
		return r, true
	}
	return l.ofRun()
}

func (p *Page) onBundle() (*bundle, bool) {
	l, _ := p.current()
	_, isRun := l.ofRun()
	_, isStep := l.ofStep()
	return l.within(), l.within() != nil && !isRun && !isStep && p.view == viewList
}

func (p *Page) onPipe() (pipe, bool) {
	if p.view == viewChange {
		return p.data.pipeByID(p.edit.pipeline())
	}
	if r, ok := p.onRun(); ok {
		return p.data.pipeByID(r.pipelineID())
	}
	l, _ := p.current()
	if target, ok := l.stepOwnerPipe(); ok {
		return target, true
	}
	if g := l.within(); g != nil {
		r, _ := g.main()
		return p.data.pipeByID(r.pipelineID())
	}
	return l.ofPipe()
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{Extra: map[string]string{"view": p.view, "focus": "runs"}}
	target, hasPipe := p.onPipe()
	if hasPipe {
		f.Extra["pipeline"] = target.id()
	}
	r, hasRun := p.onRun()
	if hasRun {
		f.Extra["run"] = r.id()
	}
	if p.side == sideRight || p.view == viewChange && p.edit.onRight() {
		f.Extra["side"] = "right"
	}
	if p.view != viewList {
		f.Extra["nestedNav"] = "true"
	}
	setGuards := func() {
		f.Guards = map[string]string{
			"runsActive": "true",
			"runsView":   p.view,
			"runsFocus":  f.Extra["focus"],
		}
		if on := f.Extra["on"]; on != "" {
			f.Guards["runsOn"] = on
		}
	}
	switch p.view {
	case viewChange:
		f.Focused, f.HasFocused = target.record(), hasPipe
		f.Extra["focus"], f.Extra["on"] = "steps", "pipeline"
		if step, ok := p.edit.step(); ok {
			f.Focused, f.HasFocused, f.Extra["on"] = step, true, "step"
		}
		f.SetAcross(p.edit.marked())
		at, n := p.edit.cursor()
		f.Cursor = page.Cursor{At: at, Size: n, Chrome: 10, RowHeight: 1}
		setGuards()
		return f
	case viewOutput:
		f.Focused, f.HasFocused = r.record(), hasRun
		at, n := p.out.cursor()
		f.Cursor = page.Cursor{At: at, Size: n, Chrome: 5, RowHeight: 1, ViewTop: at, ViewBottom: min(n-1, at+p.outputRows()-1), HasViewport: true}
	case viewRun:
		f.Focused, f.HasFocused = r.record(), hasRun
		if choices := r.choices(); p.side == sideRight && len(choices) > 0 {
			f.Cursor = page.Cursor{At: min(p.marked, len(choices)-1), Size: len(choices), Chrome: 10, RowHeight: 1}
		} else {
			idx := p.partIdx(r)
			f.Cursor = page.Cursor{At: idx, Size: len(r.parts()), Chrome: 10, RowHeight: 1}
			if hasRun && idx >= 0 && idx < len(r.parts()) {
				if stepRec, ok := page.StepRecord(s, r.record(), r.part(idx), r.planned(idx)); ok {
					f.Focused, f.HasFocused = stepRec, true
				}
			}
		}
	default:
		f.ModeFor, f.Cursor = "*", p.listHost.Facts(s).Cursor
		if l, ok := p.current(); ok {
			if stepIdx, isStep := l.ofStep(); isStep {
				if sr, ok := l.stepOwnerRun(); ok && stepIdx >= 0 && stepIdx < len(sr.parts()) {
					if stepRec, ok := page.StepRecord(s, sr.record(), sr.part(stepIdx), sr.planned(stepIdx)); ok {
						f.Focused, f.HasFocused = stepRec, true
					}
				} else if sp, ok := l.stepOwnerPipe(); ok && stepIdx >= 0 && stepIdx < len(sp.steps()) {
					f.Extra["focus"] = "pipelines"
					if stepRec, ok := page.StepRecord(s, domain.Record{Props: map[string]any{"pipelineId": sp.id()}}, page.StepResult{}, sp.steps()[stepIdx]); ok {
						f.Focused, f.HasFocused = stepRec, true
					}
				}
			}
		}
		if !f.HasFocused {
			if g, ok := p.onBundle(); ok {
				f.Focused, f.HasFocused = g.meta().Record, true
			} else if hasRun {
				f.Focused, f.HasFocused = r.record(), true
			} else if hasPipe {
				f.Focused, f.HasFocused, f.Extra["focus"] = target.record(), true, "pipelines"
			}
		}
	}
	f.NewKind = "pipeline"
	setGuards()
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if _, isSettle := in.(page.Settle); !isSettle {
		p.stateSeq++
	}
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.sized(in.W, in.H)
		p.scrolloff = in.Scrolloff
		p.listHost.Do(in, s)
	case page.Select:
		p.toRow(in.Index, s)
	case page.JumpRoot:
		if p.view == viewList {
			p.listHost.Do(in, s)
			p.focus = ""
		}
	case page.Column:
		p.column(in.Step, s)
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0, s)
		}
	case page.Show:
		p.refresh(s)
		p.reveal(in.Record)
	case page.Reveal:
		p.refresh(s)
		p.reveal(in.Record)
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		p.wheel(in.Delta, s)
	case page.Command:
		p.refresh(s)
		out = p.command(in, s)
	case page.Finished:
		p.refresh(s)
		out = p.finished(in)
	}
	p.refresh(s)
	p.settle(s)
	return out
}

// nounsShown are those that the board and the words in it are made of.
var nounsShown = append([]string{"run", "pipeline", "schedule", "step", "step_signal", "decision", "question", "harness", "profile", "pr", "lane",
	"queue", "queue_entry", "release", "setting", "noun"}, page.ProjectNouns...)

func (p *Page) refresh(s page.Snapshot) {
	now := s.Now()
	var busy []string
	if f, ok := s.(page.RunFollower); ok {
		busy, _ = f.FollowedRuns()
	}
	stamp := fmt.Sprintf("%d %q %s %d %v %v", page.Version(s, nounsShown...), s.Search(), s.FilterMode("*").ID, now.Unix()/5, p.open, busy)
	if stamp != p.stamp {
		p.data, p.stamp = readBoard(s, p.known, p.open), stamp
		p.listHost.Refresh(s)
		if p.focus != "" {
			p.listHost.Focus(p.focus)
		}
		if _, ok := p.data.runByID(p.runID); !ok && (p.view == viewRun || p.view == viewOutput) {
			p.toList()
		}
		if p.view == viewChange {
			if target, ok := p.data.pipeByID(p.edit.pipeline()); ok {
				p.edit.read(target, s)
			} else {
				p.toList()
			}
		}
	}
	if p.view == viewChange {
		p.edit.follow(s)
	}
	if l, ok := p.current(); ok {
		p.focus = l.id()
	}
	p.wake = time.Time{}
	if p.data.ticking() {
		p.wake = now.Add(time.Second)
		if p.view == viewList {
			p.wake = now.Add(5 * time.Second)
		}
	}
}

func (p *Page) toList() { p.view, p.came, p.side = viewList, nil, sideSteps }

func (p *Page) enterView(view string) {
	if p.view != view {
		p.came = append(p.came, p.view)
	}
	p.view, p.side = view, sideSteps
}

func (p *Page) back() {
	if p.view == viewChange && p.edit.onRight() {
		p.edit.toSide(false)
		return
	}
	if n := len(p.came); n == 0 {
		p.toList()
	} else {
		p.view, p.came, p.side = p.came[n-1], p.came[:n-1], sideSteps
		if r, ok := p.onRun(); ok && p.view == viewRun && len(r.choices()) > 0 {
			p.side = sideRight
		}
	}
}

func (p *Page) toRow(i int, s page.Snapshot) {
	switch p.view {
	case viewList:
		p.listHost.Do(page.Select{Index: i}, s)
		p.focus = ""
	case viewOutput:
		p.out.toRow(i)
	case viewChange:
		p.edit.toRow(i)
	case viewRun:
		if r, _ := p.onRun(); p.side == sideRight && len(r.choices()) > 0 {
			p.marked = max(0, min(i, len(r.choices())-1))
		} else {
			p.runStepsHost.Do(page.Select{Index: i}, s)
		}
	}
}

func (p *Page) wheel(delta int, s page.Snapshot) {
	switch p.view {
	case viewList:
		p.listHost.Do(page.Wheel{Delta: delta}, s)
		p.focus = ""
	case viewOutput:
		p.out.scrollBy(delta * 3)
	case viewChange:
		at, _ := p.edit.cursor()
		p.edit.toRow(at + delta)
	case viewRun:
		p.runStepsHost.Do(page.Wheel{Delta: delta}, s)
	}
}

func (p *Page) column(step int, s page.Snapshot) {
	switch p.view {
	case viewList:
		l, ok := p.current()
		if !ok {
			return
		}
		if _, isStep := l.ofStep(); isStep {
			if step < 0 {
				if parent := l.parent(); parent != "" {
					p.focus, p.stamp = parent, ""
				}
			}
			return
		}
		if parent := l.parent(); step < 0 && parent != "" && !p.open[l.id()] {
			p.focus, p.stamp = parent, ""
		} else if p.open[l.id()] != (step > 0) {
			p.open[l.id()] = step > 0
		}
	case viewChange:
		if !p.edit.along(step) {
			p.toSide(step > 0, s)
		}
	case viewRun:
		p.toSide(step > 0, s)
	}
}

func (p *Page) toSide(right bool, s page.Snapshot) {
	switch p.view {
	case viewRun:
		if r, _ := p.onRun(); right {
			if len(r.choices()) == 0 {
				return
			}
			p.runStepsHost.Do(page.Select{Index: r.at()}, s)
		}
	case viewChange:
		p.edit.toSide(right)
		return
	default:
		return
	}
	p.side = sideSteps
	if right {
		p.side = sideRight
	}
}

func (p *Page) openRun(id string, s page.Snapshot) {
	r, ok := p.data.runByID(id)
	if !ok {
		return
	}
	p.runID, p.marked, p.wasAt = id, 0, r.at()
	p.enterView(viewRun)
	p.runStepsHost.Reset()
	p.runStepsHost.Do(page.Select{Index: r.at()}, s)
	if len(r.choices()) > 0 {
		p.side = sideRight
	}
}

func (p *Page) openRunAtStep(id string, stepIdx int, s page.Snapshot) {
	r, ok := p.data.runByID(id)
	if !ok {
		return
	}
	idx := max(0, min(stepIdx, max(0, len(r.parts())-1)))
	p.runID, p.marked, p.wasAt = id, 0, r.at() // so that settle leaves the picked step alone
	p.enterView(viewRun)
	p.runStepsHost.Reset()
	p.runStepsHost.Do(page.Select{Index: idx}, s)
	p.side = sideSteps
}

func (p *Page) openChange(id string, s page.Snapshot) {
	if target, ok := p.data.pipeByID(id); ok {
		p.edit = editor{}
		p.edit.read(target, s)
		p.enterView(viewChange)
	}
}

func (p *Page) reveal(rec domain.Record) {
	id := rec.Kind + ":" + rec.ID
	if rec.Kind == "step" {
		for _, target := range p.data.pipelines() {
			if slices.ContainsFunc(target.steps(), func(s page.Step) bool { return s.ID == rec.ID }) {
				p.toList()
				p.focus, p.stamp, p.edit = "pipeline:"+target.id(), "", editor{}
				p.edit.start(target.id(), rec.ID)
				p.enterView(viewChange)
				return
			}
		}
		return
	}
	if _, ok := p.data.runByID(rec.ID); ok && rec.Kind == "run" && p.data.index(id) < 0 {
		if p.data.grouped() {
			rec.ID = p.data.lastOf(rec.ID)
			id = "run:" + rec.ID
		}
		p.open[string(earlier)] = true
		for _, in := range p.data.opens(rec.ID) {
			p.open[in] = true
		}
	}
	p.toList()
	p.focus, p.stamp = id, ""
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	parseIdx := func(id string, fallback int) int {
		if n, err := strconv.Atoi(id); err == nil {
			return n
		}
		return fallback
	}
	switch in.Kind {
	case "row":
		p.toRow(in.Index, s)
		if in.Double {
			p.refresh(s)
			return p.command(page.Command{Name: "activate"}, s)
		}
	case "part":
		p.side = sideSteps
		p.toRow(parseIdx(in.ID, in.Index), s)
	case "choice":
		p.toSide(true, s)
		p.toRow(parseIdx(in.ID, in.Index), s)
		if in.Double {
			return p.command(page.Command{Name: "activate"}, s)
		}
	case "opt":
		if parts := strings.Split(in.ID, ":"); len(parts) == 3 {
			rowIdx, _ := strconv.Atoi(parts[1])
			sub, _ := strconv.Atoi(parts[2])
			p.edit.toSide(parts[0] == "setting")
			p.edit.toRow(rowIdx)
			if sub > 0 {
				p.edit.mark(sub - 1)
				return p.command(page.Command{Name: "activate"}, s)
			}
		}
	case "set_row":
		if kind, idxStr, ok := strings.Cut(in.ID, ":"); ok {
			p.edit.toSide(kind == "setting")
			p.edit.toRow(parseIdx(idxStr, in.Index))
			if in.Double {
				return p.command(page.Command{Name: "activate"}, s)
			}
		}
	case "left", "setting":
		p.edit.toSide(in.Kind == "setting")
		p.edit.toRow(parseIdx(in.ID, in.Index))
		if in.Sub > 0 {
			p.edit.mark(in.Sub - 1)
		}
		if in.Sub > 0 || in.Double {
			return p.command(page.Command{Name: "activate"}, s)
		}
	}
	return nil
}

func (p *Page) settle(s page.Snapshot) {
	if !fits(p.lastW, p.lastH) {
		return
	}
	area := page.Settle{W: p.lastW, H: p.areaH, Scrolloff: p.scrolloff}
	switch p.view {
	case viewList:
		p.listHost.Do(area, s)
	case viewChange:
		p.changeHost.Do(area, s)
	case viewRun:
		if r, ok := p.onRun(); ok {
			if p.partIdx(r) == p.wasAt {
				p.runStepsHost.Do(page.Select{Index: r.at()}, s)
			}
			p.wasAt = r.at()
			p.out.read(r, p.partIdx(r), s)
			p.marked = max(0, min(p.marked, len(r.choices())-1))
			if len(r.choices()) == 0 {
				p.side = sideSteps
			}
		}
		p.runHost.Do(area, s)
	case viewOutput:
		if r, ok := p.onRun(); ok {
			p.out.read(r, p.out.step(), s)
			p.out.wrap(p.lastW-8, p.outputRows(), p.scrolloff, page.ScrollsPastEnd(s))
			p.outputHost.Do(page.Settle{W: p.lastW, H: p.areaH}, s)
			p.scrollOutput()
		}
	}
}

// scrollOutput puts the first line in sight where p.out has it.
func (p *Page) scrollOutput() {
	p.outputHost.ScrollTop(p.out.first())
}

// outputRows is how many lines the list of the view "output" has.
func (p *Page) outputRows() int { return max(1, p.lastH-6) }
func fits(w, h int) bool        { return w >= 40 && h >= 12 }
func gapAbove(h int) int {
	if h < 24 {
		return 0
	}
	return 1
}

type keptEditor struct {
	Pipeline string `json:"pipeline"`
	Focus    string `json:"focus"`
	Right    bool   `json:"right,omitempty"`
	Row      int    `json:"row,omitempty"`
	Option   int    `json:"option"`
}

func (e editor) keep() *keptEditor {
	return &keptEditor{Pipeline: e.id, Focus: e.focus, Right: e.right, Row: e.row, Option: e.at}
}
func (e *editor) resume(k keptEditor) {
	e.id, e.focus, e.right, e.row, e.at = k.Pipeline, k.Focus, k.Right, max(0, k.Row), max(-1, k.Option)
}

func (p *Page) Keep(s page.Snapshot) any {
	p.refresh(s)
	var open []value.Field
	for k, v := range p.open {
		if v {
			open = append(open, flag(k, true))
		}
	}
	came := make([]value.FieldValue, len(p.came))
	for i, c := range p.came {
		came[i] = value.TextOf(c)
	}
	extra := []value.Field{
		text("view", p.view), {Name: "came", Value: value.ListOf(came...)}, {Name: "open", Value: value.ObjectOf(open...)},
		text("run", p.runID), {Name: "parts", Value: value.ObjectOf(p.runStepsHost.Keep(s)...)},
		{Name: "wasAt", Value: value.IntOf(p.wasAt)}, text("side", p.side), {Name: "marked", Value: value.IntOf(p.marked)},
		{Name: "output", Value: value.IntOf(p.out.step())}, {Name: "top", Value: value.IntOf(p.out.first())},
	}
	if p.view == viewChange {
		if raw, err := json.Marshal(p.edit.keep()); err == nil {
			var fv value.FieldValue
			if fv.UnmarshalJSON(raw) == nil {
				extra = append(extra, value.Field{Name: "change", Value: fv})
			}
		}
	}
	return p.listHost.Keep(s, extra...)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		View, Run, Side            string
		Came                       []string
		Open                       map[string]bool
		Row, Parts                 json.RawMessage
		WasAt, Marked, Output, Top int
		Change                     *keptEditor
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.open, k.Open)
	p.refresh(s)
	// Only the row: what is open is in p.open, and the host would keep its own copy under the same name.
	if row, err := json.Marshal(map[string]json.RawMessage{"row": k.Row}); err == nil {
		p.listHost.Resume(row, s)
	}
	if l, ok := p.current(); ok {
		p.focus = l.id()
	}
	switch k.View {
	case viewRun, viewOutput:
		if _, ok := p.data.runByID(k.Run); !ok {
			return
		}
	case viewChange:
		if k.Change == nil {
			return
		}
		if _, ok := p.data.pipeByID(k.Change.Pipeline); !ok {
			return
		}
		p.edit.resume(*k.Change)
	default:
		return
	}
	p.view, p.came, p.runID, p.side, p.marked, p.wasAt = k.View, k.Came, k.Run, k.Side, max(0, k.Marked), k.WasAt
	p.runStepsHost.Resume(k.Parts, s)
	p.out = output{at: max(0, k.Output), top: max(0, k.Top)}
	p.stamp = ""
	p.refresh(s)
}
