// Package pullreq is the record of the set: one pull request with its
// overview, its checks and its diff as tabs.
package pullreq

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
	tabOverview = iota
	tabChecks
	tabDiff
	tabCount
)

var tabNames = [tabCount]string{"Overview", "Checks", "Diff"}

// check is one CI check. State "" means it did not report.
type check struct {
	name, state, note string
	secs              int
	// due is the tick of a fresh run at which the check reports.
	due int
}

func firstRun() []check {
	return []check{
		{name: "build", state: "passing", secs: 41, due: 10},
		{name: "vet", state: "passing", secs: 22, due: 14},
		{name: "test", state: "failing", secs: 148, note: "TestResizeRace failed 3 of 200 runs", due: 34},
		{name: "lint (optional)", note: "did not report in 10m", due: 22},
	}
}

type view struct {
	pr      sample.PR
	tab     int
	checks  []check
	run     int
	hunk    int
	off     int
	split   bool
	page    int // diff rows on the screen at the last drawing
	confirm bool
	beat    kit.Beat
	toast   kit.Toast
	board   *keys.Board
}

// New returns the record with fresh state.
func New() proto.Component {
	return kit.New(proto.KindRecord, "Pull request",
		"One PR as tabs: read why it is blocked, run the checks again with r, then approve and merge.",
		44, 14, newView())
}

func newView() *view {
	v := &view{pr: sample.PRs()[0], checks: firstRun()}
	v.board = keys.New(v.prompts(), v.diffKeys(), v.tabs(), v.actions())
	return v
}

func (v *view) free() bool { return !v.confirm }

func (v *view) prompts() []keys.Bind {
	return []keys.Bind{
		{Keys: "y", Label: "merge", Desc: "Merge into main", Group: "Prompt", When: func() bool { return v.confirm }, Do: v.merge},
		{Keys: "n/enter/esc", Label: "do not merge", Group: "Prompt", When: func() bool { return v.confirm }, Do: func() { v.confirm = false }},
		{Keys: "esc", Label: "cancel the run", Group: "Prompt", When: func() bool { return v.run > 0 && v.free() }, Do: v.cancel},
	}
}

func (v *view) tabs() []keys.Bind {
	show := func(t int) func() { return func() { v.tab = t } }
	return []keys.Bind{
		{Keys: "tab", Label: "next", Desc: "Next tab", Group: "Tabs", When: v.free, Do: func() { v.tab = (v.tab + 1) % tabCount }},
		{Keys: "backtab", Desc: "Previous tab", Group: "Tabs", Quiet: true, When: v.free, Do: func() { v.tab = (v.tab + tabCount - 1) % tabCount }},
		{Keys: "1", Desc: "Overview", Group: "Tabs", Quiet: true, When: v.free, Do: show(tabOverview)},
		{Keys: "2", Desc: "Checks", Group: "Tabs", Quiet: true, When: v.free, Do: show(tabChecks)},
		{Keys: "3", Desc: "Diff", Group: "Tabs", Quiet: true, When: v.free, Do: show(tabDiff)},
	}
}

func (v *view) actions() []keys.Bind {
	return []keys.Bind{
		{Keys: "a", Label: "approve", Desc: "Approve the PR", Group: "Pull request", When: func() bool { return v.free() && v.pr.State == "review" }, Do: v.approve},
		{Keys: "r", Label: "run checks", Desc: "Run all checks again", Group: "Pull request", When: func() bool { return v.free() && v.run == 0 && v.pr.State != "merged" }, Do: v.rerun},
		{Keys: "m", Label: "merge", Desc: "Merge (asks first)", Group: "Pull request", When: func() bool { return v.free() && len(v.blockers()) == 0 && v.pr.State != "merged" }, Do: func() { v.confirm = true }},
	}
}

func (v *view) diffKeys() []keys.Bind {
	on := func() bool { return v.free() && v.tab == tabDiff }
	return []keys.Bind{
		{Keys: "j/down", Hint: "j/k", Label: "scroll", Desc: "Scroll down", Group: "Diff", When: on, Do: func() { v.scroll(1) }},
		{Keys: "k/up", Desc: "Scroll up", Group: "Diff", Quiet: true, When: on, Do: func() { v.scroll(-1) }},
		{Keys: "n", Hint: "n/N", Label: "hunk", Desc: "Next hunk", Group: "Diff", When: on, Do: func() { v.jump(1) }},
		{Keys: "N", Desc: "Previous hunk", Group: "Diff", Quiet: true, When: on, Do: func() { v.jump(-1) }},
	}
}

func (v *view) Hints() []proto.Hint      { return v.board.Hints() }
func (v *view) Handle(k keymap.Key) bool { return v.board.Handle(k) }

// reported counts the checks that have a result.
func (v *view) reported() int {
	n := 0
	for _, c := range v.checks {
		if c.state == "passing" || c.state == "failing" {
			n++
		}
	}
	return n
}

func (v *view) failing() bool {
	return slices.ContainsFunc(v.checks, func(c check) bool { return c.state == "failing" })
}

// blockers says, in words, what still stands between this PR and a merge.
func (v *view) blockers() []string {
	var out []string
	if v.pr.State == "review" {
		out = append(out, "your review (a)")
	}
	switch {
	case v.run > 0:
		out = append(out, "the running checks")
	case v.failing():
		out = append(out, "a failing check (r)")
	case v.reported() < len(v.checks):
		out = append(out, "a missing check (r)")
	}
	return out
}

func (v *view) approve() {
	v.pr.State = "approved"
	v.toast.OK("approved #" + strconv.Itoa(v.pr.Num))
}

func (v *view) rerun() {
	v.run = 1
	for i := range v.checks {
		v.checks[i].state, v.checks[i].note = "running", ""
	}
}

func (v *view) cancel() {
	v.run, v.checks = 0, firstRun()
	v.toast.Warn("run cancelled; the last results are back")
}

func (v *view) merge() {
	v.confirm = false
	v.pr.State = "merged"
	v.toast.OK("merged #" + strconv.Itoa(v.pr.Num) + " into main")
}

// scroll moves the diff from the row that is really at the top, so a move back
// from the end shows at once. A move that changes nothing keeps the hunk.
func (v *view) scroll(d int) {
	at, last := v.top()
	to := kit.Clamp(at+d, 0, last)
	if to == at {
		return
	}
	v.hunk = 0
	for v.hunk < len(hunks)-1 && to >= hunkRows(v.hunk, v.split) {
		to -= hunkRows(v.hunk, v.split)
		v.hunk++
	}
	v.off = to
}

func (v *view) jump(d int) {
	v.hunk, v.off = kit.Clamp(v.hunk+d, 0, len(hunks)-1), 0
}

func (v *view) Tick(now time.Time) bool {
	changed := v.toast.Tick(now)
	if v.run == 0 || !v.beat.Step(now, 100*time.Millisecond) {
		return changed
	}
	v.run++
	for i := range v.checks {
		if c := &v.checks[i]; c.state == "running" && v.run >= c.due {
			c.state, c.secs = "passing", c.due/2+3
		}
	}
	if v.reported() == len(v.checks) {
		v.run = 0
		v.toast.OK("all " + strconv.Itoa(len(v.checks)) + " checks pass")
	}
	return true
}
