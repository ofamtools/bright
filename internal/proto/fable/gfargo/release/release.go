// Package release is the feedback of the set: a pipeline run with progress
// per stage, an output that follows, and states for failure and a lost link.
package release

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/keys"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

const (
	keep     = 40 // output lines kept; older ones are dropped and counted
	failAt   = 5  // the stage that fails once: open PR
	retryGap = 30 // tenths of a second between tries to reconnect
	// testsPerTenth is how fast the fake test stage counts.
	testsPerTenth = 7
)

// stage is one step of the run. total > 0 means its progress can be counted.
type stage struct {
	name, state string
	secs        int
	done, total int
	tenths      int
}

// message is one entry of the message log. Every status message goes there.
type message struct {
	at         int
	mark, text string
}

type view struct {
	stages   []stage
	clock    int
	out      []string
	dropped  int
	follow   bool
	top      int
	page     int
	unseen   int
	failed   bool
	failedBy string
	shown    bool
	cut      bool
	stale    int
	msgs     []message
	inLog    bool
	spin     int
	beat     kit.Beat
	toast    kit.Toast
	board    *keys.Board
}

// New returns the feedback with fresh state.
func New() proto.Component {
	return kit.New(proto.KindFeedback, "Release run",
		"Watch a run: k holds the output still, x cuts the link, and the failure stays until you answer it.",
		44, 12, newView())
}

func newView() *view {
	v := &view{}
	v.restart()
	v.board = keys.New(v.prompts(), keys.Move("Output", "scroll", func() bool { return !v.inLog }, v.scroll), v.outputKeys())
	return v
}

func (v *view) restart() {
	run := sample.Pipelines()[0]
	v.stages = nil
	for _, s := range run.Stages {
		v.stages = append(v.stages, stage{name: s.Name, state: s.State, secs: s.Secs})
	}
	v.stages[3].total, v.stages[3].done = 1180, 412
	v.stages[6].total = 6
	v.clock, v.out, v.dropped, v.follow, v.unseen = 0, nil, 0, true, 0
	for _, s := range v.stages {
		v.clock += 10 * s.secs
	}
	v.msgs = nil
	v.failed, v.failedBy, v.shown, v.cut, v.stale = false, "", false, false, 0
	v.say("", "run started by tag v0.4.0-rc1")
}

// at is the stage that runs or failed; len(stages) when the run is done.
func (v *view) at() int {
	for i, s := range v.stages {
		if s.state != "done" {
			return i
		}
	}
	return len(v.stages)
}

func (v *view) finished() bool { return v.at() == len(v.stages) }
func (v *view) running() bool  { return !v.finished() && !v.failed && !v.cut }

// prompts are the keys that answer the state of the run. They lead the hint bar.
func (v *view) prompts() []keys.Bind {
	return []keys.Bind{
		{Keys: "esc", Label: "dismiss", Desc: "Dismiss the error (it stays in messages)", Group: "Run", When: func() bool { return v.shown }, Do: func() { v.shown = false }},
		{Keys: "esc/m", Hint: "esc", Label: "back to output", Group: "Messages", When: func() bool { return v.inLog && !v.shown }, Do: func() { v.inLog = false }},
		{Keys: "r", Label: "retry", Desc: "Retry the failed stage", Group: "Run", When: func() bool { return v.failed }, Do: v.retry},
		{Keys: "r", Label: "retry now", Desc: "Try to reconnect now", Group: "Run", When: func() bool { return v.cut }, Do: v.reconnect},
		{Keys: "r", Label: "run again", Desc: "Start the run again", Group: "Run", When: v.finished, Do: v.restart},
	}
}

func (v *view) outputKeys() []keys.Bind {
	return []keys.Bind{
		{Keys: "F", Label: "follow", Desc: "Follow the output again", Group: "Output", When: func() bool { return !v.follow && !v.inLog }, Do: func() { v.follow, v.unseen = true, 0 }},
		{Keys: "m", Label: "messages", Desc: "Show the message log", Group: "Messages", When: func() bool { return !v.inLog }, Do: func() { v.inLog = true }},
		{Keys: "x", Label: "cut link", Desc: "Cut the link to the daemon, to see the stale state", Group: "Run", When: v.running, Do: func() { v.cut, v.stale = true, 0 }},
	}
}

func (v *view) Hints() []proto.Hint      { return v.board.Hints() }
func (v *view) Handle(k keymap.Key) bool { return v.board.Handle(k) }

// scroll moves the output. Any move up stops following and holds the view
// still; reaching the end again follows.
func (v *view) scroll(d int) {
	last := max(len(v.out)-v.page, 0)
	if v.follow {
		v.top = last
	}
	// The pane may have grown since: start from the line that is really on top.
	v.top = kit.Clamp(min(v.top, last)+d, 0, last)
	v.follow = v.top == last && d > 0 || v.follow && d > 0
	if v.follow {
		v.unseen = 0
	}
}

// print adds a line to the output. The buffer is a ring: the oldest line goes.
func (v *view) print(line string) {
	v.out = append(v.out, clockText(v.clock)+"  "+line)
	if !v.follow {
		v.unseen++
	}
	if len(v.out) > keep {
		v.out = v.out[1:]
		v.dropped++
		v.top = max(v.top-1, 0)
	}
}

// say records a status message in the log and prints it.
func (v *view) say(mark, text string) {
	v.msgs = append(v.msgs, message{v.clock, mark, text})
	if mark != "" {
		text = mark + " " + text
	}
	v.print(text)
}

func clockText(tenths int) string {
	s := strconv.Itoa(tenths / 10 % 60)
	if len(s) < 2 {
		s = "0" + s
	}
	return strconv.Itoa(tenths/600) + ":" + s
}

func (v *view) retry() {
	v.failed, v.shown, v.failedBy = false, false, ""
	v.stages[v.at()].state, v.stages[v.at()].tenths = "running", 0
	v.say("", "retry: rebased lane/release-0.4 onto main")
}

func (v *view) reconnect() {
	v.cut = false
	v.say("✓", "reconnected after "+sheet.Dur(v.stale/10))
	v.toast.OK("reconnected; the run went on meanwhile")
	// The daemon did not stop: catch up on what was missed.
	for range v.stale {
		if v.running() {
			v.clock++
			v.advance()
		}
	}
}

var packages = []string{"vt", "mux", "daemon", "store", "pipeline", "signals", "render", "keymap", "catalog", "archtest"}

// advance is a tenth of a second of the fake run.
func (v *view) advance() {
	i := v.at()
	s := &v.stages[i]
	s.state = "running"
	s.tenths++
	if s.tenths%10 == 0 {
		s.secs++
	}
	done := false
	switch {
	case s.name == "test":
		s.done = min(s.done+testsPerTenth, s.total)
		if s.tenths%8 == 0 {
			n := s.tenths / 8
			v.print("ok    bright/internal/" + packages[n%len(packages)] + "  0." + strconv.Itoa(3+n*7%6) + "s")
		}
		done = s.done == s.total
	case s.total > 0:
		if s.tenths%6 == 0 {
			s.done++
			v.print("check " + strconv.Itoa(s.done) + " of " + strconv.Itoa(s.total) + ": pass")
		}
		done = s.done == s.total
	case i == failAt && s.tenths == 12 && v.failedBy == "" && !v.wasRetried():
		s.state, v.failed, v.shown = "failed", true, true
		v.failedBy = "lane is 2 commits behind main"
		v.say("✗", s.name+": "+v.failedBy)
		return
	default:
		if s.tenths == 8 {
			v.print(s.name + ": working")
		}
		done = s.tenths >= 24
	}
	if done {
		s.state = "done"
		v.print(s.name + ": done in " + sheet.Dur(s.secs))
		if v.finished() {
			took := "released v0.4.0-rc1 in " + sheet.Dur(v.clock/10)
			v.say("✓", took)
			v.toast.OK(took)
		}
	}
}

// wasRetried reports whether the failing stage already failed in this run.
func (v *view) wasRetried() bool {
	for _, m := range v.msgs {
		if m.mark == "✗" {
			return true
		}
	}
	return false
}

func (v *view) Tick(now time.Time) bool {
	changed := v.toast.Tick(now)
	if !v.beat.Step(now, 100*time.Millisecond) || v.finished() || (v.failed && !v.cut) {
		return changed
	}
	v.spin++
	if v.cut {
		// The data stands still; only its age and the tries count on.
		if v.stale++; v.stale >= 3*retryGap {
			v.reconnect()
		}
		return true
	}
	v.clock++
	v.advance()
	return true
}
