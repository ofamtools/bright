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

type meterAgent struct {
	name  string
	task  string
	state string
	cents int
	seed  int
}

type provider struct {
	name  string
	used  float64 // NaN when the provider cannot be read
	note  string
	stale int
}

const (
	panelSpend = iota
	panelLimits
	panelAgents
	panelHours
	panelCount
)

var panelNames = []string{"Spend today", "Provider limits", "Agents", "When agents work"}

// dashboard shows four measurements, each with a unit, an age and a way in.
type dashboard struct {
	agents    []meterAgent
	providers []provider
	spend     []float64
	focus     int
	zoomed    bool
	jumping   bool
	paused    bool
	at        cursor
	t         int
	held      int
	clock     clock
}

func newDashboard() proto.Component {
	var spend []float64
	total := 0.0
	for i := range 96 {
		if i > 26 {
			total += signal(4, i, 0.06, 0.07)
		}
		spend = append(spend, total)
	}
	d := &dashboard{t: 60, spend: spend, agents: []meterAgent{
		{"1 claude", "Keep needs_input", "running", 112, 1},
		{"4 codex", "Rebase scheduler", "waiting on you", 64, 2},
		{"6 claude", "Label new issues", "running", 48, 3},
		{"7 gemini", "Review #222", "running", 21, 5},
		{"8 omp", "none", "idle", 0, 0},
	}, providers: []provider{
		{"Anthropic", 0.62, "resets in 1h 12m", 3},
		{"OpenAI", 0.18, "resets in 4h 40m", 5},
		{"Google", math.NaN(), "no answer", 190},
		{"OpenRouter", 0, "not used today", 4},
	}}
	return newComponent(proto.KindPage, "Operations dashboard",
		"Four live measurements with units and ages. Press o for jump letters, enter to open one, p to hold the numbers still.", d)
}

func (d *dashboard) hints() []proto.Hint {
	if d.jumping {
		return keys("a/s/d/f", "go to a panel", "esc", "cancel")
	}
	out := keys("tab", "next panel", "o", "jump")
	if d.focus == panelAgents {
		out = append(out, keys("j/k", "agent")...)
	}
	if d.zoomed {
		out = append(out, keys("esc", "back to all")...)
	} else {
		out = append(out, keys("enter", "open")...)
	}
	if d.paused {
		return append(out, keys("p", "resume")...)
	}
	return append(out, keys("p", "pause")...)
}

func (d *dashboard) handle(k keymap.Key) bool {
	if d.jumping {
		d.jumping = false
		for i, key := range []string{"a", "s", "d", "f"} {
			if k.Name == key {
				d.focus = i
			}
		}
		return true
	}
	if d.focus == panelAgents && d.at.move(k, len(d.agents)) {
		return true
	}
	switch k.Name {
	case "tab":
		d.focus = (d.focus + 1) % panelCount
	case "backtab":
		d.focus = (d.focus + panelCount - 1) % panelCount
	case "o":
		d.jumping = true
	case "enter":
		d.zoomed = true
	case "p":
		d.paused = !d.paused
		if !d.paused {
			d.t += d.held
			d.held = 0
		}
	case "esc":
		if !d.zoomed {
			return false
		}
		d.zoomed = false
	default:
		return false
	}
	return true
}

func (d *dashboard) tick(now time.Time) bool {
	n := d.clock.steps(now, time.Second)
	if n == 0 {
		return false
	}
	if d.paused {
		d.held += n
		return true
	}
	d.t += n
	return true
}

func (d *dashboard) draw(c canvas, p render.Palette) {
	if tooSmall(c, 38, 10, p) {
		return
	}
	state := []span{tx("✓ live", p.Emerald), tx("  every second", p.Muted)}
	if d.paused {
		state = []span{bo("‖ held", p.Amber), tx(fmt.Sprintf("  %ds behind", d.held), p.TextDim)}
	}
	c.bold(1, 0, "bright", p.Text)
	c.right(c.w()-1, 0, state...)
	body := c.sub(1, 2, c.w()-2, c.h()-4)
	switch {
	case d.zoomed || c.w() < 76 || c.h() < 20:
		note := fmt.Sprintf("%d of %d", d.focus+1, panelCount)
		c.text(9, 0, note, p.Muted)
		d.drawPanel(body, d.focus, true, p)
	default:
		left := body.w()*56/100 - 1
		right := body.w() - left - 3
		top := body.h() / 2
		d.drawPanel(body.sub(0, 0, left, top-1), panelSpend, false, p)
		d.drawPanel(body.sub(left+3, 0, right, top-1), panelLimits, false, p)
		d.drawPanel(body.sub(0, top, left, body.h()-top), panelAgents, false, p)
		d.drawPanel(body.sub(left+3, top, right, body.h()-top), panelHours, false, p)
	}
	keyBar(c, d.hints(), p)
}

func (d *dashboard) drawPanel(c canvas, i int, big bool, p render.Palette) {
	notes := []string{"2s ago", "", "tokens a minute", "last 7 days"}
	in := titled(c, panelNames[i], i == d.focus, p, tx(notes[i], p.Muted))
	if d.jumping {
		c.pill(0, 0, string("asdf"[i]), p.Bg, p.Amber, bold)
	}
	in = in.sub(0, 1, in.w(), in.h()-1)
	switch i {
	case panelSpend:
		d.drawSpend(in, p)
	case panelLimits:
		d.drawLimits(in, big, p)
	case panelAgents:
		d.drawAgents(in, big, p)
	case panelHours:
		d.drawHours(in, p)
	}
}

func (d *dashboard) drawSpend(c canvas, p render.Palette) {
	total := d.spend[len(d.spend)-1] + float64(d.t-60)*0.002
	c.spans(0, 0, c.w(), bo(fmt.Sprintf("$%.2f", total), p.Text), tx(" of $10.00", p.Muted), tx(fmt.Sprintf("   on track for $%.2f", total*1.4), p.TextDim))
	area := axis(c.sub(0, 2, c.w(), c.h()-3), 10, func(v float64) string { return fmt.Sprintf("$%.0f", v) }, p)
	g := newPlot(area.w(), area.h())
	// The day is 144 ten-minute slots; what has not happened yet stays empty.
	day := append([]float64(nil), d.spend...)
	day[len(day)-1] = total
	for len(day) < 144 {
		day = append(day, math.NaN())
	}
	g.line(day, 10, p.Violet, true)
	g.draw(area)
	y := c.h() - 1
	x0 := c.w() - area.w()
	for i, l := range []string{"00:00", "06:00", "12:00", "18:00"} {
		c.text(x0+i*area.w()/4, y, l, p.Muted)
	}
}

func (d *dashboard) drawLimits(c canvas, big bool, p render.Palette) {
	step := 2
	if c.h() >= 12 {
		step = 3
	}
	for i, v := range d.providers {
		y := i * step
		c.put(0, y, 11, v.name, p.Text, 0)
		w, noteX, noteY := max(c.w()-37, 6), c.w()-18, y
		if c.w() < 50 {
			w, noteX, noteY = max(c.w()-17, 6), 12, y+1
		}
		if math.IsNaN(v.used) {
			// Missing is drawn as missing, never as an empty bar.
			c.hline(12, y, w, '╌', p.Muted)
			c.text(12+w+2, y, "  ?", p.Amber)
			c.put(noteX, noteY, 18, v.note, p.Amber, 0)
		} else {
			fg := p.Cyan
			if v.used > 0.85 {
				fg = p.Rose
			}
			c.meter(12, y, w, v.used, fg, p.SurfaceHi)
			c.right(12+w+5, y, tx(fmt.Sprintf("%.0f%%", v.used*100), p.Text))
			c.put(noteX, noteY, 18, v.note, p.Muted, 0)
		}
		if big {
			if noteY > y {
				noteX = 30
			}
			c.text(12+(noteX-12)*(noteY-y), y+1, "read "+ago(v.stale+(d.t-60)%6), p.Muted)
		}
	}
}

func (d *dashboard) drawAgents(c canvas, big bool, p render.Palette) {
	d.at.clamp(len(d.agents))
	rateX := c.w() - 14
	from, to := d.at.window(len(d.agents), c.h())
	if big {
		to = min(len(d.agents), 5)
	}
	wide := min(rateX-13, 18)
	for y, a := range d.agents[from:to] {
		row := c.sub(0, y, c.w(), 1)
		if from+y == d.at.at() && d.focus == panelAgents {
			row.fill(p.FocusBg)
		}
		rate := signal(a.seed, d.t, 900, 700)
		fg := p.Text
		if a.state != "running" {
			fg = p.TextDim
			rate = 0
		}
		row.put(0, 0, 10, a.name, fg, 0)
		row.put(10, 0, rateX-32, a.task, p.TextDim, 0)
		if a.state == "running" {
			vals := make([]int, wide)
			for i := range vals {
				vals[i] = int(signal(a.seed, d.t-wide+1+i, 900, 700))
			}
			row.spark(rateX-2-wide, 0, wide, vals, 2000, p.Cyan)
			row.right(rateX+6, 0, tx(fmt.Sprintf("%.0f", rate), p.Text))
		} else {
			tint := vt.Color(p.Muted)
			if a.state != "idle" {
				tint = p.Amber
			}
			row.put(rateX-2-wide, 0, 24, a.state, tint, 0)
		}
		row.right(c.w(), 0, tx(fmt.Sprintf("$%.2f", float64(a.cents)/100), p.TextDim))
	}
	if !big || c.h() < 12 {
		return
	}
	a := d.agents[d.at.at()]
	y := 7
	c.bold(0, y, a.name, p.Text)
	if a.state != "running" {
		c.text(0, y+2, "No tokens now: this agent is "+a.state+".", p.TextDim)
		return
	}
	area := axis(c.sub(0, y+2, c.w(), c.h()-y-2), 2000, func(v float64) string { return tokens(int(v)) }, p)
	vals := make([]float64, area.w()*2)
	for i := range vals {
		vals[i] = signal(a.seed, d.t-len(vals)+i, 900, 700)
	}
	g := newPlot(area.w(), area.h())
	g.line(vals, 2000, p.Cyan, false)
	g.draw(area)
}

func (d *dashboard) drawHours(c canvas, p render.Palette) {
	days := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	cell := max((c.w()-4)/24, 1)
	most, when := 0.0, ""
	for y, day := range days {
		if y >= c.h()-2 {
			break
		}
		c.text(0, y, day, p.Muted)
		for h := range 24 {
			v := signal(y+2, h, 0.4, 0.5)
			if h < 7 || y > 4 {
				v /= 4
			}
			if v > most {
				most, when = v, fmt.Sprintf("%s %02d:00", day, h)
			}
			c.wash(4+h*cell, y, cell, 1, mix(p.Surface, p.Cyan, int(min(v, 1)*85)))
		}
	}
	y := min(len(days), c.h()-2)
	for _, h := range []int{0, 6, 12, 18} {
		c.text(4+h*cell, y, fmt.Sprintf("%02d", h), p.Muted)
	}
	c.spans(4, y+1, c.w()-4, tx("busiest ", p.Muted), tx(when, p.TextDim))
}
