// Package runs is the Pipelines page: every run of every pipeline by what it needs, one run
// with its steps and what can be done about it, and the choices that a pipeline is made of.
package runs

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

const (
	viewList   = "list"
	viewRun    = "run"
	viewChange = "change"
	viewOutput = "output"

	sideSteps = "steps" // on the left
	sideRight = "right" // what can be done, or the settings of a step
)

// Page keeps the sorted runs, and where the owner is in them.
type Page struct {
	data   board
	stamp  string
	known  reasons
	view   string
	came   []string // the views to go back to, the last one first to leave
	rows   list.List
	focus  string // the row in focus, kept while others come and go
	open   map[string]bool
	runID  string
	parts  list.List // the steps of the run
	side   string
	wasAt  int // the step that the run was at when it was drawn last
	marked int // the choice in focus
	out    output
	edit   editor
	saved  string // the name of what was changed last
	asked  string // the pipeline that a task is being picked for
	wake   time.Time

	lastW, lastH, scrolloff int
}

// Spec registers the page. Its keys go first so that esc can leave a run.
func Spec() page.Spec {
	key := func(name, when, command string, n int) page.Key {
		if when != "" {
			when += " && "
		}
		return page.Key{Name: name, Mode: "normal", When: when + "!counting", EndsCount: true, Intent: page.Command{Name: command, N: n}}
	}
	keys := []page.Key{
		key("enter", "!dotFocused", "enter", 0),
		key("space", "view!=output", "space", 0),
		key("esc", "view!=list && !dotFocused", "back", 0),
		key("tab", "view!=output", "focus", 0),
		// What works on a run, wherever that run is on the screen.
		key("a", "view!=change", "yes", 0),
		key("r", "on!=step", "again", 0),
		key("x", "on!=step", "stop", 0),
		key("v", "on!=step", "agent", 0),
		key("P", "on!=step", "pause", 0),
		key("R", "on!=step", "resume", 0),
		key("e", "view!=change", "change", 0),
		key("o", "view==run", "output", 0),
		// What works on the steps of a pipeline.
		key("a", "view==change", "add-guided", 0),
		key("o", "view==change", "add", 0),
		key("d", "focus==steps && on==step", "take-out", 0),
		key("u", "view==change", "undo", 0),
		key("J", "focus==steps && on==step", "move", 1),
		key("K", "focus==steps && on==step", "move", -1),
	}
	return page.Spec{New: func() page.Page {
		return &Page{view: viewList, side: sideSteps, open: map[string]bool{}, known: reasons{}}
	}, Keys: keys, KeysFirst: true}
}

// WakeAt asks for a redraw while a step runs, since its time goes on by itself.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) current() (line, bool) {
	rows := p.data.rows()
	if len(rows) == 0 {
		return line{}, false
	}
	return rows[p.rows.At(len(rows))], true
}

// onRun is the run that the keys work on.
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
	return l.ofRun()
}

// onBundle is the bundle in focus, also while the row is one for several of its runs.
func (p *Page) onBundle() (*bundle, bool) {
	l, _ := p.current()
	_, isRun := l.ofRun()
	return l.within(), l.within() != nil && !isRun && p.view == viewList
}

// onPipe is the pipeline that the keys work on: the one in focus, or the one of the run.
func (p *Page) onPipe() (pipe, bool) {
	if p.view == viewChange {
		return p.data.pipeByID(p.edit.pipeline())
	}
	if r, ok := p.onRun(); ok {
		return p.data.pipeByID(r.pipelineID())
	}
	l, _ := p.current()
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
	switch p.view {
	case viewChange:
		f.Focused, f.HasFocused = target.record(), hasPipe
		f.Extra["focus"], f.Extra["on"] = "steps", "pipeline"
		if step, ok := p.edit.step(); ok {
			f.Focused, f.HasFocused = step, true
			f.Extra["on"] = "step"
		}
		at, n := p.edit.cursor()
		f.Cursor = page.Cursor{At: at, Size: n, Chrome: 10, RowHeight: 1}
		return f
	case viewOutput:
		f.Focused, f.HasFocused = r.record(), hasRun
		at, n := p.out.cursor(p.outputRows())
		f.Cursor = page.Cursor{At: at, Size: n, Chrome: 5, RowHeight: 1}
	case viewRun:
		f.Focused, f.HasFocused = r.record(), hasRun
		if choices := r.choices(); p.side == sideRight && len(choices) > 0 {
			f.Cursor = page.Cursor{At: min(p.marked, len(choices)-1), Size: len(choices), Chrome: 10, RowHeight: 1}
		} else {
			n := len(r.parts())
			f.Cursor = page.Cursor{At: p.parts.At(n), Size: n, Chrome: 10, RowHeight: 1}
		}
	default:
		f.ModeFor = "*" // the search is only over the list
		n := len(p.data.rows())
		top, bottom := p.rows.ViewRange(n)
		f.Cursor = page.Cursor{At: p.rows.At(n), Size: n, Chrome: 5, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true}
		if g, ok := p.onBundle(); ok {
			f.Focused, f.HasFocused = g.about().Record(), true
		} else if hasRun {
			f.Focused, f.HasFocused = r.record(), true
		} else if hasPipe {
			f.Focused, f.HasFocused = target.record(), true
			f.Extra["focus"] = "pipelines"
		}
	}
	f.NewKind = "pipeline"
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH, p.scrolloff = in.W, in.H-gapAbove(in.H), in.Scrolloff
	case page.Select:
		p.toRow(in.Index)
	case page.JumpRoot:
		p.jump(in.Delta)
	case page.Column:
		p.column(in.Step)
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0)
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
		p.wheel(in.Delta)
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

// refresh reads the runs again when they changed, or when time may have changed what they need.
func (p *Page) refresh(s page.Snapshot) {
	now := s.Now()
	var busy []string
	if f, ok := s.(page.RunFollower); ok {
		busy, _ = f.FollowedRuns()
	}
	stamp := fmt.Sprintf("%d %d %q %s %d %v %v", s.Epoch(), s.Version(), s.Search(), s.FilterMode("*").ID, now.Unix()/5, p.open, busy)
	if stamp != p.stamp {
		p.data, p.stamp = readBoard(s, p.known, p.open), stamp
		if i := p.data.index(p.focus); i >= 0 {
			p.rows.Select(i, len(p.data.rows()))
		}
		if _, ok := p.data.runByID(p.runID); !ok && (p.view == viewRun || p.view == viewOutput) {
			p.toList() // it was put away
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

// enterView goes to a view and remembers the one that esc goes back to.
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
	n := len(p.came)
	if n == 0 {
		p.toList()
		return
	}
	p.view, p.came, p.side = p.came[n-1], p.came[:n-1], sideSteps
	if r, ok := p.onRun(); ok && p.view == viewRun && len(r.choices()) > 0 {
		p.side = sideRight
	}
}

// toRow moves the cursor of whatever has the focus.
func (p *Page) toRow(i int) {
	switch p.view {
	case viewList:
		p.rows.Select(i, len(p.data.rows()))
		p.focus = ""
	case viewOutput:
		p.out.scrollTo(i)
	case viewChange:
		p.edit.toRow(i)
	case viewRun:
		r, _ := p.onRun()
		if n := len(r.choices()); p.side == sideRight && n > 0 {
			p.marked = max(0, min(i, n-1))
			return
		}
		p.parts.Select(i, len(r.parts()))
	}
}

func (p *Page) jump(delta int) {
	rows := p.data.rows()
	if p.view != viewList || len(rows) == 0 {
		return
	}
	p.toRow(list.JumpRootIndex(p.rows.At(len(rows)), len(rows), delta, func(i int) bool {
		return i == 0 || rows[i].section() != rows[i-1].section()
	}))
}

func (p *Page) wheel(delta int) {
	switch p.view {
	case viewList:
		p.toRow(p.rows.At(len(p.data.rows())) + delta)
	case viewOutput:
		p.out.scrollBy(delta * 3)
	case viewChange:
		at, _ := p.edit.cursor()
		p.edit.toRow(at + delta)
	case viewRun:
		r, _ := p.onRun()
		p.parts.Move(delta, len(r.parts()))
	}
}

// column is h and l: they fold and unfold in the list, go along the choices of a setting, and
// change sides in the other views.
func (p *Page) column(step int) {
	switch p.view {
	case viewList:
		l, ok := p.current()
		if !ok {
			return
		}
		if parent := l.parent(); step < 0 && parent != "" && !p.open[l.id()] {
			p.focus, p.stamp = parent, ""
			return
		}
		if p.open[l.id()] != (step > 0) {
			p.open[l.id()] = step > 0
		}
	case viewChange:
		if !p.edit.along(step) {
			p.toSide(step > 0)
		}
	case viewRun:
		p.toSide(step > 0)
	}
}

func (p *Page) toSide(right bool) {
	switch p.view {
	case viewRun:
		r, _ := p.onRun()
		if right {
			if len(r.choices()) == 0 {
				return
			}
			p.parts.Select(r.at(), len(r.parts()))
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

func (p *Page) openRun(id string) {
	r, ok := p.data.runByID(id)
	if !ok {
		return
	}
	p.runID, p.marked, p.wasAt = id, 0, r.at()
	p.enterView(viewRun)
	p.parts.Reset()
	p.parts.Select(r.at(), len(r.parts()))
	if len(r.choices()) > 0 {
		p.side = sideRight
	}
}

func (p *Page) openChange(id string, s page.Snapshot) {
	target, ok := p.data.pipeByID(id)
	if !ok {
		return
	}
	p.edit = editor{}
	p.edit.read(target, s)
	p.enterView(viewChange)
}

// reveal puts the focus on a run, a pipeline or a step of one.
func (p *Page) reveal(rec domain.Record) {
	id := rec.Kind + ":" + rec.ID
	if rec.Kind == "step" {
		for _, target := range p.data.pipelines() {
			at := slices.IndexFunc(target.steps(), func(s page.Step) bool { return s.ID == rec.ID })
			if at < 0 {
				continue
			}
			p.toList()
			p.focus, p.stamp = "pipeline:"+target.id(), ""
			p.edit = editor{}
			p.edit.start(target.id(), rec.ID)
			p.enterView(viewChange)
			return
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
	switch in.Kind {
	case "row":
		p.toRow(in.Index)
		if in.Double {
			p.refresh(s)
			return p.command(page.Command{Name: "enter"}, s)
		}
	case "part":
		p.side = sideSteps
		p.toRow(in.Index)
	case "choice":
		p.toSide(true)
		p.toRow(in.Index)
		if in.Double {
			return p.command(page.Command{Name: "enter"}, s)
		}
	case "left", "setting":
		p.edit.toSide(in.Kind == "setting")
		p.edit.toRow(in.Index)
		if in.Sub > 0 { // one of the choices, or the text beside the name
			p.edit.mark(in.Sub - 1)
		}
		if in.Sub > 0 || in.Double {
			return p.command(page.Command{Name: "enter"}, s)
		}
	}
	return nil
}

// settle fits the scroll positions to the size of the page.
func (p *Page) settle(s page.Snapshot) {
	if !fits(p.lastW, p.lastH) {
		return
	}
	switch p.view {
	case viewList:
		rows := p.data.rows()
		p.rows.SettleHeightsWithScrolloff(len(rows), p.listRows(), p.scrolloff, p.rowHeight)
	case viewRun:
		if r, ok := p.onRun(); ok {
			if p.parts.At(len(r.parts())) == p.wasAt { // the focus goes along with the run
				p.parts.Select(r.at(), len(r.parts()))
			}
			p.wasAt = r.at()
			p.out.read(r, p.parts.At(len(r.parts())), s)
			p.marked = max(0, min(p.marked, len(r.choices())-1))
			if len(r.choices()) == 0 {
				p.side = sideSteps
			}
		}
	case viewOutput:
		if r, ok := p.onRun(); ok {
			p.out.read(r, p.out.step(), s)
			p.out.wrap(p.lastW-8, p.outputRows())
		}
	}
}

func (p *Page) outputRows() int { return max(1, p.lastH-6) }

func fits(w, h int) bool { return w >= 40 && h >= 12 }

// gapAbove is the empty line under the tabs. A low window needs it for the list.
func gapAbove(h int) int {
	if h < 24 {
		return 0
	}
	return 1
}

// output is what a step printed. It is read once for each change of the run.
type output struct {
	key   string
	at    int
	text  []string
	lines []string // text, wrapped
	width int
	top   int
}

func (o output) step() int         { return o.at }
func (o output) all() []string     { return o.text }
func (o output) wrapped() []string { return o.lines }
func (o output) first() int        { return o.top }

func (o output) cursor(rows int) (at, n int) {
	n = max(1, len(o.lines)-rows+1)
	return max(0, min(o.top, n-1)), n
}

func (o *output) show(step int)  { *o = output{at: step} }
func (o *output) scrollTo(i int) { o.top = max(0, i) }
func (o *output) scrollBy(n int) { o.scrollTo(o.top + n) }

func (o *output) read(r run, step int, s page.Snapshot) {
	if step < 0 || step >= len(r.parts()) {
		*o = output{}
		return
	}
	key := fmt.Sprintf("%s %d %d %s", r.id(), step, len(r.part(step).Output), r.part(step).Status)
	if key == o.key {
		return
	}
	top := o.top
	if step != o.at {
		top = 0
	}
	text := outputOf(r.record(), r.parts(), step, s)
	*o = output{key: key, at: step, top: top}
	if text = strings.TrimRight(text, "\n "); text != "" {
		o.text = strings.Split(text, "\n")
	}
}
