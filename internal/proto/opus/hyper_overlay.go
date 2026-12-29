package opus

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// target is one agent in a batch, with exactly what stopping it does.
type target struct {
	name   string
	effect string
	loses  bool
	skip   bool
	state  string // "", sending, stopped, unknown, kept
	ends   string // the state the fake daemon answers with
	wait   int
}

// batch reviews a set of agents, stops them, and keeps the outcome of each one.
type batch struct {
	targets []target
	at      cursor
	phase   string // closed, review, sending, done
	confirm input
	typing  bool
	frame   int
	clock   clock
}

func newBatch() proto.Component {
	b := &batch{confirm: newInput(""), phase: "review", targets: []target{
		{name: "1 claude", effect: "It is between turns. Resume later from the same point.", ends: "stopped"},
		{name: "4 codex", effect: "Its open question stays in your inbox.", ends: "stopped"},
		{name: "6 claude", effect: "Loses 3 files it has not committed.", loses: true, ends: "stopped"},
		{name: "7 gemini", effect: "Its review is half written; the draft is kept.", ends: "unknown"},
	}}
	return newComponent(proto.KindOverlay, "Stop several agents",
		"A batch you review first: every target with its consequence. Skip the risky one and confirming gets easier; one answer never arrives.", b)
}

func (b *batch) count() (chosen, risky int) {
	for _, t := range b.targets {
		if !t.skip {
			chosen++
			if t.loses {
				risky++
			}
		}
	}
	return chosen, risky
}

func (b *batch) hints() []proto.Hint {
	chosen, risky := b.count()
	switch b.phase {
	case "closed":
		if b.targets[len(b.targets)-1].state != "" || b.targets[0].state != "" {
			return keys("s", "show the batch")
		}
		return keys("s", "stop agents")
	case "sending":
		return keys("esc", "hide, keep going")
	case "done":
		out := keys("j/k", "move")
		if b.targets[b.at.at()].state == "unknown" {
			out = append(out, keys("c", "check again")...)
		}
		return append(out, keys("r", "start over", "esc", "close")...)
	}
	if b.typing {
		return keys("type", "stop", "enter", "confirm", "esc", "back")
	}
	out := keys("j/k", "move", "space", "skip or include")
	if chosen > 0 && risky == 0 {
		out = append(out, keys("enter", fmt.Sprintf("stop %d", chosen))...)
	} else if chosen > 0 {
		out = append(out, keys("enter", "confirm")...)
	}
	return append(out, keys("esc", "cancel")...)
}

func (b *batch) handle(k keymap.Key) bool {
	if b.typing {
		switch k.Name {
		case "esc":
			b.typing = false
		case "enter":
			if strings.TrimSpace(b.confirm.value()) == "stop" {
				b.send()
			}
		default:
			return b.confirm.handle(k)
		}
		return true
	}
	if b.phase == "closed" {
		if k.Name == "s" || k.Name == "enter" {
			b.reopen()
			return true
		}
		return false
	}
	if b.at.move(k, len(b.targets)) {
		return true
	}
	t := &b.targets[b.at.at()]
	switch k.Name {
	case "esc":
		if b.phase != "sending" {
			b.reset()
		}
		b.phase = "closed"
	case "space":
		if b.phase == "review" {
			t.skip = !t.skip
		}
	case "enter":
		if b.phase != "review" {
			return true
		}
		if chosen, risky := b.count(); chosen > 0 && risky > 0 {
			b.typing = true
			b.confirm.set("")
		} else if chosen > 0 {
			b.send()
		}
	case "c":
		if b.phase == "done" && t.state == "unknown" {
			t.state, t.ends, t.wait = "sending", "stopped", 14
			b.phase = "sending"
		}
	case "r":
		if b.phase == "done" {
			b.reset()
		}
	default:
		return false
	}
	return true
}

func (b *batch) reset() {
	for i := range b.targets {
		t := &b.targets[i]
		t.state, t.skip, t.wait = "", false, 0
		t.ends = "stopped"
	}
	b.targets[3].ends = "unknown"
	b.phase = "review"
}

// reopen returns to the batch that is still running, or starts a new review.
func (b *batch) reopen() {
	b.phase = "review"
	for _, t := range b.targets {
		if t.state == "sending" {
			b.phase = "sending"
			return
		}
		if t.state != "" {
			b.phase = "done"
		}
	}
}

func (b *batch) send() {
	b.typing, b.phase = false, "sending"
	for i := range b.targets {
		t := &b.targets[i]
		if t.skip {
			t.state = "kept"
			continue
		}
		t.state, t.wait = "sending", 8+i*9
	}
}

func (b *batch) tick(now time.Time) bool {
	n := b.clock.steps(now, 80*time.Millisecond)
	busy := false
	for i := range b.targets {
		t := &b.targets[i]
		if n == 0 || t.state != "sending" {
			continue
		}
		busy = true
		if t.wait = max(t.wait-n, 0); t.wait == 0 {
			t.state = t.ends
		}
	}
	if !busy {
		return false
	}
	b.frame += n
	for _, t := range b.targets {
		if t.state == "sending" {
			return true
		}
	}
	if b.phase == "sending" {
		b.phase = "done"
	}
	return true
}

func (b *batch) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 14, p) {
		return
	}
	b.drawAgents(c.sub(1, 0, c.w()-2, c.h()-2), p)
	keyBar(c, b.hints(), p)
	if b.phase == "closed" {
		return
	}
	c.sub(0, 0, c.w(), c.h()-1).dim(p.Bg, 50)
	w := min(c.w()-4, 84)
	h := min(len(b.targets)*2+6, c.h()-2)
	box := c.sub((c.w()-w)/2, max((c.h()-h)/3, 0), w, h)
	box.fill(p.Surface)
	b.drawDialog(box.inset(2, 1), p)
}

func (b *batch) drawAgents(c canvas, p render.Palette) {
	in := titled(c, "Agents", b.phase == "closed", p)
	for i, t := range b.targets {
		state := "running"
		switch t.state {
		case "stopped", "unknown":
			state = t.state
		case "sending":
			state = "stopping"
		}
		mark, fg := opMark(state, b.frame, p)
		if state == "stopped" {
			mark, fg = "○", p.Muted
		} else if state == "running" {
			mark, fg = "●", p.Emerald
		}
		in.text(1, 1+i, mark, fg)
		in.text(3, 1+i, t.name, p.Text)
		in.text(16, 1+i, state, fg)
	}
	in.text(1, 6, "Other agents: 8 omp, idle", p.Muted)
}

func (b *batch) drawDialog(c canvas, p render.Palette) {
	chosen, risky := b.count()
	title := fmt.Sprintf("Stop %d agents?", chosen)
	if chosen == 1 {
		title = "Stop 1 agent?"
	}
	switch b.phase {
	case "sending":
		title = "Stopping…"
	case "done":
		title = "Finished"
	}
	c.bold(0, 0, title, p.Text)
	if b.phase == "review" && risky > 0 {
		c.right(c.w(), 0, tx("one of them loses work", p.Rose))
	}
	step := 2
	if c.h() < len(b.targets)*2+4 {
		step = 1
	}
	for i, t := range b.targets {
		row := c.sub(0, 2+i*step, c.w(), step)
		if i == b.at.at() && !b.typing {
			row.fill(p.FocusBg)
			row.vline(0, 0, step, '▌', p.Focus)
		}
		fg := p.Text
		if t.skip {
			fg = p.Muted
		}
		mark, mfg := "■", p.Cyan
		if t.skip {
			mark, mfg = "□", p.Muted
		}
		text, tfg := t.effect, p.TextDim
		if t.loses && !t.skip {
			tfg = p.Rose
		}
		if t.skip {
			text, tfg = "Skipped. It keeps running.", p.Muted
		}
		if t.state != "" {
			mark, mfg = opMark(t.state, b.frame, p)
			text, tfg = map[string]string{
				"sending": "Asked; waiting for its answer.",
				"stopped": "Stopped.",
				"kept":    "Not asked. It keeps running.",
				"unknown": "No answer in 5 seconds. It may have stopped; check before asking again.",
			}[t.state], p.TextDim
			if t.state == "kept" {
				tfg = p.Muted
			}
			if t.state == "unknown" {
				tfg = p.Amber
			}
		}
		row.text(2, 0, mark, mfg)
		row.put(4, 0, 12, t.name, fg, 0)
		if step == 2 {
			row.put(4, 1, row.w()-5, text, tfg, 0)
		} else {
			row.put(15, 0, row.w()-16, text, tfg, 0)
		}
	}
	y := c.h() - 1
	switch {
	case b.typing:
		x := c.spans(0, y, c.w(), tx("Type ", p.TextDim), bo("stop", p.Rose), tx(" to lose those 3 files: ", p.TextDim))
		c.wash(x, y, 10, 1, p.SurfaceHi)
		b.confirm.draw(c, x+1, y, 8, "", p)
	case b.phase == "review" && risky > 0:
		c.put(0, y, c.w(), "Skip 6 claude to confirm with Enter alone.", p.Muted, 0)
	case b.phase == "review" && chosen == 0:
		c.text(0, y, "Every agent is skipped, so there is nothing to do.", p.Muted)
	case b.phase == "review":
		c.text(0, y, "All of these can be resumed.", p.Muted)
	}
}
