// Package transcript reads the conversations that agent tools save on disk: what the
// person asked, and what the agent answered. It only reads.
package transcript

import (
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
)

// maxSaid bounds how many texts from before the final one are kept.
const maxSaid = 200

// Exchange is one prompt of the person and what the agent wrote for it.
type Exchange struct {
	id, prompt string
	at, end    time.Time
	finals     []string // the text of each time the agent came to an end
	said       []string // what it wrote on the way
	last       string   // the newest text, in finals when final
	final      bool
	done       bool
	stopped    bool   // the person interrupted it
	local      bool   // a command that the tool did itself, such as /copy
	with       string // the exchange that was at work when this prompt was sent
}

func (x *Exchange) ID() string      { return x.id }
func (x *Exchange) Prompt() string  { return x.prompt }
func (x *Exchange) At() time.Time   { return x.at }
func (x *Exchange) End() time.Time  { return x.end }
func (x *Exchange) Done() bool      { return x.done }
func (x *Exchange) Stopped() bool   { return x.stopped }
func (x *Exchange) Local() bool     { return x.local }
func (x *Exchange) With() string    { return x.with }
func (x *Exchange) clone() Exchange { return *x }

// Said are the texts the agent wrote before its final one.
func (x *Exchange) Said() []string { return slices.Clone(x.said) }

// Answer is the agent's final text. An agent that went on after background work has come
// to an end more than once; its texts are joined as the hooks join them.
func (x *Exchange) Answer() string {
	answer := ""
	for _, text := range x.finals {
		answer = domain.JoinAnswers(answer, text)
	}
	return answer
}

// say adds a text. more means that it belongs to the same message as the last one.
func (x *Exchange) say(text string, more, final bool, at time.Time) {
	switch {
	case more && x.last != "":
		x.last += "\n\n" + text
		if x.final {
			x.finals[len(x.finals)-1] = x.last
		}
	default:
		if x.last != "" && !x.final && len(x.said) < maxSaid {
			x.said = append(x.said, x.last)
		}
		x.last, x.final, x.done = text, false, false
	}
	if final {
		x.finish(at)
	}
}

// finish closes the exchange. Its last text is the final one, whatever the tool called it.
func (x *Exchange) finish(at time.Time) {
	if x.last != "" && !x.final {
		x.finals, x.final = append(x.finals, x.last), true
	}
	x.done = true
	x.local = x.local || (x.last == "" && strings.HasPrefix(x.prompt, "/"))
	if !at.IsZero() {
		x.end = at
	}
}

func (x *Exchange) interrupt(at time.Time) {
	x.finish(at)
	x.stopped = true
}

// goOn marks an exchange that has more to say than the one it was answered with. The answer to
// both stays with that one.
func (x *Exchange) goOn() {
	if x.with != "" {
		x.with, x.finals, x.last, x.final = "", nil, "", false
	}
}

// conversation puts the lines of a tool together to exchanges.
type conversation struct {
	list    []*Exchange
	message string // the ID of the last message of the agent
	heard   []*Exchange
	turn    string // the ID that Codex gives to a run
	stamp   time.Time
}

// keepExchanges bounds what a long conversation takes in memory.
const keepExchanges = 400

func (c *conversation) exchanges() []Exchange {
	out := make([]Exchange, len(c.list))
	for i, x := range c.list {
		out[i] = x.clone()
	}
	return out
}

func (c *conversation) open() []*Exchange {
	var out []*Exchange
	for _, x := range c.list {
		if !x.Done() {
			out = append(out, x)
		}
	}
	return out
}

func (c *conversation) newest() *Exchange {
	for _, x := range slices.Backward(c.list) {
		if !x.Local() {
			return x
		}
	}
	return nil
}

// ask starts an exchange. While another one is at work, the agent answers both at once.
func (c *conversation) ask(id, prompt string, at time.Time) {
	if prompt = strings.TrimSpace(prompt); prompt == "" {
		return
	}
	with := ""
	if at.IsZero() {
		at = c.stamp
	}
	for _, x := range c.open() {
		if with = x.With(); with == "" {
			with = x.ID()
		}
		break
	}
	c.list = append(c.list, &Exchange{id: id, prompt: prompt, at: at, with: with})
	if len(c.list) > keepExchanges {
		c.list = slices.Delete(c.list, 0, len(c.list)-keepExchanges)
	}
	c.message, c.heard = "", nil
}

// say adds a text of the agent to the exchanges at work. With none at work, the agent woke
// up by itself and goes on with the last one.
func (c *conversation) say(message, text string, final bool) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	more := message != "" && message == c.message && len(c.heard) > 0
	if !more {
		c.heard = c.open()
		if last := c.newest(); len(c.heard) == 0 && last != nil {
			last.goOn()
			c.heard = []*Exchange{last}
		}
	}
	c.message = message
	for _, x := range c.heard {
		x.say(text, more, final, c.stamp)
	}
}

func (c *conversation) finish() {
	for _, x := range c.open() {
		x.finish(c.stamp)
	}
}

func (c *conversation) interrupt() {
	for _, x := range c.open() {
		x.interrupt(c.stamp)
	}
}

// ranLocally says that the tool did the last command itself.
func (c *conversation) ranLocally() {
	if n := len(c.list); n > 0 && strings.HasPrefix(c.list[n-1].Prompt(), "/") {
		c.list[n-1].finish(c.stamp)
	}
}

func (c *conversation) now(at time.Time) {
	if !at.IsZero() {
		c.stamp = at
	}
}

// run notes the ID that the tool gives to what it does now.
func (c *conversation) run(id string) { c.turn = id }

func (c *conversation) running() string { return c.turn }

func (c *conversation) count() int { return len(c.list) }
