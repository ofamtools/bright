package monitor

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
)

// board is the dashboard: six tiles, one of them focused, and the table of
// samples behind the focused one.
type board struct {
	ms      []*metric
	focus   int
	cols    int // tiles per row of the last drawing; arrow keys follow it
	details bool
	rows    kit.Cursor
	paused  bool
	step    int
	secs    int
	beat    kit.Beat
}

// New returns the dashboard page.
func New() proto.Component {
	return look.New(proto.KindPage, "Fleet monitor",
		"Six measurements with unit and age: pause the samples and watch them go stale, open one for its numbers.",
		34, 9, &board{ms: metrics(), step: 40, cols: 2})
}

func (b *board) Typing() bool { return false }

func (b *board) Hints() []proto.Hint {
	pause := "pause samples"
	if b.paused {
		pause = "resume samples"
	}
	if b.details {
		return kit.Hints("j/k", "older and newer", "esc", "back to the tiles", "p", pause, "r", "sample now")
	}
	return kit.Hints("h/j/k/l", "tile (or arrows)", "enter", "numbers", "p", pause, "r", "sample now", "tab", "next tile")
}

func (b *board) Handle(k keymap.Key) bool {
	switch k.Name {
	case "p":
		b.paused = !b.paused
		return true
	case "r":
		b.sample()
		return true
	}
	if b.details {
		if k.Name == "esc" || k.Name == "enter" {
			b.details = false
			return true
		}
		return b.rows.Key(k, len(b.ms[b.focus].samples()))
	}
	n := len(b.ms)
	move := 0
	switch k.Name {
	case "enter":
		b.details = true
		b.rows.Set(0)
	case "tab":
		b.focus = (b.focus + 1) % n
	case "backtab":
		b.focus = (b.focus + n - 1) % n
	case "left", "h":
		move = -1
	case "right", "l":
		move = 1
	case "up", "k":
		move = -b.cols
	case "down", "j":
		move = b.cols
	default:
		return false
	}
	if to := b.focus + move; to >= 0 && to < n {
		b.focus = to
	}
	return true
}

func (b *board) sample() {
	for _, m := range b.ms {
		m.sample(b.step)
	}
	b.step++
}

// Tick lets a second pass: every sample gets older, and every other second
// brings a new one unless the samples are paused.
func (b *board) Tick(now time.Time) bool {
	if !b.beat.Step(now, time.Second) {
		return false
	}
	b.secs++
	for _, m := range b.ms {
		m.older()
	}
	if !b.paused && b.secs%2 == 0 {
		b.sample()
	}
	return true
}

func (b *board) Draw(p kit.Pen) {
	c := look.Of(p)
	p.Bold(1, 0, "Fleet monitor", c.Text)
	state, more, col := "● LIVE", "  a sample every 2s", c.Info
	if b.paused {
		state, more, col = "◆ PAUSED", "  values are getting old", c.Warn
	}
	if p.W() >= 60 {
		state += more
	}
	p.Right(16, 0, p.W()-17, state, col)
	body := p.Sub(0, 1, p.W(), p.H()-1)
	if b.details {
		b.drawDetails(body)
		return
	}
	b.cols = 1
	if body.W() >= 60 {
		b.cols = 2
	}
	rows := (len(b.ms) + b.cols - 1) / b.cols
	if tileH := body.H() / rows; tileH >= 6 {
		w := body.W() / b.cols
		for i, m := range b.ms {
			b.drawTile(body.Sub(i%b.cols*w, i/b.cols*tileH, w, tileH), m, i == b.focus)
		}
		return
	}
	// Too low for six tiles: one line each, and the focused one in full below.
	b.cols = 1
	for i, m := range b.ms {
		b.drawLine(body, i, m)
	}
	if rest := body.H() - len(b.ms) - 1; rest >= 6 {
		b.drawTile(body.Sub(0, len(b.ms)+1, body.W(), min(rest, 7)), b.ms[b.focus], true)
	}
}

// note is the word for a tile's state and whether it needs the reader.
func (b *board) note(m *metric) (string, bool) {
	_, ok := m.last()
	switch {
	case !ok:
		return "NO DATA", true
	case m.high():
		return "HIGH", true
	case m.seconds() > 5:
		return "STALE", true
	}
	return "ok", false
}

func (b *board) drawTile(p kit.Pen, m *metric, focused bool) {
	c := look.Of(p)
	word, loud := b.note(m)
	in := p.Panel(m.label(), "", focused)
	valueCol, wordCol := c.Text, c.Muted
	if loud {
		wordCol = c.Warn
	}
	if _, ok := m.last(); !ok {
		valueCol = c.Muted
	}
	in.Bold(0, 0, m.value(), valueCol)
	in.Right(in.W()-9, 0, 9, word, wordCol)
	switch m.kind() {
	case chartGauge:
		fill := c.Info
		if m.high() {
			fill = c.Warn
		}
		x := look.Gauge(in, 0, 1, in.W()-6, max(m.samples()[len(m.samples())-1], 0), m.total(), fill)
		in.Right(x, 1, 5, strconv.Itoa(m.percent())+"%", c.Text)
		in.Put(0, 2, m.meaning(), c.Muted)
	case chartSpark:
		in.Put(0, 1, look.Spark(m.samples(), in.W()), c.Info)
		lo, hi := look.Range(m.samples())
		in.Put(0, 2, "low "+strconv.Itoa(lo)+"  high "+strconv.Itoa(hi)+"  "+m.meaning(), c.Muted)
	default:
		in.Put(0, 1, m.meaning(), c.Muted)
	}
	ageCol := c.Faint
	if m.seconds() > 5 {
		ageCol = c.Warn
	}
	in.Put(0, in.H()-1, m.fresh(), ageCol)
}

func (b *board) drawLine(p kit.Pen, y int, m *metric) {
	c := look.Of(p)
	row := p.Sub(0, y, p.W(), 1)
	if y == b.focus {
		row = p.Select(y, true)
	}
	word, loud := b.note(m)
	wordCol := c.Muted
	if loud {
		wordCol = c.Warn
	}
	x := look.Mark(row, 0, 0, y == b.focus, true)
	x = row.Cell(x, 0, 15, m.label(), c.Text)
	x = row.Right(x, 0, 11, m.value(), c.Text)
	x = row.Cell(x+1, 0, 8, word, wordCol)
	if row.W()-x > 8 {
		row.Right(x, 0, row.W()-x-1, look.Secs(m.seconds())+" old", c.Faint)
	}
}

// drawDetails is the way from the chart to its numbers: one row per sample.
func (b *board) drawDetails(p kit.Pen) {
	c := look.Of(p)
	m := b.ms[b.focus]
	in := p.Panel(m.label()+": samples", m.fresh(), true)
	in.Put(0, 0, look.Spark(m.samples(), in.W()), c.Info)
	in.Put(2, 2, kit.Pad("AGE", 10)+kit.Pad("VALUE", 14)+"AGAINST THE HIGHEST", c.Faint)
	_, hi := look.Range(m.samples())
	if m.total() > 0 {
		hi = m.total()
	}
	list := in.Sub(0, 3, in.W(), in.H()-3)
	n := len(m.samples())
	from, to := b.rows.Window(n, list.H())
	for i := from; i < to; i++ {
		y := i - from
		row := list.Sub(0, y, list.W(), 1)
		if i == b.rows.At(n) {
			row = list.Select(y, true)
		}
		v := m.samples()[n-1-i] // newest first
		x := look.Mark(row, 0, 0, i == b.rows.At(n), true)
		x = row.Cell(x, 0, 10, look.Secs(m.seconds()+i*2), c.Muted)
		if v < 0 {
			row.Cell(x, 0, 30, "no data", c.Muted)
			continue
		}
		x = row.Cell(x, 0, 14, m.format(v), c.Text)
		look.Gauge(row, x, 0, min(row.W()-x-1, 30), v, max(hi, 1), c.Info)
	}
}
