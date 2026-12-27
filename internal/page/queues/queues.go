// Package queues is the tab Queues of Work: what is in each queue, what its pipeline does with
// it now, one entry with everything that happened to it, and one run with what it started. It
// names nothing by itself: the names come from the queue, its pipelines and their records.
package queues

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	footLines   = 2  // a blank line and the keys
	detailLines = 5  // a line across, and what is under the cursor
	detailFrom  = 26 // from this height on
)

// place is what the page shows: a queue, an entry or a run.
type place struct{ Kind, ID string }

// Page keeps what was found, where the owner is in it, and the way back.
type Page struct {
	data    *board
	stamp   int64
	loaded  bool
	queueID string
	open    place // the entry or the run that is open, or nothing
	came    []left
	now     sheet
	want    domain.Ref // a record that enter went to, until it is there
	drawn   string     // what the lines were made for
	w, h    int
	below   []line
	belowOf target
	keys    []startKey
	wake    time.Time
}

// left is a view that esc goes back to, with its cursor.
type left struct {
	open place
	at   target
	side int
}

// Spec registers the page. Its keys go first, so that esc can leave an entry.
func Spec() page.Spec {
	key := func(name, when, command string) page.Key {
		if when != "" {
			when += " && "
		}
		return page.Key{Name: name, Mode: "normal", When: when + "!counting && !dotFocused", EndsCount: true, Intent: page.Command{Name: command}}
	}
	return page.Spec{
		New: func() page.Page { return &Page{data: &board{}} },
		Keys: []page.Key{
			key("enter", "", "open"),
			key("esc", "view!=queue", "back"),
			key("o", "", "output"),
			key("r", "view==queue", "start_now"),
			key("H", "view==queue", "hold"),
			key("b", "on==queue_entry", "give_back"),
			key("n", "on==queue_entry", "hand_in_again"),
			key("x", "on==queue_entry", "close_entry"),
			key("a", "", "its_agent"),
			key("d", "on==queue_entry", "diff"),
			key("e", "", "steps"),
			key("tab", "view==queue", "next_queue"),
			key("backtab", "view==queue", "previous_queue"),
		},
		KeysFirst: true,
	}
}

// WakeAt asks for a new picture while a time on it goes on.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) queue() domain.Record {
	all := p.data.allQueues()
	if q := p.data.queueByID(p.queueID); q.ID != "" || len(all) == 0 {
		return q
	}
	return all[0]
}

// entry is the one that the keys work on: the one that is open, or the one under the cursor.
func (p *Page) entry() domain.Record {
	if p.now.on().Kind == onEntry {
		return p.data.entry(p.now.on().ID)
	}
	if p.open.Kind == onEntry {
		return p.data.entry(p.open.ID)
	}
	return domain.Record{}
}

// run is the one that the keys work on.
func (p *Page) run() (run, bool) {
	switch p.now.on().Kind {
	case onStep:
		id, _ := cutStep(p.now.on().ID)
		return p.data.run(id)
	case onRun:
		return p.data.run(p.now.on().ID)
	}
	if e := p.entry(); e.ID != "" {
		for _, name := range []string{"readyRunId", "runId"} {
			if groupOf(e) == groupTaken || groupOf(e) == groupBack { // the run that had it says why
				name = map[string]string{"readyRunId": "runId", "runId": "readyRunId"}[name]
			}
			if r, ok := p.data.run(e.StringProp(name)); ok {
				return r, true
			}
		}
		return run{}, false
	}
	return p.data.run(p.open.ID)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{Cursor: p.now.cursor(), ModeFor: "*", NewKind: "queue", Extra: map[string]string{"view": "queue"}}
	f.Cursor.InHistory = p.open == (place{})
	if p.open.Kind != "" {
		f.Extra["view"], f.ModeFor = p.open.Kind, ""
		f.Extra[p.open.Kind] = p.open.ID
	}
	q := p.queue()
	f.Extra["queue"] = q.ID
	if p.want.ID != "" {
		f.Extra[p.want.Kind] = p.want.ID
	}
	e, r := p.entry(), run{}
	switch {
	case p.now.on().Kind == onMade:
		kind, id, _ := strings.Cut(p.now.on().ID, "/")
		f.Focused, f.HasFocused = s.Record(domain.Ref{Kind: kind, ID: id})
	case p.now.on().Kind == onStep || p.now.on().Kind == onRun:
		r, f.HasFocused = p.run()
		f.Focused = r.record()
	case e.ID != "":
		f.Focused, f.HasFocused = e, true
		f.Extra["on"] = onEntry
	case p.open.Kind == onRun:
		r, f.HasFocused = p.data.run(p.open.ID)
		f.Focused = r.record()
	default:
		f.Focused, f.HasFocused = q, q.ID != ""
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.refresh(s)
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.w, p.h = in.W, in.H
		p.now.off(in.Scrolloff)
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

// refresh takes what the shell read, when it is something else than the last time.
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
		p.open.ID = again.ID // it was handed in again just now, and goes on as that one
	}
	if p.queueID == "" {
		p.queueID = p.queue().ID
	}
	if p.open.Kind == onEntry && p.data.entry(p.open.ID).ID == "" {
		p.home()
	} else if _, ok := p.data.run(p.open.ID); p.open.Kind == onRun && !ok {
		p.home()
	}
	want := p.want
	p.want = domain.Ref{}
	if want.ID != "" {
		p.reveal(want)
		p.want = domain.Ref{} // it is not here: the page shows what it has
	}
}

func (p *Page) home() { p.open, p.came = place{}, nil }

// reveal goes to a queue, an entry or a run. Before the first read it is only kept.
func (p *Page) reveal(ref domain.Ref) {
	if ref.ID == "" {
		return
	}
	if !p.loaded {
		p.want = ref
		return
	}
	p.drawn = ""
	p.want = ref // what is not here yet comes with the next read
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
		e := p.data.entry(ref.ID)
		if e.ID == "" {
			return
		}
		p.home()
		p.queueID = e.StringProp("queueId")
		if groupOf(e) == "" { // it is over, so the list does not have it
			p.enter(place{onEntry, e.ID})
			return
		}
		p.now.move(target{onEntry, e.ID}, 0)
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
		p.came = p.came[:n-1]
		p.open, p.drawn = to.open, ""
		p.now.move(to.at, to.side)
		return
	}
	p.home()
	p.drawn = ""
}

// jump goes to the first stop of the next or the previous block of lines.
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
		next := at
		for i := at + step; i >= 0 && i < len(stops); i += step {
			if i == 0 || stops[i].line != stops[i-1].line+1 {
				next = i
				break
			}
		}
		at = next
	}
	p.now.pick(at)
}

// lay makes the lines again when something in them can be different, and brings the cursor in
// sight. A key that only moves the cursor makes nothing again.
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
			lines = v.entryLines(p.data.entry(p.open.ID))
			first = nil
		case onRun:
			r, _ := p.data.run(p.open.ID)
			lines = v.runLines(r)
			first = v.nextKey(r)
		default:
			lines = v.queueLines(p.queue())
		}
		if !p.loaded {
			lines = []line{text(margin, w-2*margin, "Reading the queues…", "muted")}
		}
		p.now.set(lines, first)
		p.keys = p.keysHere(s)
	}
	if p.now.on() != p.belowOf || p.below == nil {
		p.belowOf, p.below = p.now.on(), nil
		if p.open == (place{}) {
			p.below = v.detail(p.now.on())
		}
	}
	p.now.settle(p.rows())
	p.wake = now.Add(2 * time.Second)
	if p.data.ticking() || !p.loaded {
		p.wake = now.Truncate(time.Second).Add(time.Second)
	} else if _, due := v.due(p.queue()); due && p.open == (place{}) {
		p.wake = now.Truncate(time.Second).Add(time.Second)
	}
}

// keysHere are the keys that start the pipelines of this queue, and those that they started.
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

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	a, pal := c.Area, c.Palette
	c.Screen.FillRect(a, ' ', pal.Text, pal.Bg, 0)
	if a.W < 30 || a.H < 6 {
		c.Screen.DrawTruncated(a.X, a.Y, a.W, "Queues needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	if s != nil {
		if rec := p.Facts(s).Focused; rec.ID != "" {
			page.DrawInlineDots(c.Screen, a.X+margin, a.Y, a.W-2*margin, 1, rec, pal.Bg, pal, s)
		}
	}
	rows := p.rows()
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: a.X, Y: a.Y + 1, W: a.W, H: rows}, Scope: "page", Kind: "region", ID: "list"})
	p.now.draw(c, render.Rect{X: a.X, Y: a.Y + 1, W: a.W, H: rows})
	if p.hasDetail() {
		y := a.Y + 1 + rows
		drawLine(c, a.X, y, a.W, line{Rule: true}, false, spot{})
		for i, l := range p.below[:min(len(p.below), detailLines-1)] {
			drawLine(c, a.X, y+1+i, a.W, l, false, spot{})
		}
	}
	c.Screen.DrawTruncated(a.X+margin, a.Y+a.H-1, a.W-2*margin, p.hint(), pal.Muted, pal.Bg, vt.Attr(0))
}

// hint names the keys that do something here now.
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
	out = append(out, "e steps")
	return strings.Join(out, " · ")
}
