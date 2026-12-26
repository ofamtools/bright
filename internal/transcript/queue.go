package transcript

import (
	"slices"
	"strings"
	"time"
)

// maxQueued bounds how many messages that wait in line are kept.
const maxQueued = 200

// queued is a message that the person sent while the agent worked. It waits in line until the
// agent takes it in during that work, or begins with it afterwards.
type queued struct {
	prompt string
	at     time.Time
	out    bool // it left the line: the agent is about to take it in, or the person took it back
}

func (q *queued) says(prompt string) bool {
	return strings.Join(strings.Fields(q.prompt), " ") == strings.Join(strings.Fields(prompt), " ")
}

func (q *queued) sent() time.Time { return q.at }
func (q *queued) left() bool      { return q.out }
func (q *queued) leave()          { q.out = true }

func (q *queued) exchange() Exchange {
	return Exchange{prompt: q.prompt, at: q.at, sent: q.at, stopped: q.out}
}

// waitingLine holds the messages of a conversation that the agent has not begun with.
type waitingLine struct{ list []*queued }

func (w *waitingLine) add(prompt string, at time.Time) {
	if prompt == "" {
		return
	}
	w.list = append(w.list, &queued{prompt: prompt, at: at})
	if len(w.list) > maxQueued {
		w.list = slices.Delete(w.list, 0, len(w.list)-maxQueued)
	}
}

// find is the oldest message with these words that is still in line, else the newest that left it.
func (w *waitingLine) find(prompt string) int {
	place := -1
	for i, q := range w.list {
		if !q.says(prompt) {
			continue
		}
		if place = i; !q.left() {
			break
		}
	}
	return place
}

// leave notes that a message left the line.
func (w *waitingLine) leave(prompt string) {
	if i := w.find(prompt); i >= 0 {
		w.list[i].leave()
	}
}

func (w *waitingLine) leaveAll() {
	for _, q := range w.list {
		q.leave()
	}
}

// begin takes out a message that the agent begins with, and says when it was sent: at, when it
// never waited. The line is in order, so what was sent before it will not come any more, such as
// after a restart of the tool. If it does come, begin finds it all the same.
func (w *waitingLine) begin(prompt string, at time.Time) time.Time {
	if i := w.find(prompt); i >= 0 {
		at = w.list[i].sent()
		w.list = slices.Delete(w.list, i, i+1)
	}
	for _, q := range w.list {
		if q.sent().Before(at) {
			q.leave()
		}
	}
	return at
}

func (w *waitingLine) exchanges() []Exchange {
	out := make([]Exchange, len(w.list))
	for i, q := range w.list {
		out[i] = q.exchange()
	}
	return out
}
