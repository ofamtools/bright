// Package board holds the page template of the set: persistent panels.
package board

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

type agent struct {
	name, task, state, note string
	mins                    int
}

type question struct {
	from, text string
	options    []string
	answer     string
}

const (
	panelAgents = iota
	panelQuestions
)

// fleet is persistent panels that fold into numbered tabs, with a stale state.
type fleet struct {
	agents    []agent
	questions []question
	focus     int
	cur       [2]kit.Cursor
	choice    kit.Cursor
	answering bool
	detail    bool // the one-pane fallback is showing the detail
	narrow    bool
	confirm   bool
	stale     bool
	seconds   int
	frame     int
	undo      []func()
	toast     kit.Toast
	clock     kit.Beat
}

// Fleet is the page: agents, the questions they wait on, and one detail pane.
func Fleet() proto.Component {
	var agents []agent
	var questions []question
	for _, a := range sample.Agents() {
		state := a.State
		if state == "needs_input" {
			state = "waiting"
		}
		agents = append(agents, agent{a.Name, a.Task, state, a.Note, a.Mins})
	}
	for _, q := range sample.Questions() {
		questions = append(questions, question{from: q.From, text: q.Text, options: q.Options})
	}
	return kit.New(proto.KindPage, "Fleet board",
		"Answer what the agents wait on; press x to lose the daemon and see the stale state.", 40, 11,
		&fleet{agents: agents, questions: questions})
}

func (f *fleet) rows() int {
	if f.focus == panelAgents {
		return len(f.agents)
	}
	return len(f.questions)
}

func (f *fleet) agent() *agent           { return &f.agents[f.cur[panelAgents].At(len(f.agents))] }
func (f *fleet) question() *question     { return &f.questions[f.cur[panelQuestions].At(len(f.questions))] }
func (f *fleet) stoppable(a *agent) bool { return a.state != "done" && a.state != "stopped" }

func (f *fleet) Hints() []proto.Hint {
	switch {
	case f.confirm:
		return kit.Hints("y", "stop", "n/esc", "keep")
	case f.answering:
		return kit.Hints("j/k", "choose", "enter", "answer", "esc", "cancel")
	case f.stale:
		return kit.Hints("r", "reconnect", "j/k", "move", "1/2", "panel")
	}
	h := kit.Hints("j/k", "move", "1/2", "panel")
	if f.focus == panelQuestions {
		if f.question().answer == "" {
			h = append(h, kit.Hints("enter", "answer")...)
		}
	} else {
		switch a := f.agent(); {
		case a.state == "stopped":
			h = append(h, kit.Hints("s", "resume")...)
		case f.stoppable(a):
			h = append(h, kit.Hints("s", "stop")...)
		}
		if f.narrow && !f.detail {
			h = append(h, kit.Hints("enter", "detail")...)
		}
	}
	if len(f.undo) > 0 {
		h = append(h, kit.Hints("u", "undo")...)
	}
	if f.detail && f.narrow {
		h = append(h, kit.Hints("esc", "back")...)
	}
	return append(h, kit.Hints("x", "drop daemon")...)
}

func (f *fleet) setState(a *agent, state, said string) {
	was := a.state
	a.state = state
	f.undo = append(f.undo, func() { a.state = was })
	f.toast.OK(said)
}

func (f *fleet) Handle(k keymap.Key) bool {
	switch {
	case f.confirm:
		if k.Name == "y" {
			f.setState(f.agent(), "stopped", "stopped "+f.agent().name+" · u undoes")
		}
		f.confirm = false
		return true
	case f.answering:
		q := f.question()
		switch {
		case f.choice.Key(k, len(q.options)):
		case k.Name == "enter":
			q.answer = q.options[f.choice.At(len(q.options))]
			f.undo = append(f.undo, func() { q.answer = "" })
			f.toast.OK("answered " + q.from + " · u undoes")
			f.answering = false
		case k.Name == "esc":
			f.answering = false
		}
		return true
	}
	if f.cur[f.focus].Key(k, f.rows()) {
		return true
	}
	switch k.Name {
	case "1", "2":
		f.focus, f.detail = int(k.Rune-'1'), false
	case "tab", "backtab":
		f.focus, f.detail = 1-f.focus, false
	case "x":
		f.stale, f.seconds = true, 0
	case "r":
		if !f.stale {
			return false
		}
		f.stale = false
		f.toast.OK("reconnected")
	case "u":
		if n := len(f.undo); n > 0 && !f.stale {
			f.undo[n-1]()
			f.undo = f.undo[:n-1]
			f.toast.OK("undone")
		}
	case "s":
		a := f.agent()
		switch {
		case f.focus != panelAgents || f.stale:
			return false
		case a.state == "stopped":
			f.setState(a, "working", "resumed "+a.name)
		case f.stoppable(a):
			f.confirm = true
		}
	case "enter":
		switch {
		case f.focus == panelQuestions && f.question().answer == "" && !f.stale:
			f.answering = true
			f.choice.Set(0)
		case f.focus == panelAgents && f.narrow:
			f.detail = true
		default:
			return false
		}
	case "esc":
		if !f.detail || !f.narrow {
			return false
		}
		f.detail = false
	default:
		return false
	}
	return true
}

func (f *fleet) Tick(now time.Time) bool {
	changed := f.toast.Tick(now)
	if !f.clock.Step(now, 100*time.Millisecond) {
		return changed
	}
	f.frame++
	if f.stale {
		if f.frame%10 == 0 {
			f.seconds++
			return true
		}
		return changed
	}
	return true
}

func (f *fleet) Draw(p kit.Pen) {
	c := p.Pal()
	x := p.Bold(1, 0, "bright / fleet", c.Text)
	switch {
	case f.stale:
		p.Bold(x+2, 0, "STALE "+strconv.Itoa(f.seconds)+"s · daemon gone, showing last known", c.Amber)
	case f.toast.Shown():
		f.toast.Draw(p, x+2, 0, p.W()-x-3)
	}
	body := p.Sub(0, 1, p.W(), p.H()-1)
	f.narrow = body.W() < 60 || body.H() < 16
	switch {
	case f.narrow:
		f.drawNarrow(body)
	case body.W() >= 100:
		left := body.W() * 56 / 100
		f.drawAgents(body.Sub(0, 0, left, body.H()))
		qh := 2*len(f.questions) + 2
		f.drawQuestions(body.Sub(left, 0, body.W()-left, qh))
		f.drawDetail(body.Sub(left, qh, body.W()-left, body.H()-qh))
	default:
		ah := min(len(f.agents)+2, body.H()-8)
		qh := len(f.questions) + 2
		f.drawAgents(body.Sub(0, 0, body.W(), ah))
		f.drawQuestions(body.Sub(0, ah, body.W(), qh))
		f.drawDetail(body.Sub(0, ah+qh, body.W(), body.H()-ah-qh))
	}
}

// drawNarrow keeps one pane: the other panel is a numbered tab.
func (f *fleet) drawNarrow(p kit.Pen) {
	c := p.Pal()
	x := 1
	for i, label := range []string{"1 Agents", "2 Questions"} {
		if i == f.focus {
			x = p.Bold(x, 0, "["+label+"]", p.Focus()) + 2
		} else {
			x = p.Put(x, 0, " "+label+" ", c.TextDim) + 2
		}
	}
	rest := p.Sub(0, 1, p.W(), p.H()-1)
	switch {
	case f.confirm || f.answering || f.detail:
		f.drawDetail(rest)
	case f.focus == panelQuestions:
		f.drawQuestions(rest)
	default:
		f.drawAgents(rest)
	}
}

func (f *fleet) drawAgents(p kit.Pen) {
	c := p.Pal()
	in := p.Panel("1 Agents", strconv.Itoa(f.cur[0].At(len(f.agents))+1)+"/"+strconv.Itoa(len(f.agents)), f.focus == panelAgents)
	from, to := f.cur[panelAgents].Window(len(f.agents), in.H())
	for y, a := range f.agents[from:to] {
		row := in.Sub(0, y, in.W(), 1)
		if from+y == f.cur[panelAgents].At(len(f.agents)) {
			row = in.Select(y, f.focus == panelAgents)
		}
		word, fg := kit.Word(p, a.state)
		text := c.Text
		if f.stale || a.state == "done" {
			text, fg = c.Muted, c.Muted
		}
		spin := " "
		if a.state == "working" && !f.stale {
			spin = kit.Spinner(f.frame)
		}
		row.Put(0, 0, spin, c.Cyan)
		row.Cell(2, 0, 14, a.name, text)
		row.Cell(17, 0, 5, a.task, c.TextDim)
		row.Cell(24, 0, 8, word, fg)
		if row.W() >= 62 {
			row.Cell(34, 0, row.W()-40, a.note, c.TextDim)
		}
		row.Right(row.W()-5, 0, 5, strconv.Itoa(a.mins)+"m", c.TextDim)
	}
}

func (f *fleet) drawQuestions(p kit.Pen) {
	c := p.Pal()
	open := 0
	for _, q := range f.questions {
		if q.answer == "" {
			open++
		}
	}
	in := p.Panel("2 Questions", strconv.Itoa(open)+" open", f.focus == panelQuestions)
	tall := in.H() >= 2*len(f.questions)
	step := 1
	if tall {
		step = 2
	}
	from, to := f.cur[panelQuestions].Window(len(f.questions), in.H()/step)
	for i, q := range f.questions[from:to] {
		y := i * step
		row := in.Sub(0, y, in.W(), 1)
		if from+i == f.cur[panelQuestions].At(len(f.questions)) {
			row = in.Select(y, f.focus == panelQuestions)
		}
		mark, fg := "?", c.Amber
		if q.answer != "" {
			mark, fg = "✓", c.Muted
		}
		row.Put(0, 0, mark, fg)
		row.Cell(2, 0, row.W()-2, q.text, c.Text)
		if tall {
			under := q.from
			if q.answer != "" {
				under += " · " + q.answer
			}
			in.Cell(2, y+1, in.W()-2, under, c.TextDim)
		}
	}
}

func (f *fleet) drawDetail(p kit.Pen) {
	c := p.Pal()
	if f.focus == panelQuestions {
		q := f.question()
		in := p.Panel("Question from "+q.from, "", f.answering)
		in.Cell(0, 0, in.W(), q.text, c.Text)
		switch {
		case f.answering:
			from, to := f.choice.Window(len(q.options), in.H()-1)
			for i, o := range q.options[from:to] {
				row := in.Sub(0, 1+i, in.W(), 1)
				if from+i == f.choice.At(len(q.options)) {
					row = in.Select(1+i, true)
				}
				row.Put(1, 0, o, c.Text)
			}
		case q.answer != "":
			in.Put(0, 2, "✓ "+q.answer, c.Emerald)
		default:
			in.Put(0, 2, "not answered yet", c.TextDim)
		}
		return
	}
	a := f.agent()
	in := p.Panel(a.name, a.task, f.confirm)
	word, fg := kit.Word(p, a.state)
	x := in.Put(0, 0, word, fg)
	in.Cell(x+1, 0, in.W()-x-1, "for "+strconv.Itoa(a.mins)+" minutes", c.TextDim)
	in.Cell(0, 1, in.W(), a.note, c.Text)
	if f.confirm {
		y := min(3, in.H()-1)
		x = in.Bold(0, y, "Stop "+a.name+"? ", c.Amber)
		in.Put(x, y, "[y/N]", c.Text)
	}
}
