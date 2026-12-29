// Package laneboard is sonnet's hyperskills page: a live two-panel lane board
// whose selection follows the lane, not the row, when a refresh reorders it.
package laneboard

import (
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

const (
	refreshEvery = 5
	wideFrom     = 70
)

type lane struct {
	agent sample.Agent
	rate  int // tokens per minute; -1 when the lane sent no sample
	quiet int // seconds since its last report
	moved int // rows gained (+) or lost (-) in the last refresh
	log   []string
}

type board struct {
	lanes   []lane
	sel     string // lane id, so a reorder cannot change what is selected
	detail  bool
	scroll  map[string]int
	age     int
	rounds  int
	movedN  int
	paused  bool
	beat    kit.Beat
	sources []string
}

// New returns the lane board.
func New() proto.Component {
	b := &board{scroll: map[string]int{}, sources: []string{
		"ran go vet: ok", "pushed a commit", "asked for review", "read 14 files", "tests: 212 passed", "waiting on the queue",
	}}
	b.load(sample.Agents())
	return kit.New(proto.KindPage, "Lane board", "Press r: the rows reorder, and you stay on your lane.", 44, 12, b)
}

// load starts the board on the third lane, so a refresh has rows to move past it.
func (b *board) load(agents []sample.Agent) {
	for i, a := range agents {
		l := lane{agent: a, rate: a.Tokens / max(a.Mins, 1), quiet: 4 + i*11}
		switch a.State {
		case "idle", "done", "blocked":
			l.rate = 0
		case "needs_input":
			l.rate = -1
		}
		l.log = []string{a.Note, "claimed " + a.Task, "read AGENTS.md", "worktree made for " + a.Name,
			"first build: ok", "handoff read", "pane opened"}
		b.lanes = append(b.lanes, l)
	}
	b.sel = b.lanes[2].agent.ID
}

func (b *board) index() int {
	return max(slices.IndexFunc(b.lanes, func(l lane) bool { return l.agent.ID == b.sel }), 0)
}

func (b *board) refresh() {
	b.rounds++
	b.age = 0
	before := map[string]int{}
	for i, l := range b.lanes {
		before[l.agent.ID] = i
	}
	// One lane reports, chosen by the round, and rises to the top.
	i := (b.rounds*5 + 2) % len(b.lanes)
	l := b.lanes[i]
	note := b.sources[b.rounds%len(b.sources)]
	l.quiet, l.log = 0, append([]string{note}, l.log...)
	l.agent.Note = note
	if l.rate >= 0 {
		l.rate = l.rate*9/10 + 400 + b.rounds*37%900
	}
	b.lanes[i] = l
	slices.SortStableFunc(b.lanes, func(x, y lane) int { return x.quiet - y.quiet })
	b.movedN = 0
	for n := range b.lanes {
		d := before[b.lanes[n].agent.ID] - n
		b.lanes[n].moved = d
		if d != 0 {
			b.movedN++
		}
	}
}

func (b *board) Tick(now time.Time) bool {
	if !b.beat.Step(now, time.Second) {
		return false
	}
	b.age++
	for i := range b.lanes {
		b.lanes[i].quiet++
	}
	if !b.paused && b.age >= refreshEvery {
		b.refresh()
	}
	return true
}

func (b *board) Hints() []proto.Hint {
	move, pause := "move", "pause"
	if b.detail {
		move = "scroll log"
	}
	if b.paused {
		pause = "resume"
	}
	other := "details"
	if b.detail {
		other = "lanes"
	}
	return kit.Hints("j/k", move, "tab", other, "r", "refresh now", "p", pause)
}

func (b *board) Handle(k keymap.Key) bool {
	step := 0
	switch k.Name {
	case "j", "down":
		step = 1
	case "k", "up":
		step = -1
	case "tab", "backtab":
		b.detail = !b.detail
	case "r":
		b.refresh()
	case "p":
		b.paused = !b.paused
	default:
		return false
	}
	switch {
	case step == 0:
	case b.detail:
		n := len(b.lanes[b.index()].log)
		b.scroll[b.sel] = kit.Clamp(b.scroll[b.sel]+step, 0, n-1)
	default:
		b.sel = b.lanes[kit.Clamp(b.index()+step, 0, len(b.lanes)-1)].agent.ID
	}
	return true
}

func rateText(r int) string {
	switch {
	case r < 0:
		return "—"
	case r >= 1000:
		return strconv.Itoa(r/1000) + "." + strconv.Itoa(r%1000/100) + "k"
	}
	return strconv.Itoa(r)
}

func ageText(secs int) string {
	if secs >= 60 {
		return strconv.Itoa(secs/60) + "m"
	}
	return strconv.Itoa(secs) + "s"
}
