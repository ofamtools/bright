// Package overview is the page of the Pageton set: a dashboard whose stat cards
// pick the slice of agents shown below them, over live pipelines.
package overview

import (
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

// group is one stat card: a name and the agent states it counts.
type group struct {
	name   string
	states []string
}

var groups = []group{
	{"Working", []string{"working"}},
	{"Needs input", []string{"needs_input"}},
	{"Blocked", []string{"blocked"}},
	{"Failed", []string{"failed"}},
	{"Resting", []string{"idle", "done"}},
}

type view struct {
	agents  []sample.Agent
	pipes   []sample.Pipeline
	card    int
	row     kit.Cursor
	details bool
	loading int // ticks of skeleton left
	age     int // seconds since the last sync
	spin    int
	fast    kit.Beat
	slow    kit.Beat
	toast   kit.Toast
	help    ui.Help
}

// New returns the page component.
func New() proto.Component {
	v := &view{agents: sample.Agents(), pipes: sample.Pipelines(), age: 4}
	return kit.New(proto.KindPage, "Overview", "A dashboard: h/l picks a stat card, the table below follows; r reloads through a skeleton.", 45, 13, v)
}

func (v *view) slice() []sample.Agent {
	var out []sample.Agent
	for _, a := range v.agents {
		if slices.Contains(groups[v.card].states, a.State) {
			out = append(out, a)
		}
	}
	return out
}

func (v *view) count(g group) int {
	n := 0
	for _, a := range v.agents {
		if slices.Contains(g.states, a.State) {
			n++
		}
	}
	return n
}

func (v *view) Hints() []proto.Hint {
	switch {
	case v.help.Open():
		return v.help.Hints()
	case v.loading > 0:
		return kit.Hints("h/l", "group", "?", "keys")
	case v.details:
		return kit.Hints("esc", "close details", "j/k", "agent", "h/l", "group", "?", "keys")
	}
	hs := kit.Hints("h/l", "group")
	if len(v.slice()) > 0 {
		hs = append(hs, kit.Hints("j/k", "agent", "enter", "details")...)
	}
	return append(hs, kit.Hints("r", "reload", "?", "keys")...)
}

func (v *view) keys() []ui.Group {
	return []ui.Group{
		{Name: "Overview", Keys: kit.Hints("h/l  left/right", "pick a stat card", "j/k  up/down", "move in the table",
			"enter", "show or hide details of the agent", "r", "reload agents and pipelines")},
		{Name: "Everywhere", Keys: kit.Hints("?", "this list", "esc", "close, then go back")},
	}
}

func (v *view) Handle(k keymap.Key) bool {
	if v.help.Key(k) {
		return true
	}
	switch k.Name {
	case "left", "h", "backtab":
		v.pick(v.card - 1)
	case "right", "l", "tab":
		v.pick(v.card + 1)
	case "enter":
		v.details = !v.details && len(v.slice()) > 0 && v.loading == 0
	case "esc":
		if !v.details {
			return false
		}
		v.details = false
	case "r":
		if v.loading == 0 {
			v.loading, v.details = 12, false
			v.toast.Clear()
		}
	default:
		return v.loading == 0 && v.row.Key(k, len(v.slice()))
	}
	return true
}

func (v *view) pick(i int) {
	v.card = (i + len(groups)) % len(groups)
	v.row.Set(0)
	v.details = false
}

// advance moves the fake world one step, so that a reload shows something new.
func (v *view) advance() {
	for i := range v.pipes {
		p := &v.pipes[i]
		at := slices.IndexFunc(p.Stages, func(s sample.Stage) bool { return s.State == "running" })
		if at < 0 {
			continue
		}
		p.Stages[at].State = "done"
		if at+1 < len(p.Stages) {
			p.Stages[at+1].State = "running"
		} else {
			p.State = "done"
		}
		return
	}
}

func (v *view) Tick(now time.Time) bool {
	redraw := v.toast.Tick(now)
	if v.loading > 0 && v.fast.Step(now, 100*time.Millisecond) {
		v.spin++
		if v.loading--; v.loading == 0 {
			v.advance()
			v.age = 0
			v.toast.OK("Reloaded " + ui.Plural(len(v.agents), "agent") + ", " + ui.Plural(len(v.pipes), "pipeline"))
		}
		redraw = true
	}
	if v.slow.Step(now, time.Second) {
		v.age++
		for i := range v.pipes {
			for j := range v.pipes[i].Stages {
				if v.pipes[i].Stages[j].State == "running" {
					v.pipes[i].Stages[j].Secs++
				}
			}
		}
		redraw = true
	}
	return redraw
}

func (v *view) status() ui.Status {
	if v.loading > 0 {
		return ui.Status{Tone: ui.Busy, State: "Reloading", Context: "agents and pipelines", Spin: v.spin}
	}
	g := groups[v.card]
	return ui.Status{State: "Connected", Context: strconv.Itoa(v.count(g)) + " " + lower(g.name) + " of " +
		ui.Plural(len(v.agents), "agent") + " · synced " + ui.Clock(v.age) + " ago"}
}

func lower(s string) string { return string(s[0]|0x20) + s[1:] }
