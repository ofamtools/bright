package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

// agentRecord inspects one finished turn in each of the four tool display modes.
type agentRecord struct {
	t         turn
	mode      int
	sel       sel
	open      bool
	reasoning bool
}

func newAgentRecord() *agentRecord {
	ts := agentTurns()
	t := ts[0]
	t.calls = append(t.calls, ts[1].calls[:2]...)
	t.reply = "The lint failure was a shadowed err at server.go:88. I renamed it to dialErr and go vet is clean. Nothing is pushed yet: say the word and I will push to lane/daemon-mux."
	return &agentRecord{t: t}
}

func (a *agentRecord) selectable() bool { return a.mode < 2 }

func (a *agentRecord) hints() []proto.Hint {
	h := hints("tab", "tool display: "+agentToolModes[a.mode], "1/2/3/4", "pick display")
	if a.selectable() {
		h = append(h, hints("j/k", "select call", "enter", "show output")...)
	}
	h = append(h, hints("r", "reasoning")...)
	if a.open && a.selectable() {
		h = append(h, hints("esc", "hide output")...)
	}
	return h
}

func (a *agentRecord) handle(k keymap.Key) bool {
	if d := step(k, true); d != 0 && a.selectable() {
		a.sel.move(d, len(a.t.calls))
		return true
	}
	switch k.Name {
	case "tab":
		a.mode = (a.mode + 1) % len(agentToolModes)
	case "backtab":
		a.mode = (a.mode + len(agentToolModes) - 1) % len(agentToolModes)
	case "1", "2", "3", "4":
		a.mode = int(k.Name[0] - '1')
	case "enter", "space":
		if a.selectable() {
			a.open = !a.open
		}
	case "r":
		a.reasoning = !a.reasoning
	case "esc":
		if !a.open || !a.selectable() {
			return false
		}
		a.open = false
	default:
		return false
	}
	return true
}

func (a *agentRecord) tick(time.Time) bool { return false }

func (a *agentRecord) draw(p pen) {
	c := p.c()
	x := p.putA(2, 0, "Turn 14", c.Text, bold)
	p.put(x, 0, "  fable-5.2 · 6 steps · 8.4s · $0.07", c.Muted)
	x = p.put(2, 1, "tool display  ", c.Muted)
	for i, m := range agentToolModes {
		fg, attr := c.TextDim, plain
		if i == a.mode {
			fg, attr = p.focus(), bold|underline
		}
		x = p.putA(x, 1, m, fg, attr) + 2
	}

	at, open := -1, -1
	if a.selectable() {
		at = a.sel.at()
		if a.open {
			open = at
		}
	}
	view := toolView{mode: a.mode, done: len(a.t.calls), open: open, sel: at, focus: p.focus()}
	rows := []row{{{"› ", c.Accent, bold}, {a.t.ask, c.Text, bold}}, {}}
	if a.reasoning {
		for _, l := range wrap("The pipeline failed in ci watch, so the PR checks are the place to look. Lint is optional; if that is the only red check the fix is probably small.", p.w()-6) {
			rows = append(rows, row{{"  " + l, c.Muted, italic}})
		}
		rows = append(rows, row{})
	}
	at = len(rows)
	tools := view.rows(c, a.t.calls)
	for i, r := range tools {
		if len(r) > 0 && r[0].s == "› " {
			at = len(rows) + i
		}
	}
	rows = append(rows, tools...)
	if len(tools) > 0 {
		rows = append(rows, row{})
	} else {
		rows = append(rows, row{{"  " + itoa(len(a.t.calls)) + " tool calls hidden", c.Muted, italic}}, row{})
	}
	rows = append(rows, proseRows(a.t.reply, p.w(), c.Text)...)
	rows = append(rows, row{}, usageRow(c, a.t))
	p.sub(0, 3, p.w(), p.h()-3).around(rows, at)
}
