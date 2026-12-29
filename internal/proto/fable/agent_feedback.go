package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

const (
	runGoing = iota
	runPaused
	runRetrying
	runFinished
	runOverCost
	runStopped
)

// agentFeedback is a live run: loader, step and cost budgets, and the event log.
type agentFeedback struct {
	calls   []toolCall
	done    int
	wait    int
	state   int
	loader  int
	cents   int
	budget  int
	inTok   int
	outTok  int
	retry   int
	retryIn int
	clock   beat
}

func newAgentFeedback() *agentFeedback {
	var calls []toolCall
	for range 2 {
		for _, t := range agentTurns() {
			calls = append(calls, t.calls...)
		}
	}
	return &agentFeedback{calls: calls, budget: 100}
}

func (a *agentFeedback) active() bool { return a.state == runGoing || a.state == runRetrying }

func (a *agentFeedback) hints() []proto.Hint {
	h := hints("tab", "loader: "+agentLoaders[a.loader], "+/-", "cost limit")
	switch a.state {
	case runGoing:
		return append(h, hints("space", "pause", "e", "inject a 429", "esc", "interrupt")...)
	case runRetrying:
		return append(h, hints("esc", "interrupt")...)
	case runPaused:
		return append(h, hints("space", "resume", "r", "restart")...)
	case runOverCost:
		return append(h, hints("+", "raise the limit to continue", "r", "restart")...)
	}
	return append(h, hints("r", "restart")...)
}

func (a *agentFeedback) handle(k keymap.Key) bool {
	switch k.Name {
	case "tab":
		a.loader = (a.loader + 1) % len(agentLoaders)
	case "space":
		switch a.state {
		case runGoing:
			a.state = runPaused
		case runPaused:
			a.state = runGoing
		default:
			return false
		}
	case "+", "=":
		a.budget = min(a.budget+25, 300)
		if a.state == runOverCost && a.cents < a.budget {
			a.state = runGoing
		}
	case "-", "_":
		a.budget = max(a.budget-25, 25)
	case "e":
		if a.state != runGoing {
			return false
		}
		a.state, a.retry, a.retryIn = runRetrying, a.retry+1, 20
	case "r":
		fresh := newAgentFeedback()
		fresh.loader, fresh.budget, fresh.clock = a.loader, a.budget, a.clock
		*a = *fresh
	case "esc":
		if !a.active() {
			return false
		}
		a.state = runStopped
	default:
		return false
	}
	return true
}

func (a *agentFeedback) tick(now time.Time) bool {
	if !a.active() || !a.clock.step(now, 100*time.Millisecond) {
		return false
	}
	if a.state == runRetrying {
		if a.retryIn--; a.retryIn <= 0 {
			a.state = runGoing
		}
		return true
	}
	if a.cents >= a.budget {
		a.state = runOverCost
		return true
	}
	a.wait++
	if a.wait >= clamp(a.calls[a.done].ms/200, 2, 8) {
		a.wait = 0
		a.cents += 6 + a.calls[a.done].ms/300
		a.inTok += 3100 + 40*a.calls[a.done].ms/10
		a.outTok += 90 + a.done*7
		if a.done++; a.done >= len(a.calls) {
			a.state = runFinished
		}
	}
	return true
}

func money(cents int) string {
	c := itoa(cents % 100)
	if len(c) < 2 {
		c = "0" + c
	}
	return "$" + itoa(cents/100) + "." + c
}

func (a *agentFeedback) draw(p pen) {
	c := p.c()
	frame := a.clock.frame()
	var head row
	switch a.state {
	case runGoing:
		head = loaderRow(c, a.loader, "Working", frame)
	case runPaused:
		head = row{{"  ‖ Paused", c.Amber, bold}, {"  space resumes", c.Muted, 0}}
	case runRetrying:
		head = row{{"  " + spinner(frame) + " 429 rate limited", c.Rose, bold},
			{"  retry " + itoa(a.retry) + "/3 in " + secs(a.retryIn*100), c.TextDim, 0}}
	case runFinished:
		head = row{{"  ✓ Done", c.Emerald, bold}, {"  " + itoa(a.done) + " steps", c.Muted, 0}}
	case runOverCost:
		head = row{{"  ■ Stopped", c.Amber, bold}, {"  maxCost " + money(a.budget) + " reached", c.TextDim, 0}}
	case runStopped:
		head = row{{"  ■ Interrupted", c.Rose, bold}, {"  r restarts", c.Muted, 0}}
	}
	p.segs(0, 0, head)
	x := max(p.w()-34, 30)
	for i, name := range agentLoaders {
		fg, attr := c.Muted, plain
		if i == a.loader {
			fg, attr = p.focus(), bold|underline
		}
		x = p.putA(x, 0, name, fg, attr) + 2
	}

	barW := clamp(p.w()-40, 6, 40)
	costFg := c.Emerald
	if a.cents*10 >= a.budget*8 {
		costFg = c.Amber
	}
	if a.cents >= a.budget {
		costFg = c.Rose
	}
	x = p.put(2, 2, fit("step", 8), c.Muted)
	x = p.put(x, 2, fitR(itoa(a.done), 5), c.Text)
	x = p.put(x, 2, fit(" / "+itoa(len(a.calls)), 10), c.Muted)
	p.bar(x, 2, barW, float64(a.done)/float64(len(a.calls)), c.Cyan, c.Border)
	x = p.put(2, 3, fit("cost", 8), c.Muted)
	x = p.put(x, 3, fitR(money(a.cents), 5), costFg)
	x = p.put(x, 3, fit(" / "+money(a.budget), 10), c.Muted)
	p.bar(x, 3, barW, float64(a.cents)/float64(a.budget), costFg, c.Border)
	x = p.put(2, 4, fit("tokens", 8), c.Muted)
	x = p.put(x, 4, fitR(tokens(a.inTok), 5), c.Text)
	x = p.put(x, 4, " in · ", c.Muted)
	x = p.put(x, 4, tokens(a.outTok), c.Text)
	p.put(x, 4, " out", c.Muted)

	rows := toolView{mode: 1, done: a.done, busy: a.state == runGoing, frame: frame, open: -1, sel: -1}.rows(c, a.calls)
	if a.done == 0 && a.state != runGoing {
		rows = []row{{{"  no tool calls yet", c.Muted, italic}}}
	}
	p.sub(0, 6, p.w(), p.h()-6).tail(rows, 0)
}
