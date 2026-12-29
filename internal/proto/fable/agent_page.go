package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

const (
	playRunning = iota
	playDone
	playStopped
)

// playback is one turn as far as it has streamed.
type playback struct {
	t     turn
	calls int
	chars int
	wait  int
	state int
}

func (b *playback) advance() {
	if b.calls < len(b.t.calls) {
		b.wait++
		if b.wait >= clamp(b.t.calls[b.calls].ms/150, 2, 10) {
			b.calls, b.wait = b.calls+1, 0
		}
		return
	}
	b.chars += 6
	if b.chars >= len([]rune(b.t.reply)) {
		b.state = playDone
	}
}

func (b *playback) stop()         { b.state = playStopped }
func (b *playback) running() bool { return b.state == playRunning }

func (b *playback) rows(c render.Palette, w, mode, loader, frame int) []row {
	out := []row{{{"› ", c.Accent, bold}, {b.t.ask, c.Text, bold}}, {}}
	tools := toolView{mode: mode, done: b.calls, busy: b.running(), frame: frame, open: -1, sel: -1}.rows(c, b.t.calls)
	if len(tools) > 0 {
		out = append(append(out, tools...), row{})
	}
	reply := []rune(b.t.reply)
	if b.chars > 0 {
		out = append(out, proseRows(string(reply[:min(b.chars, len(reply))]), w, c.Text)...)
	}
	switch b.state {
	case playRunning:
		if b.chars == 0 {
			out = append(out, loaderRow(c, loader, "Working", frame))
		}
	case playDone:
		out = append(out, row{}, usageRow(c, b.t), row{})
	case playStopped:
		out = append(out, row{{"  interrupted", c.Amber, 0}}, row{})
	}
	return out
}

type agentPage struct {
	in     *line
	style  int
	script []turn
	log    []*playback
	scroll int
	clock  beat
}

func newAgentPage() *agentPage {
	return &agentPage{in: newLine("", 200), script: agentTurns()}
}

func (a *agentPage) current() *playback {
	if n := len(a.log); n > 0 && a.log[n-1].running() {
		return a.log[n-1]
	}
	return nil
}

func (a *agentPage) hints() []proto.Hint {
	if a.current() != nil {
		return hints("esc", "interrupt", "up/down", "scroll")
	}
	h := hints("type", "ask the agent", "enter", "send", "tab", "input style: "+agentInputStyles[a.style])
	if len(a.log) > 0 {
		h = append(h, hints("up/down", "scroll")...)
	}
	if !a.in.empty() {
		h = append(h, hints("esc", "clear")...)
	}
	return h
}

func (a *agentPage) handle(k keymap.Key) bool {
	cur := a.current()
	switch k.Name {
	case "esc":
		switch {
		case cur != nil:
			cur.stop()
		case !a.in.empty():
			a.in.clear()
		case a.scroll > 0:
			a.scroll = 0
		default:
			return false
		}
	case "tab":
		a.style = (a.style + 1) % len(agentInputStyles)
	case "up":
		a.scroll++
	case "down":
		a.scroll = max(a.scroll-1, 0)
	case "pgup":
		a.scroll += 8
	case "pgdn":
		a.scroll = max(a.scroll-8, 0)
	case "enter":
		if cur == nil && !a.in.empty() {
			t := a.script[len(a.log)%len(a.script)]
			t.ask = a.in.text()
			a.log = append(a.log, &playback{t: t})
			a.in.clear()
			a.scroll = 0
		}
	default:
		return a.in.handle(k)
	}
	return true
}

func (a *agentPage) tick(now time.Time) bool {
	cur := a.current()
	if cur == nil || !a.clock.step(now, 80*time.Millisecond) {
		return false
	}
	cur.advance()
	return true
}

func (a *agentPage) draw(p pen) {
	c := p.c()
	rows := agentBanner(c, "fable-5.2", p.h() >= 30, p.w())
	if len(a.log) == 0 {
		rows = append(rows,
			row{{"  Ask about panes, pipelines, PRs or lanes. For example:", c.TextDim, 0}},
			row{},
			row{{"    why is pr-318-babysit red?", c.Text, 0}},
			row{{"    what are the other lanes doing?", c.Text, 0}},
			row{{"    summarise the open questions", c.Text, 0}})
	}
	for _, b := range a.log {
		rows = append(rows, b.rows(c, p.w(), 0, 0, a.clock.frame())...)
	}
	top := max(p.h()-4, 0)
	a.scroll = p.sub(0, 0, p.w(), top).tail(rows, a.scroll)

	placeholder := "Ask anything"
	if a.current() != nil {
		placeholder = "esc to interrupt"
	}
	agentInput(p, top, a.style, a.in, true, placeholder)
	status := p.sub(0, top+3, p.w(), 1)
	x := status.put(2, 0, "~/proj/bright", c.Muted)
	x = status.put(x, 0, "  lane/daemon-mux", c.Muted)
	if a.scroll > 0 {
		status.put(x, 0, "  ↑ "+itoa(a.scroll)+" lines back", c.Amber)
	}
	status.right(max(status.w()-22, 0), 0, 20, agentInputStyles[a.style]+" input", c.Muted)
}
