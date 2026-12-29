// Package fleet is the page of the set: a live table of agents with a
// drill-down into one of them.
package fleet

import (
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/keys"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

const (
	sortPane = iota
	sortTokens
	sortAge
	sortCount
)

// change is one scripted event of the fake live data.
type change struct {
	step            int
	id, state, note string
}

var script = []change{
	{4, "p-44", "working", "applying review notes to the v0.3.0 handoff"},
	{9, "p-47", "needs_input", "resize test fails 3 of 200 runs: fix now or skip?"},
	{15, "p-43", "done", "backfilled lane.project on 1,204 rows"},
}

type view struct {
	rows    []sample.Agent
	cur     kit.Cursor
	selID   string
	sort    int
	drilled bool
	frozen  bool
	held    int
	steps   int
	sub     int
	loading int
	confirm bool
	beat    kit.Beat
	toast   kit.Toast
	board   *keys.Board
}

// New returns the page with fresh state.
func New() proto.Component {
	return kit.New(proto.KindPage, "Agent fleet",
		"A live table that keeps your row while it reorders: s sorts by tokens, z freezes, enter drills in.",
		44, 12, newView())
}

func newView() *view {
	v := &view{rows: sample.Agents()}
	v.selID = v.rows[0].ID
	v.board = keys.New(v.prompts(), keys.Move("Move", "move", v.free, v.move), v.actions())
	return v
}

func (v *view) free() bool { return !v.confirm }

// prompts gives esc one meaning at a time: a refresh that runs is cancelled
// first, and meanwhile the other back keys still go back.
func (v *view) prompts() []keys.Bind {
	back := func() { v.drilled = false }
	return []keys.Bind{
		{Keys: "y", Label: "stop it", Desc: "Stop the agent", Group: "Prompt", When: func() bool { return v.confirm }, Do: v.stop},
		{Keys: "n/enter/esc", Label: "keep it running", Group: "Prompt", When: func() bool { return v.confirm }, Do: func() { v.confirm = false }},
		{Keys: "esc", Label: "cancel refresh", Group: "Prompt", When: func() bool { return v.loading > 0 && v.free() }, Do: v.cancel},
		{Keys: "esc/q/h/left", Hint: "esc/q", Label: "back", Desc: "Back to the table", Group: "Prompt", When: func() bool { return v.drilled && v.loading == 0 && v.free() }, Do: back},
		{Keys: "q/h/left", Hint: "q", Label: "back", Desc: "Back to the table while it loads", Group: "Prompt", When: func() bool { return v.drilled && v.loading > 0 && v.free() }, Do: back},
	}
}

func (v *view) actions() []keys.Bind {
	on := func(states ...string) func() bool {
		return func() bool { return v.free() && slices.Contains(states, v.selected().State) }
	}
	return []keys.Bind{
		{Keys: "enter/l/right", Hint: "enter", Label: "open", Desc: "Open the agent", Group: "Agent", When: func() bool { return !v.drilled && v.free() }, Do: func() { v.drilled = true }},
		{Keys: "a", Label: "answer", Desc: "Answer its question", Group: "Agent", When: on("needs_input"), Do: v.answer},
		{Keys: "x", Label: "stop", Desc: "Stop the agent (asks first)", Group: "Agent", When: on("working", "needs_input", "blocked", "idle"), Do: func() { v.confirm = true }},
		{Keys: "s", Label: "sort", Desc: "Sort by pane, tokens or age", Group: "Table", When: v.free, Do: v.resort},
		{Keys: "z", Label: "freeze", Desc: "Freeze live updates", Group: "Table", When: func() bool { return !v.frozen && v.free() }, Do: func() { v.frozen = true }},
		{Keys: "z", Label: "resume", Desc: "Resume live updates", Group: "Table", When: func() bool { return v.frozen && v.free() }, Do: v.resume},
		{Keys: "r", Label: "refresh", Desc: "Load the table again", Group: "Table", When: func() bool { return v.loading == 0 && v.free() }, Do: func() { v.loading = 1 }},
	}
}

func (v *view) Hints() []proto.Hint      { return v.board.Hints() }
func (v *view) Handle(k keymap.Key) bool { return v.board.Handle(k) }

// ordered returns the rows in the chosen sort. Only the user changes the sort;
// a volatile key such as tokens then reorders the rows as they change.
func (v *view) ordered() []sample.Agent {
	out := slices.Clone(v.rows)
	switch v.sort {
	case sortTokens:
		slices.SortStableFunc(out, func(a, b sample.Agent) int { return b.Tokens - a.Tokens })
	case sortAge:
		slices.SortStableFunc(out, func(a, b sample.Agent) int { return a.Mins - b.Mins })
	}
	return out
}

// index finds the selected agent by its id, never by its row.
func (v *view) index(order []sample.Agent) int {
	return max(slices.IndexFunc(order, func(a sample.Agent) bool { return a.ID == v.selID }), 0)
}

func (v *view) selected() sample.Agent {
	order := v.ordered()
	return order[v.index(order)]
}

func (v *view) row(id string) *sample.Agent {
	i := slices.IndexFunc(v.rows, func(a sample.Agent) bool { return a.ID == id })
	return &v.rows[max(i, 0)]
}

func (v *view) move(d int) {
	order := v.ordered()
	v.selID = order[kit.Clamp(v.index(order)+d, 0, len(order)-1)].ID
}

func (v *view) resort() {
	v.sort = (v.sort + 1) % sortCount
	v.toast.OK("sorted by " + [sortCount]string{"pane", "tokens, most first", "age, newest first"}[v.sort])
}

func (v *view) answer() {
	a := v.row(v.selID)
	a.State, a.Note = "working", "continuing with your answer"
	v.toast.OK("answered " + a.Name)
}

func (v *view) stop() {
	a := v.row(v.selID)
	a.State, a.Note = "done", "stopped by you; its work so far is kept"
	v.confirm = false
	v.toast.OK("stopped " + a.Name)
}

func (v *view) cancel() {
	v.loading = 0
	v.toast.Warn("refresh cancelled; the rows you see are kept")
}

func (v *view) resume() {
	v.frozen = false
	for ; v.held > 0; v.held-- {
		v.step()
	}
}

// step is one second of fake live data.
func (v *view) step() {
	v.steps++
	for i := range v.rows {
		a := &v.rows[i]
		if a.State == "working" {
			a.Tokens += 900 + 350*((i*7+v.steps*3)%5)
		}
		if v.steps%60 == 0 && a.State != "done" {
			a.Mins++
		}
	}
	for _, ch := range script {
		if ch.step == v.steps {
			a := v.row(ch.id)
			if a.State != "done" {
				a.State, a.Note = ch.state, ch.note
			}
		}
	}
}

func (v *view) Tick(now time.Time) bool {
	changed := v.toast.Tick(now)
	if !v.beat.Step(now, 100*time.Millisecond) {
		return changed
	}
	v.sub++
	if v.loading > 0 {
		changed = true
		if v.loading++; v.loading > 16 {
			v.loading = 0
			v.toast.OK("refreshed " + strconv.Itoa(len(v.rows)) + " agents")
		}
	}
	if v.sub%10 == 0 {
		changed = true
		if v.frozen {
			v.held++
		} else {
			v.step()
		}
	}
	return changed
}
