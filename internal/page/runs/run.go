package runs

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
)

type state string

const (
	failed  state = "failed"
	lost    state = "lost"   // it says that it runs, but nothing has come from it for long
	asking  state = "asking" // it waits for the owner's word
	stuck   state = "stuck"  // its agent asks something, or went silent
	paused  state = "paused" // the owner paused it
	working state = "working"
	queued  state = "queued"
	done    state = "done"
	stopped state = "stopped" // the owner stopped it, a restart of Mabuchii cut it off, or a newer run took its place
)

const (
	// The engine writes to a run every few seconds while an agent works. A command is only
	// heard of when it ends, so it may be silent for longer.
	agentSilence   = domain.RunSilence
	commandSilence = time.Hour
)

// run is one run, read for the page: what it does now, and what it needs.
type run struct {
	rec    domain.Record
	title  string // the task, or else the pipeline
	pipe   string // name of the pipeline, unless title is that already
	steps  []page.StepResult
	plan   []page.Step // the steps as the pipeline has them now
	on     int         // the step that it is at, or stopped at
	st     state
	reason why
	quiet  time.Duration
	waited time.Duration // since it began to wait for its turn
	open   bool          // the terminal of the step's agent is still open
	hidden bool          // a newer run took its place
	said   string        // the last thing that its agent said about the step
	needs  string        // what its agent needs, who said that it is stuck
	newer  string        // the name of the run that took its place while it waited
}

func (r run) record() domain.Record      { return r.rec }
func (r run) id() string                 { return r.rec.ID }
func (r run) name() string               { return r.title }
func (r run) pipeline() string           { return r.pipe }
func (r run) pipelineID() string         { return r.rec.StringProp("pipelineId") }
func (r run) taskID() string             { return r.rec.StringProp("taskId") }
func (r run) parts() []page.StepResult   { return r.steps }
func (r run) part(i int) page.StepResult { return r.steps[i] }
func (r run) at() int                    { return r.on }
func (r run) state() state               { return r.st }
func (r run) why() why                   { return r.reason }
func (r run) agentOpen() bool            { return r.open }
func (r run) silence() time.Duration     { return r.quiet }

// live is a run that the engine should be busy with, or waiting in.
func (r run) live() bool {
	return slices.Contains([]state{working, queued, asking, stuck, paused}, r.st)
}

func (r run) step() page.StepResult {
	if r.on < 0 || r.on >= len(r.steps) {
		return page.StepResult{}
	}
	return r.steps[r.on]
}

// planned is step i as the pipeline has it now. It is empty when it is no longer there.
func (r run) planned(i int) page.Step {
	if i < 0 || i >= len(r.steps) {
		return page.Step{}
	}
	if at := slices.IndexFunc(r.plan, func(s page.Step) bool { return s.ID != "" && s.ID == r.steps[i].ID }); at >= 0 {
		return r.plan[at]
	}
	return page.Step{}
}

func (r run) whoDoes(i int) string {
	plan, kind := r.planned(i), r.steps[i].Kind
	if kindOf(kind) == kindGate && r.steps[i].Status == "failed" {
		return "a check" // the owner can only stop a run, not fail it
	}
	return who(kind, plan.Harness, plan.Expect)
}

func (r run) ranFor(i int) time.Duration {
	if r.steps[i].Status == "pending" {
		return 0 // what it took before the run went back
	}
	return time.Duration(r.steps[i].DurationMs) * time.Millisecond
}

// last is when the last thing happened. Editing an old run later does not count.
func (r run) last() time.Time {
	var end time.Time
	for i, p := range r.steps {
		if !p.Started.IsZero() {
			end = p.Started.Add(r.ranFor(i))
		}
	}
	if end.IsZero() || r.live() || r.st == lost {
		return r.rec.UpdatedAt
	}
	return end
}

func (r run) passed() int {
	n := 0
	for _, p := range r.steps {
		if p.Status == "passed" {
			n++
		}
	}
	return n
}

func (r run) took() time.Duration {
	var all time.Duration
	for i := range r.steps {
		all += r.ranFor(i)
	}
	return all
}

const storedOutput = releasebook.StoredOutput

// outputOf is what step i printed: all of it when the run has kept it in a file.
func outputOf(rec domain.Record, steps []page.StepResult, i int, s page.Snapshot) string {
	if i < 0 || i >= len(steps) {
		return ""
	}
	if saved, ok := s.(page.StepOutputs); ok && steps[i].Status != "running" {
		if text := saved.StepOutput(rec, i); text != "" {
			return clean(text)
		}
	}
	return clean(steps[i].Output)
}

// reasons remembers why runs failed, so that long outputs are read once.
type reasons map[string]why

func (r run) findReason(known reasons, s page.Snapshot) why {
	key := fmt.Sprintf("%s %d", r.id(), r.rec.UpdatedAt.UnixNano())
	if w, ok := known[key]; ok {
		return w
	}
	text := clean(r.step().Output)
	if len(text) >= storedOutput {
		text = outputOf(r.rec, r.steps, r.on, s)
	}
	w := whyFailed(r.step(), r.rec.StringProp("summary"), text)
	known[key] = w
	return w
}

// readRun reads a stored run of pipe, whose steps are plan. Without known it finds no reason.
func readRun(rec, pipe domain.Record, plan []page.Step, known reasons, busy followed, s page.Snapshot) run {
	info := s.Run(rec)
	r := run{rec: rec, title: info.Task, pipe: pipe.StringProp("title"), steps: info.Results, plan: plan}
	if r.pipe == "" {
		r.pipe, _, _ = strings.Cut(rec.StringProp("title"), " · ")
	}
	if r.title == rec.StringProp("taskId") { // no task, or one that is gone
		r.title = rec.StringProp("taskTitle")
	}
	if r.title == "" {
		r.title, r.pipe = cmp.Or(r.pipe, "A run"), ""
	}
	r.on = r.whereIs(rec.StringProp("currentStep"))
	r.quiet, r.waited = s.Now().Sub(rec.UpdatedAt), s.Now().Sub(domain.RunWaitsSince(rec))
	if pane := r.step().Pane; pane != "" {
		r.open = s.PaneAlive(pane)
	}
	if r.replaced() {
		newer, _ := s.Record(domain.Ref{Kind: "run", ID: r.rec.StringProp("replacedById")})
		r.newer = newer.Title()
	}
	r.st = r.readState(busy)
	if r.live() || r.st == lost {
		going := readGoings(rec, s).of(r.step().ID)
		r.said, r.needs = going.newest(r.step().Started), going.stuck(s)
	}
	if r.st == working && r.needs != "" {
		r.st = stuck
	}
	if r.st == failed && known != nil {
		r.reason = r.findReason(known, s)
	}
	return r
}

// followed answers whether the engine is busy with a run. It asks once for a whole list, and
// only when there is a run that should be alive.
type followed func(runID string) (yes, known bool)

func askFollowed(s page.Snapshot) followed {
	ids := sync.OnceValues(func() ([]string, bool) {
		if f, ok := s.(page.RunFollower); ok {
			return f.FollowedRuns()
		}
		return nil, false
	})
	return func(runID string) (bool, bool) {
		all, known := ids()
		return slices.Contains(all, runID), known
	}
}

// readState says how a run is. A run that the engine does not follow any more says that it
// runs for ever, so a run that should be alive is only believed with a sign of it.
func (r run) readState(busy followed) state {
	switch r.rec.StringProp("status") {
	case "failed":
		return failed
	case "passed":
		return done
	case "cancelled":
		return stopped
	}
	yes, known := busy(r.id())
	if known && domain.RunLeftBehind(r.rec, yes, r.rec.UpdatedAt.Add(r.quiet)) {
		return lost
	}
	st, limit := working, commandSilence
	if r.rec.StringProp("status") == "paused" {
		return paused
	}
	if r.rec.StringProp("status") == "queued" {
		st = queued
	}
	if r.step().Status == "needs_input" {
		if kindOf(r.step().Kind) == kindGate {
			return asking // nothing is written while it waits for the owner: silence says nothing
		}
		st = stuck
	}
	if kindOf(r.step().Kind) == kindAgent && r.step().Pane != "" {
		limit = agentSilence
	}
	if !known && r.quiet > limit {
		return lost
	}
	return st
}

// whereIs finds the step that the run is at.
func (r run) whereIs(current string) int {
	for _, want := range []string{"failed", "needs_input", "running", "cancelled"} {
		if i := slices.IndexFunc(r.steps, func(p page.StepResult) bool { return p.Status == want }); i >= 0 {
			return i
		}
	}
	waits := func(p page.StepResult) bool { return p.Status == "pending" }
	if i := slices.IndexFunc(r.steps, func(p page.StepResult) bool { return waits(p) && p.Name == current }); i >= 0 {
		return i
	}
	if i := slices.IndexFunc(r.steps, waits); i >= 0 {
		return i
	}
	return max(0, len(r.steps)-1)
}

// waitsFor says for whom a run waits that has not begun, and for how long already.
func (r run) waitsFor() string {
	if why := oneLine(r.rec.StringProp("summary")); why != "" {
		if after, ok := strings.CutPrefix(why, "Waits "); ok && r.waited >= time.Minute {
			return "Waits " + long(r.waited) + " " + after
		}
		return why
	}
	return "starts soon"
}

// tookNothing distinguishes an empty queue check from a run that shipped something.
func (r run) tookNothing() bool {
	if r.st != done || r.rec.StringProp(domain.RunOutIn) != "" {
		return false
	}
	for i, step := range r.steps {
		if step.Status == "passed" && r.planned(i).Action == "queue.take" {
			var result struct{ Answer string }
			return json.Unmarshal([]byte(step.Output), &result) == nil && result.Answer == "nothing"
		}
	}
	return false
}

// sentence says in one line how the run is doing.
func (r run) sentence() string {
	if len(r.steps) == 0 {
		return "It has no steps"
	}
	step, doer := stepName(r.step().Name), r.whoDoes(r.on)
	switch r.st {
	case failed:
		return step + ": " + r.reason.brief()
	case lost:
		return fmt.Sprintf("%s: no sign of life for %s", step, long(r.quiet))
	case asking:
		return "You check it: " + step
	case stuck:
		if r.needs != "" {
			return fmt.Sprintf("%s: %s is stuck, it needs: %s", step, doer, r.needs)
		}
		if why := r.offLimits(); why != "" {
			return step + ": " + why
		}
		if strings.Contains(r.rec.StringProp("summary"), "is idle") {
			return fmt.Sprintf("%s: %s went silent and did not say it is done", step, doer)
		}
		return fmt.Sprintf("%s: %s asks you something", step, doer)
	case paused:
		if s := r.step().Status; s == "running" || s == "needs_input" {
			return "You paused it. It stops after " + step
		}
		return "You paused it before " + step
	case queued:
		return upper(r.waitsFor())
	case done:
		return "All steps are done" + with(", in ", took(r.took()))
	case stopped:
		if how := r.wentOn(); how != "" {
			return "Mabuchii restarted at " + step + ". " + how
		}
		if r.replaced() {
			return "A newer run took its place" + with(": ", r.newer)
		}
		return "You stopped it at " + step
	}
	if n := r.step().Attempts; n > 1 {
		return fmt.Sprintf("%s: %s, try %d", step, r.doing(), n)
	}
	return step + ": " + r.doing()
}

// replaced reports whether a newer run took the place of this one while it waited for its turn.
func (r run) replaced() bool { return r.rec.StringProp("replacedById") != "" }

// wentOn says how the work of a run goes on that a restart of Mabuchii cut off, and is empty for any other.
func (r run) wentOn() string {
	switch {
	case r.rec.StringProp("goesOnAs") != "":
		return "It goes on in a new run"
	case strings.HasPrefix(r.rec.StringProp("summary"), "A restart cut it off"):
		return "The run that started it starts it anew"
	}
	return ""
}

func (r run) doing() string {
	switch doer := r.whoDoes(r.on); doer {
	case "a command":
		return "the command runs"
	default:
		return doer + " is at work" + with(", ", r.said)
	}
}

// choice is something that can be done about a run now.
type choice struct{ key, name, what string }

func (c choice) id() string    { return c.key }
func (c choice) label() string { return c.name }
func (c choice) text() string  { return c.what }

func (c choice) saying(what string) choice { return choice{c.key, c.name, what} }

// choices are what the engine can really do for the run as it is, the likely one first.
func (r run) choices() []choice {
	next := "Then the run is done."
	if r.on+1 < len(r.steps) {
		next = "Next is " + stepName(r.steps[r.on+1].Name) + "."
	}
	again := choice{"again", "Run it again", "From the first step, on the same task."}
	if r.taskID() == "" {
		again = again.saying("From the first step.")
	}
	agent := choice{"agent", "Open the agent", "Its terminal is still open."}
	output := choice{"output", "Read all it said", "Everything that came out of this step."}
	away := choice{"away", "Put it away", "It leaves this page. u brings it back."}
	stop := choice{"stop", "Stop the run", "The steps after this one are not done."}
	var out []choice
	add := func(c ...choice) { out = append(out, c...) }
	switch r.st {
	case failed:
		add(again)
		if r.open {
			add(agent)
		}
		add(output, choice{"change", "Change the pipeline", "It counts from the next run on."}, away)
	case lost:
		if r.open {
			agent = agent.saying("It is still open, but Mabuchii no longer follows it.")
			add(agent)
		}
		add(again, away)
	case asking:
		add(choice{"yes", "It is good, go on", next}, choice{"note", "Go on, with a note", "The next step can read it."})
		if r.on > 0 {
			add(choice{"before", "See what came out before", "All that " + stepName(r.steps[r.on-1].Name) + " gave."})
		}
		add(stop)
	case stuck:
		if r.open {
			agent = choice{"agent", "Answer the agent", "Opens its terminal."}
			add(agent)
		}
		if r.mayNotStart() {
			add(choice{"yes", "Go on without this step", "Nothing of it starts. " + next}, stop)
			break
		}
		add(choice{"yes", "Call this step done, go on", next}, stop)
	case paused:
		add(choice{"resume", "Go on", "From where you paused it."}, stop)
	case stopped:
		add(again, output, away)
	}
	return out
}

func (r run) standing() string {
	n := len(r.steps)
	switch r.st {
	case failed:
		return fmt.Sprintf("stopped at step %d of %d", r.on+1, n)
	case lost:
		return fmt.Sprintf("no sign of life for %s, in step %d of %d", long(r.silence()), r.on+1, n)
	case asking:
		return fmt.Sprintf("waits for you at step %d of %d", r.on+1, n)
	case stuck:
		if r.needs != "" {
			return fmt.Sprintf("needs a look at step %d of %d", r.on+1, n)
		}
		if r.mayNotStart() {
			return fmt.Sprintf("waits at step %d of %d, which is off limits here", r.on+1, n)
		}
		return fmt.Sprintf("its agent waits for you at step %d of %d", r.on+1, n)
	case paused:
		return fmt.Sprintf("you paused it at step %d of %d", r.on+1, n)
	case working:
		return fmt.Sprintf("at work on step %d of %d", r.on+1, n)
	case queued:
		return r.waitsFor()
	case done:
		return "done"
	}
	if r.wentOn() != "" {
		return fmt.Sprintf("a restart cut it off at step %d of %d", r.on+1, n)
	}
	if r.replaced() {
		return "a newer run took its place"
	}
	return fmt.Sprintf("you stopped it at step %d of %d", r.on+1, n)
}

func (r run) origin(s page.Snapshot) string {
	out := "Started " + long(s.Now().Sub(r.rec.CreatedAt)) + " ago"
	if r.taskID() != "" {
		out += ", on this task"
	} else {
		out += ", without a task"
	}
	if branch := r.rec.StringProp("branch"); branch != "" && r.rec.StringProp("worktreePath") != "" {
		out += ". It works in its own copy of the code, on branch " + branch
	}
	return out + "."
}

func (r run) came(i int) string {
	p := r.steps[i]
	switch p.Status {
	case "passed":
		return releasebook.Came(p, kindOf(p.Kind) == kindCommand)
	case "failed":
		if i == r.on {
			return r.reason.brief()
		}
	case "needs_input":
		if r.st == asking {
			return "it waits for you"
		}
		if r.mayNotStart() {
			return "off limits on this machine"
		}
		return "it asks you something"
	case "running":
		if r.st == lost {
			return "no sign of life"
		}
		return cmp.Or(r.said, "at work")
	}
	return ""
}
