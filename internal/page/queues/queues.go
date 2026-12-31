// Package queues is the tab Queues of Work: what is in each queue, what its pipeline does with
// it now, one entry with everything that happened to it, and one run with what it started. It
// names nothing by itself: the names come from the queue, its pipelines and their records.
// How it looks is in view.json.
package queues

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/queues/entrydiag"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	footLines   = 2  // a blank line and the keys
	detailLines = 5  // a line across, and what is under the cursor
	detailFrom  = 26 // from this height on
)

type place struct{ Kind, ID string }
type left struct {
	open place
	at   target
	side int
}

// Page keeps what was found, where the owner is in it, and the way back.
type Page struct {
	host      *declarative.Host
	data      *board
	stamp     int64
	loaded    bool
	queueID   string
	open      place
	came      []left
	now       sheet
	want      domain.Ref
	drawn     string
	linesGen  int
	w, h      int
	scrolloff int
	below     []line
	belowOf   target
	keys      []startKey
	wake      time.Time
}

// Spec registers the page. o, r and a are claimed by some nouns shown under a queue or run;
// all other keys (including b) are in minor.page.queues.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.Subtab, "view==queue && !dotFocused", "next_queue", "previous_queue")),
		Keys: []page.Key{
			{Name: "o", Mode: "normal", When: "!counting && !dotFocused", EndsCount: true, Intent: page.Command{Name: "output"}},
			{Name: "r", Mode: "normal", When: "view==queue && !counting && !dotFocused", EndsCount: true, Intent: page.Command{Name: "start_now"}},
			{Name: "a", Mode: "normal", When: "!counting && !dotFocused", EndsCount: true, Intent: page.Command{Name: "its_agent"}},
		},
	}
}

func newPage() *Page {
	p := &Page{data: &board{}}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 30, MinH: 6, Chrome: 4, Margin: true,
		Stamp: func(page.Snapshot) string { return strconv.Itoa(p.linesGen) },
		Read:  p.readView, Do: noop, Painters: map[string]declarative.Painter{"dots": p.drawDots},
	})
	return p
}

func (p *Page) WakeAt() time.Time                   { return p.wake }
func (p *Page) Draw(c page.Canvas, s page.Snapshot) { p.host.Draw(c, s) }

func (p *Page) queue() domain.Record {
	all := p.data.allQueues()
	if q := p.data.queueByID(p.queueID); q.ID != "" || len(all) == 0 {
		return q
	}
	return all[0]
}

func (p *Page) entry() domain.Record {
	if p.now.on().Kind == onEntry {
		return p.data.entry(p.now.on().ID)
	}
	if p.open.Kind == onEntry {
		return p.data.entry(p.open.ID)
	}
	return domain.Record{}
}

func (p *Page) run() (run, bool) {
	switch p.now.on().Kind {
	case onStep:
		id, _ := cutStep(p.now.on().ID)
		return p.data.run(id)
	case onRun:
		return p.data.run(p.now.on().ID)
	}
	if e := p.entry(); e.ID != "" {
		for _, name := range entrydiag.RunProps(e) {
			if r, ok := p.data.run(e.StringProp(name)); ok {
				return r, true
			}
		}
		return run{}, false
	}
	return p.data.run(p.open.ID)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{Cursor: p.now.cursor(), ModeFor: "*", NewKind: "queue", Extra: map[string]string{"view": "queue"}, Guards: map[string]string{"view": "queue"}}
	f.Cursor.InHistory = p.open == (place{})
	f.SetAcross(p.now.column())
	if p.open.Kind != "" {
		f.Extra["view"], f.Guards["view"], f.Extra["nestedNav"], f.ModeFor, f.Extra[p.open.Kind] = p.open.Kind, p.open.Kind, "true", "", p.open.ID
	}
	q := p.queue()
	f.Extra["queue"] = q.ID
	if p.want.ID != "" {
		f.Extra[p.want.Kind] = p.want.ID
	}
	switch e := p.entry(); {
	case p.now.on().Kind == onMade:
		kind, id, _ := strings.Cut(p.now.on().ID, "/")
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: kind, ID: id})
	case p.now.on().Kind == onStep:
		if rec, ok := p.focusedStep(s); ok {
			f.Focused, f.HasFocused = rec, true
		} else if r, ok := p.run(); ok {
			f.Focused, f.HasFocused = r.record(), true
		}
	case p.now.on().Kind == onRun:
		r, ok := p.run()
		f.Focused, f.HasFocused = r.record(), ok
	case p.now.on().Kind == onKey:
		if rec, ok := s.Record(domain.Ref{Kind: "binding", ID: p.now.on().ID}); ok {
			f.Focused, f.HasFocused = rec, true
		} else if r, ok := p.run(); ok {
			f.Focused, f.HasFocused = r.record(), true
		}
	case e.ID != "":
		f.Focused, f.HasFocused, f.Extra["on"], f.Guards["on"] = e, true, onEntry, onEntry
	case p.open.Kind == onRun:
		r, ok := p.data.run(p.open.ID)
		f.Focused, f.HasFocused = r.record(), ok
	default:
		f.Focused, f.HasFocused = q, q.ID != ""
	}
	return f
}

func (p *Page) focusedStep(s page.Snapshot) (domain.Record, bool) {
	runID, idx := cutStep(p.now.on().ID)
	r, ok := p.data.run(runID)
	if !ok || idx < 0 || idx >= len(r.parts()) {
		return domain.Record{}, false
	}
	part := r.parts()[idx]
	var plan page.Step
	if s != nil {
		if pipe := r.pipeRecord(); pipe.ID != "" {
			for _, st := range s.Steps(pipe) {
				if st.ID != "" && st.ID == part.ID {
					plan = st
					break
				}
			}
		}
	}
	return page.StepRecord(s, r.record(), part, plan)
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.refresh(s)
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.w, p.h, p.scrolloff = in.W, in.H, in.Scrolloff
	case page.Select:
		p.now.pick(in.Index)
	case page.Column:
		p.now.aside(p.now.column() + in.Step)
	case page.JumpRoot:
		p.jump(in.Delta)
	case page.Show:
		p.reveal(in.Record.Ref())
	case page.Reveal:
		p.reveal(in.Record.Ref())
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		p.now.pick(p.now.cursor().At + in.Delta)
	case page.Command:
		out = p.command(in, s)
	case page.Finished:
		out = said(in)
	}
	p.lay(s)
	return out
}

type keptPlace struct {
	Kind string `json:"kind,omitempty"`
	ID   string `json:"id,omitempty"`
}
type keptView struct {
	Open keptPlace `json:"open"`
	At   keptPlace `json:"at"`
	Side int       `json:"side,omitempty"`
}
type kept struct {
	Queue string     `json:"queue,omitempty"`
	Now   keptView   `json:"now"`
	Came  []keptView `json:"came,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{Queue: p.queueID, Now: keptView{keptPlace(p.open), keptPlace(p.now.on()), p.now.column()}}
	for _, l := range p.came {
		k.Came = append(k.Came, keptView{keptPlace(l.open), keptPlace(l.at), l.side})
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.queueID, p.open, p.drawn, p.came = k.Queue, place(k.Now.Open), "", nil
	p.now.move(target(k.Now.At), k.Now.Side)
	for _, v := range k.Came {
		p.came = append(p.came, left{place(v.Open), target(v.At), v.Side})
	}
}

func (p *Page) refresh(s page.Snapshot) {
	from, ok := s.(Reader)
	if !ok {
		return
	}
	found, ready := from.QueueRecords()
	if !ready || p.loaded && found.Stamp == p.stamp {
		return
	}
	before := p.data
	p.data, p.stamp, p.loaded, p.drawn = readBoard(found, s), found.Stamp, true, ""
	if again, ok := p.data.next(p.data.entry(p.open.ID)); ok && p.open.Kind == onEntry && before.entry(again.ID).ID == "" {
		p.open.ID = again.ID
	}
	if p.queueID == "" {
		p.queueID = p.queue().ID
	}
	if _, ok := p.data.run(p.open.ID); p.open.Kind == onEntry && p.data.entry(p.open.ID).ID == "" || p.open.Kind == onRun && !ok {
		p.home()
	}
	if want := p.want; want.ID != "" {
		p.want = domain.Ref{}
		p.reveal(want)
		p.want = domain.Ref{}
	}
}

func (p *Page) home() { p.open, p.came = place{}, nil }

func (p *Page) reveal(ref domain.Ref) {
	if ref.ID == "" {
		return
	}
	if !p.loaded {
		p.want = ref
		return
	}
	p.drawn, p.want = "", ref
	defer func() {
		if p.has(ref) {
			p.want = domain.Ref{}
		}
	}()
	switch ref.Kind {
	case "queue":
		if p.data.queueByID(ref.ID).ID != "" {
			p.home()
			p.queueID = ref.ID
			p.now.move(target{}, 0)
		}
	case onEntry:
		if e := p.data.entry(ref.ID); e.ID != "" {
			p.home()
			p.queueID = e.StringProp("queueId")
			if groupOf(e) == "" {
				p.enter(place{onEntry, e.ID})
			} else {
				p.now.move(target{onEntry, e.ID}, 0)
			}
		}
	case onRun:
		if _, ok := p.data.run(ref.ID); ok {
			p.home()
			p.enter(place{onRun, ref.ID})
		}
	}
}

func (p *Page) has(ref domain.Ref) bool {
	_, isRun := p.data.run(ref.ID)
	return p.data.queueByID(ref.ID).ID != "" || p.data.entry(ref.ID).ID != "" || isRun
}

func (p *Page) enter(to place) {
	if to == p.open {
		return
	}
	p.came = append(p.came, left{p.open, p.now.on(), p.now.column()})
	p.open, p.drawn = to, ""
	p.now.move(target{}, 0)
}

func (p *Page) back() {
	if n := len(p.came); n > 0 {
		to := p.came[n-1]
		p.came, p.open, p.drawn = p.came[:n-1], to.open, ""
		p.now.move(to.at, to.side)
		return
	}
	p.home()
	p.drawn = ""
}

func (p *Page) jump(delta int) {
	stops := p.now.stops()
	if len(stops) == 0 {
		return
	}
	at := p.now.index(stops)
	for step := 1; delta != 0; delta -= step {
		if delta < 0 {
			step = -1
		}
		for i := at + step; i >= 0 && i < len(stops); i += step {
			if i == 0 || stops[i].line != stops[i-1].line+1 {
				at = i
				break
			}
		}
	}
	p.now.pick(at)
}

func (p *Page) lay(s page.Snapshot) {
	if p.w == 0 {
		return
	}
	now, w := s.Now(), p.w
	made := fmt.Sprintf("%d %d %d %s %v %q %s", p.stamp, now.Unix(), w, p.queueID, p.open, s.Search(), s.FilterMode("*").ID)
	v := view{b: p.data, s: s, w: w}
	if made != p.drawn {
		p.drawn, p.belowOf = made, target{}
		var lines []line
		first := func(t target) bool { return t.Kind == onEntry }
		switch p.open.Kind {
		case onEntry:
			lines, first = v.entryLines(p.data.entry(p.open.ID)), nil
		case onRun:
			r, _ := p.data.run(p.open.ID)
			lines, first = v.runLines(r), v.nextKey(r)
		default:
			lines = v.queueLines(p.queue())
		}
		if !p.loaded {
			lines = []line{text(margin, w-2*margin, "Reading the queues…", "muted")}
		}
		p.now.set(lines, first)
		p.keys = p.keysHere(s)
		p.linesGen++
	}
	if p.now.on() != p.belowOf || p.below == nil {
		p.belowOf, p.below = p.now.on(), nil
		if p.open == (place{}) {
			p.below = v.detail(p.now.on())
		}
	}
	p.host.Refresh(s)
	p.host.Focus(strconv.Itoa(p.now.focusLine(p.rows())))
	p.host.Do(page.Settle{W: p.w, H: p.h, Scrolloff: p.scrolloff}, s)
	cur := p.host.Facts(s).Cursor
	p.now.setView(cur.ViewTop, cur.ViewBottom)
	p.wake = now.Add(2 * time.Second)
	if _, due := v.due(p.queue()); p.data.ticking() || !p.loaded || due && p.open == (place{}) {
		p.wake = now.Truncate(time.Second).Add(time.Second)
	}
}

func (p *Page) viewWidth() int {
	w, _ := p.host.Size()
	return cmp.Or(w, p.w)
}

func (p *Page) readView(page.Snapshot) declarative.Reading {
	return declarative.Reading{Lines: p.now.declLines(p.viewWidth), Values: p.pageValues}
}

func (p *Page) pageValues() []value.Field {
	w := p.viewWidth()
	out := []value.Field{declarative.Flag("hasDetail", p.hasDetail()), declarative.Text("hint", p.hint())}
	for i := range min(len(p.below), detailLines-1) {
		out = append(out, declarative.Words(fmt.Sprintf("d%d", i), sliceWords(placedCells(p.below[i].Cells, w), 0, w, false)...))
	}
	return out
}

func (p *Page) drawDots(at declarative.Place) {
	if at.Snapshot != nil {
		if rec := p.Facts(at.Snapshot).Focused; rec.ID != "" {
			dotstrip.DrawRecord(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, 1, rec, at.Canvas.Palette.Bg, at.Canvas.Palette, at.Snapshot)
		}
	}
}

func (p *Page) keysHere(s page.Snapshot) []startKey {
	q := p.queue()
	pipes := []string{q.StringProp("runPipelineId")}
	for _, r := range p.data.runsOf(q) {
		for _, f := range p.data.startedFrom(r.id()) {
			if id := f.record().StringProp("pipelineId"); !slices.Contains(pipes, id) {
				pipes = append(pipes, id)
			}
		}
	}
	return startKeys(s, pipes...)
}

func (p *Page) hasDetail() bool {
	return p.h >= detailFrom && p.open == (place{}) && len(p.data.allQueues()) > 0
}

func (p *Page) rows() int {
	rows := p.h - 1 - footLines
	if p.hasDetail() {
		rows -= detailLines
	}
	return max(1, rows)
}

func (p *Page) hint() string {
	var out []string
	switch p.now.on().Kind {
	case onEntry, onRun, onMade:
		out = append(out, "enter open it")
	case onStep:
		out = append(out, "enter the run")
	case onDo, onKey:
		out = append(out, "enter do it")
	}
	if p.open.Kind != "" {
		out = append(out, "esc back")
	}
	if _, ok := p.run(); ok {
		out = append(out, "o output")
	}
	if p.open.Kind == "" && p.queue().ID != "" {
		hold := "H hold"
		if p.queue().BoolProp("held") {
			hold = "H go on"
		}
		out = append(out, "r start now", hold)
	}
	if e := p.entry(); e.ID != "" {
		switch groupOf(e) {
		case groupBack, groupStopped:
			out = append(out, "n hand in again", "x close")
		case groupWaits:
			out = append(out, "n retry", "b give back", "x close")
		case "":
		default:
			out = append(out, "b give back", "x close")
		}
		if p.open.Kind == onEntry {
			out = append(out, "d diff", "a its agent")
		}
	}
	if p.open.Kind == "" && len(p.data.allQueues()) >= manyQueues {
		out = append(out, "tab queue")
	}
	for _, k := range p.keys {
		out = append(out, k.key+" "+k.label)
	}
	return strings.Join(append(out, "e steps"), " · ")
}
