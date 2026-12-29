package opus

import (
	"fmt"
	"math"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type trace struct {
	name string
	seed int
	off  bool
}

var scopeSpans = []int{30, 60, 120, 240}

// scope is a live line chart with a crosshair, honest gaps and a table view.
type scope struct {
	traces []trace
	pick   int
	t      int
	held   int
	paused bool
	zoom   int
	back   int // crosshair distance from the newest sample, in seconds
	table  bool
	clock  clock
}

func newScope() proto.Component {
	return newComponent(proto.KindFeedback, "Throughput scope",
		"Tokens a minute for three agents, live. Move the crosshair, zoom, or read it as a table; the gap is a real outage, not a zero.",
		&scope{t: 400, zoom: 1, traces: []trace{{name: "1 claude", seed: 1}, {name: "4 codex", seed: 2}, {name: "7 gemini", seed: 5}}})
}

// value is NaN while the agent could not be measured.
func (s *scope) value(tr trace, t int) float64 {
	if tr.seed == 2 && t%170 > 30 && t%170 < 47 {
		return math.NaN()
	}
	return signal(tr.seed, t, 1000, 800)
}

func (s *scope) color(i int, p render.Palette) vt.Color {
	return []vt.Color{p.Cyan, p.Amber, p.Violet}[i]
}

func (s *scope) hints() []proto.Hint {
	out := keys("left/right", "crosshair", "+/-", "zoom", "1/2/3", "hide or show", "t", "table")
	if s.paused {
		return append(out, keys("space", "resume")...)
	}
	out = append(out, keys("space", "hold")...)
	if s.back > 0 {
		out = append(out, keys("esc", "newest")...)
	}
	return out
}

func (s *scope) handle(k keymap.Key) bool {
	size := scopeSpans[s.zoom]
	step := max(size/60, 1)
	switch k.Name {
	case "left", "h":
		s.back = min(s.back+step, size-1)
	case "right", "l":
		s.back = max(s.back-step, 0)
	case "home", "g":
		s.back = size - 1
	case "end", "G":
		s.back = 0
	case "+", "=":
		s.zoom = max(s.zoom-1, 0)
		s.back = min(s.back, scopeSpans[s.zoom]-1)
	case "-", "_":
		s.zoom = min(s.zoom+1, len(scopeSpans)-1)
	case "1", "2", "3":
		tr := &s.traces[int(k.Rune-'1')]
		tr.off = !tr.off
	case "t":
		s.table = !s.table
	case "space", "p":
		s.paused = !s.paused
		if !s.paused {
			s.t += s.held
			s.held = 0
		}
	case "esc":
		if s.back == 0 && !s.paused {
			return false
		}
		s.back = 0
		if s.paused {
			s.paused = false
			s.t += s.held
			s.held = 0
		}
	default:
		return false
	}
	return true
}

func (s *scope) tick(now time.Time) bool {
	n := s.clock.steps(now, 500*time.Millisecond)
	if n == 0 {
		return false
	}
	if s.paused {
		s.held += n
		return true
	}
	s.t += n
	return true
}

func (s *scope) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 12, p) {
		return
	}
	size := scopeSpans[s.zoom]
	in := c.sub(1, 0, c.w()-2, c.h()-2)
	state := []span{tx("✓ live", p.Emerald)}
	if s.paused {
		state = []span{bo("‖ held", p.Amber), tx(fmt.Sprintf(", %d new samples", s.held), p.TextDim)}
	}
	in.spans(0, 0, in.w(), bo("Tokens a minute", p.Text), tx(fmt.Sprintf("   last %d samples", size), p.Muted))
	in.right(in.w(), 0, state...)

	s.drawReadout(in.sub(0, 2, in.w(), 4), size, p)
	area := in.sub(0, 7, in.w(), in.h()-7)
	if s.table {
		s.drawTable(area, size, p)
	} else {
		s.drawChart(area, size, p)
	}
	keyBar(c, s.hints(), p)
}

// drawReadout is the numeric twin of the chart: value here, average and peak.
func (s *scope) drawReadout(c canvas, size int, p render.Palette) {
	where := "now"
	if s.back > 0 {
		where = fmt.Sprintf("%d back", s.back)
	}
	cols := []int{22, 34, 46}
	for i, h := range []string{where, "average", "peak"} {
		c.right(cols[i], 0, tx(h, map[bool]vt.Color{true: p.Focus, false: p.Muted}[i == 0]))
	}
	for i, tr := range s.traces {
		y := i + 1
		mark, fg, name := "■", s.color(i, p), p.Text
		if tr.off {
			mark, fg, name = "□", p.Muted, p.Muted
		}
		c.spans(0, y, 14, tx(fmt.Sprintf("%d ", i+1), p.Muted), tx(mark+" ", fg), tx(tr.name[2:], name))
		sum, n, peak := 0.0, 0, 0.0
		for t := s.t - size + 1; t <= s.t; t++ {
			if v := s.value(tr, t); !math.IsNaN(v) {
				sum, n, peak = sum+v, n+1, max(peak, v)
			}
		}
		v := s.value(tr, s.t-s.back)
		if math.IsNaN(v) {
			c.right(cols[0], y, tx("no data", p.Amber))
		} else {
			c.right(cols[0], y, tx(fmt.Sprintf("%.0f", v), name))
		}
		c.right(cols[1], y, tx(fmt.Sprintf("%.0f", sum/float64(max(n, 1))), p.TextDim))
		c.right(cols[2], y, tx(fmt.Sprintf("%.0f", peak), p.TextDim))
		if missing := size - n; missing > 0 && c.w() > 74 {
			c.text(50, y, fmt.Sprintf("%d samples missing", missing), p.Amber)
		}
	}
}

func (s *scope) drawChart(c canvas, size int, p render.Palette) {
	const top = 2400
	area := axis(c.sub(0, 0, c.w(), c.h()-1), top, func(v float64) string { return tokens(int(v)) }, p)
	x := area.w() - 1 - s.back*area.w()/size
	area.vline(x, 0, area.h(), '│', p.Focus)
	g := newPlot(area.w(), area.h())
	for i, tr := range s.traces {
		if tr.off {
			continue
		}
		vals := make([]float64, size)
		for j := range vals {
			vals[j] = s.value(tr, s.t-size+1+j)
		}
		g.line(vals, top, s.color(i, p), false)
	}
	g.draw(area)
	x0 := c.w() - area.w()
	c.text(x0, c.h()-1, fmt.Sprintf("−%d", size), p.Muted)
	c.right(c.w(), c.h()-1, tx("now", p.Muted))
}

func (s *scope) drawTable(c canvas, size int, p render.Palette) {
	c.right(12, 0, tx("sample", p.Muted))
	for i, tr := range s.traces {
		c.right(24+i*12, 0, tx(tr.name[2:], s.color(i, p)))
	}
	step := max(size/max(c.h()-1, 1), 1)
	rows := c.h() - 1
	near := min(s.back/step, rows-1)
	for y := range rows {
		back := y * step
		if back >= size {
			return
		}
		row := c.sub(0, y+1, min(c.w(), 50), 1)
		if y == near {
			row.fill(p.FocusBg)
			back = s.back
		}
		label := "now"
		if back > 0 {
			label = fmt.Sprintf("−%d", back)
		}
		row.right(12, 0, tx(label, p.Muted))
		for i, tr := range s.traces {
			v := s.value(tr, s.t-back)
			switch {
			case tr.off:
				row.right(24+i*12, 0, tx("hidden", p.Muted))
			case math.IsNaN(v):
				row.right(24+i*12, 0, tx("no data", p.Amber))
			default:
				row.right(24+i*12, 0, tx(fmt.Sprintf("%.0f", v), p.TextDim))
			}
		}
	}
}
