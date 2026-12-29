// Package live holds the feedback template of the set: work in progress.
package live

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

type stage struct {
	name  string
	lines []string // one per step; the stage is done after the last
}

const (
	runIdle = iota
	runActive
	runFailed
	runCancelled
	runDone
)

const (
	failStage, failStep = 2, 3
	stepTenths          = 4
)

// release is a long operation: initial, running, failed, cancelled and done,
// with a log that stops following as soon as it is scrolled.
type release struct {
	stages []stage
	state  int
	stage  int
	step   int
	tenths int
	broke  bool // the one failure has happened
	log    []string
	back   int // lines above the tail; 0 follows
	unseen int
	full   bool // the log has the whole screen
	ascii  bool
	view   int // log lines that the last drawing had room for
	clock  kit.Beat
}

// above is how far the log can be scrolled back.
func (r *release) above() int { return max(len(r.log)-r.view, 0) }

// Release is the feedback view.
func Release() proto.Component {
	return kit.New(proto.KindFeedback, "Release run",
		"Start it with enter, watch test fail once, retry, and scroll the log while it grows.", 40, 12,
		&release{stages: []stage{
			{"merge", []string{"fetch origin", "merge lane/daemon-mux", "merge lane/worktree-gc"}},
			{"vet", []string{"gofmt -l: clean", "go vet ./...", "vet: ok"}},
			{"test", []string{"ok internal/vt 8.4s", "ok internal/mux 12.0s", "ok internal/store 19.7s", "ok internal/daemon 41.2s", "ok internal/app 63.1s", "ok internal/archtest 39.8s"}},
			{"build", []string{"go build ./cmd/bright", "sign bright", "check signature"}},
			{"install", []string{"push main and v0.4.0", "replace ~/bin/bright", "daemon upgrade"}},
		}})
}

func (r *release) Hints() []proto.Hint {
	var h []proto.Hint
	switch r.state {
	case runIdle:
		h = kit.Hints("enter", "start")
	case runActive:
		h = kit.Hints("esc", "cancel")
	case runFailed:
		h = kit.Hints("r", "retry test")
	case runCancelled:
		h = kit.Hints("r", "resume")
	case runDone:
		h = kit.Hints("enter", "run again")
	}
	if r.above() > 0 {
		h = append(h, kit.Hints("j/k", "scroll log")...)
		if r.back > 0 {
			h = append(h, kit.Hints("G", "follow")...)
		}
	}
	switch {
	case r.full && r.state != runActive:
		h = append(h, kit.Hints("l", "stages", "esc", "back")...)
	case r.full:
		h = append(h, kit.Hints("l", "stages")...)
	case len(r.log) > 0:
		h = append(h, kit.Hints("l", "full log")...)
	}
	return append(h, kit.Hints("A", "ascii")...)
}

func (r *release) say(line string) {
	r.log = append(r.log, line)
	if r.back > 0 {
		r.back++ // hold the viewport still while paused
		r.unseen++
	}
}

func (r *release) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		switch {
		case r.state == runActive:
			r.state = runCancelled
			r.say("! cancelled during " + r.stages[r.stage].name)
		case r.full:
			r.full = false
		default:
			return false
		}
	case "enter":
		if r.state != runIdle && r.state != runDone {
			return false
		}
		r.state, r.stage, r.step, r.tenths, r.broke = runActive, 0, 0, 0, false
		r.log, r.back, r.unseen = nil, 0, 0
		r.say("release v0.4.0 started")
	case "r":
		if r.state != runFailed && r.state != runCancelled {
			return false
		}
		r.state, r.step = runActive, 0
		r.say("retry from " + r.stages[r.stage].name)
	case "k", "up":
		r.back = min(r.back+1, r.above())
	case "j", "down":
		r.back = max(r.back-1, 0)
	case "G", "end":
		r.back = 0
	case "l":
		if len(r.log) == 0 {
			return false
		}
		r.full = !r.full
	case "A":
		r.ascii = !r.ascii
	default:
		return false
	}
	if r.back == 0 {
		r.unseen = 0
	}
	return true
}

func (r *release) Tick(now time.Time) bool {
	if r.state != runActive || !r.clock.Step(now, 100*time.Millisecond) {
		return false
	}
	r.tenths++
	if r.tenths%stepTenths != 0 {
		return true
	}
	s := r.stages[r.stage]
	if r.stage == failStage && r.step == failStep && !r.broke {
		r.broke, r.state = true, runFailed
		r.say("FAIL internal/daemon: TestResize: snapshot differs")
		return true
	}
	r.say(s.lines[r.step])
	if r.step++; r.step == len(s.lines) {
		r.stage, r.step = r.stage+1, 0
		if r.stage == len(r.stages) {
			r.state = runDone
			r.say("released v0.4.0")
		}
	}
	return true
}

// done is the finished share of all steps.
func (r *release) done() (int, int) {
	done, all := r.step, 0
	for i, s := range r.stages {
		all += len(s.lines)
		if i < r.stage {
			done += len(s.lines)
		}
	}
	return done, all
}

func (r *release) Draw(p kit.Pen) {
	c := p.Pal()
	p.Bold(0, 0, "▸", p.Focus())
	p.Bold(2, 0, "Release v0.4.0", c.Text)
	took := strconv.Itoa(r.tenths/10) + "s"
	head, fg := "not started · enter starts it", c.TextDim
	switch r.state {
	case runActive:
		head, fg = "running "+took, c.Cyan
	case runFailed:
		head, fg = "✗ test failed · r retries it", c.Rose
	case runCancelled:
		head, fg = "! cancelled · done stages stay", c.Amber
	case runDone:
		head, fg = "✓ released in "+took, c.Emerald
	}
	p.Cell(18, 0, p.W()-19, head, fg)
	top := 2
	if !r.full {
		r.drawStages(p.Sub(1, 2, p.W()-2, len(r.stages)))
		done, all := r.done()
		w := min(p.W()-12, 48)
		n := done * w / all
		on, off := "█", "░"
		if r.ascii {
			on, off = "#", "-"
		}
		y := 3 + len(r.stages)
		p.Put(1, y, strings.Repeat(on, n), c.Accent)
		p.Put(1+n, y, strings.Repeat(off, w-n), c.Border)
		p.Right(w+2, y, 5, strconv.Itoa(done*100/all)+"%", c.TextDim)
		top = y + 2
	}
	r.drawLog(p.Sub(0, top, p.W(), p.H()-top))
}

func (r *release) drawStages(p kit.Pen) {
	c := p.Pal()
	done, failed, waiting := "✓", "✗", "⋅"
	if r.ascii {
		done, failed, waiting = "+", "x", "."
	}
	for i, s := range r.stages {
		state, fg, mark, n := "waiting", c.Muted, waiting, 0
		switch {
		case r.state != runIdle && i < r.stage:
			state, fg, mark, n = "done", c.TextDim, done, len(s.lines)
		case r.state == runIdle || i > r.stage:
		case r.state == runFailed:
			state, fg, mark, n = "FAIL", c.Rose, failed, r.step
		case r.state == runCancelled:
			state, fg, mark, n = "stopped", c.Amber, "!", r.step
		default:
			state, fg, mark, n = "running", c.Cyan, kit.Spinner(r.tenths), r.step
			if r.ascii {
				mark = string(`|/-\`[r.tenths%4])
			}
		}
		p.Put(0, i, mark, fg)
		p.Cell(2, i, 10, s.name, c.Text)
		p.Cell(13, i, 9, state, fg)
		p.Right(23, i, 5, strconv.Itoa(n)+"/"+strconv.Itoa(len(s.lines)), c.TextDim)
	}
}

func (r *release) drawLog(p kit.Pen) {
	c := p.Pal()
	body := p.Sub(1, 1, p.W()-2, p.H()-1)
	r.view = body.H()
	r.back = min(r.back, r.above()) // a taller view has less to scroll
	p.Rule(0)
	if r.back == 0 {
		p.Put(1, 0, " Log · following ", c.TextDim)
	} else {
		p.Bold(1, 0, " Log · PAUSED · "+strconv.Itoa(r.unseen)+" new · G follows ", c.Amber)
	}
	if len(r.log) == 0 {
		body.Put(0, 0, "Nothing yet. The run writes here.", c.TextDim)
		return
	}
	end := len(r.log) - r.back
	for y, l := range r.log[max(end-body.H(), 0):end] {
		fg := c.Text
		if strings.HasPrefix(l, "FAIL") {
			fg = c.Rose
		}
		body.Put(0, y, l, fg)
	}
}
