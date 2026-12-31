package runs

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// option is one choice of a setting, and setting a row that can be changed: by its options,
// or by asking for its text.
type option struct{ key, label string }

func (o option) id() string   { return o.key }
func (o option) name() string { return o.label }

type setting struct {
	key, label string
	opts       []option
	on         int
	text       string
}

func (s setting) id() string        { return s.key }
func (s setting) name() string      { return s.label }
func (s setting) options() []option { return s.opts }
func (s setting) chosen() int       { return s.on }
func (s setting) value() string     { return s.text }

const (
	rowAdd    = "add"
	noTask    = "any"
	sameTask  = "same"
	ownCopy   = "copy"
	inFolder  = "folder"
	byYou     = "you"
	byCheck   = "check"
	failStop  = "stop"
	failRetry = "retry"
	failBack  = "back"
	yes       = "yes"
	no        = "no"
)

// editor is a pipeline as the choices that it is made of. Everything is saved at once.
type editor struct {
	pipe    pipe
	recs    []domain.Record // its steps
	inside  bool            // the steps are written in the pipeline, not records of their own
	top     []setting       // of the pipeline
	set     []setting       // of the step in focus
	shared  []string        // the other pipelines that have the step in focus too
	id      string          // the pipeline, also before it was read
	focus   string          // the row on the left
	was     int             // where that row stands
	want    string          // the row to go to once it is there
	setOf   string          // the row that the settings are of
	right   bool
	row     int // the setting in focus on the right
	at      int // the option in focus, or -1 for the one that is chosen
	adding  string
	addName string
	changes []takeBack
}

func (e editor) pipeline() string        { return e.id }
func (e editor) target() pipe            { return e.pipe }
func (e editor) onRight() bool           { return e.right }
func (e editor) settings() []setting     { return e.set }
func (e editor) head() []setting         { return e.top }
func (e editor) steps() []domain.Record  { return e.recs }
func (e editor) alsoIn() []string        { return e.shared }
func (e editor) writtenInside() bool     { return e.inside }
func (e editor) option() int             { return e.at }
func (e *editor) mark(i int)             { e.at = i }
func (e *editor) start(id, step string)  { e.id, e.focus, e.at = id, "step:"+step, -1 }
func (e *editor) begin(kind string)      { e.adding, e.addName = kind, "" }
func (e *editor) named(name string)      { e.addName = name }
func (e editor) begun() (string, string) { return e.adding, e.addName }

// takeBack is what undoes a change that was made here. Taking a step out or moving it is no
// change of a record, which is all that u of the shell knows of.
type takeBack struct {
	what string
	do   page.Effect
}

func (t takeBack) name() string        { return t.what }
func (t takeBack) effect() page.Effect { return t.do }

func (e *editor) remember(what string, do page.Effect) {
	e.changes = append(e.changes, takeBack{what, do})
}

// goTo puts the focus on the step that a change was about.
func (e *editor) goTo(t takeBack) {
	if run, ok := t.effect().(page.Run); ok && run.Action == "pipeline.attach_step" {
		e.want = "step:" + domain.FormatValue(run.Args["stepId"])
	}
}

func (e *editor) lastChange() (takeBack, bool) {
	n := len(e.changes)
	if n == 0 {
		return takeBack{}, false
	}
	last := e.changes[n-1]
	e.changes = e.changes[:n-1]
	return last, true
}

func attach(pipe, step string, order int) page.Effect {
	return page.Run{Action: "pipeline.attach_step", Args: map[string]any{"pipelineId": pipe, "stepId": step, "order": order}}
}

func detach(pipe, step string) page.Effect {
	return page.Run{Action: "pipeline.detach_step", Args: map[string]any{"pipelineId": pipe, "stepId": step}}
}

func move(pipe, step string, by int) page.Effect {
	dir := "down"
	if by < 0 {
		dir = "up"
	}
	return page.Run{Action: "step.move", Args: map[string]any{"id": step, "direction": dir, "pipelineId": pipe}}
}

// left is the rows on the left: the settings of the pipeline, its steps, and the one to add a step.
func (e editor) left() []string {
	var out []string
	for _, s := range e.top {
		out = append(out, s.id())
	}
	for _, rec := range e.recs {
		out = append(out, "step:"+rec.ID)
	}
	return append(out, rowAdd)
}

func (e editor) leftAt() int { return max(0, slices.Index(e.left(), e.focus)) }

func (e editor) stepAt() int {
	return slices.IndexFunc(e.recs, func(r domain.Record) bool { return "step:"+r.ID == e.focus })
}

// step is the step in focus, when it can be changed.
func (e editor) step() (domain.Record, bool) {
	if i := e.stepAt(); i >= 0 && !e.inside {
		return e.recs[i], true
	}
	return domain.Record{}, false
}

func (e editor) cursor() (at, n int) {
	if e.right {
		return max(0, min(e.row, len(e.set)-1)), len(e.set)
	}
	return e.leftAt(), len(e.left())
}

func (e *editor) toRow(i int) {
	e.at = -1
	if e.right {
		e.row = max(0, min(i, len(e.set)-1))
		return
	}
	rows := e.left()
	e.focus = rows[max(0, min(i, len(rows)-1))]
}

func (e *editor) toSide(right bool) {
	_, onStep := e.step()
	if right != e.right {
		e.right, e.at = right && onStep, -1
	}
}

// toStep puts the focus on a step by its place, or where one is added when there is none.
func (e *editor) toStep(i int) {
	if n := len(e.recs); n > 0 {
		e.focus = "step:" + e.recs[max(0, min(i, n-1))].ID
	} else {
		e.focus = rowAdd
	}
}

func (e *editor) toAdded() { e.focus, e.right = "added", false }

// focused is the setting in focus, on either side.
func (e editor) focused() (setting, bool) {
	list, at := e.top, slices.IndexFunc(e.top, func(s setting) bool { return s.id() == e.focus })
	if e.right {
		list, at = e.set, max(0, min(e.row, len(e.set)-1))
	}
	if at < 0 || at >= len(list) {
		return setting{}, false
	}
	return list[at], true
}

// marked is the option that h and l are on, or -1.
func (e *editor) marked() int { return e.at }

// along goes to the next option. It is false when h or l should leave the row instead.
func (e *editor) along(step int) bool {
	s, ok := e.focused()
	if !ok || len(s.options()) == 0 {
		return false
	}
	at := e.at
	if at < 0 {
		at = max(0, s.chosen())
	}
	if at+step < 0 {
		return !e.right
	}
	e.at = min(at+step, len(s.options())-1)
	return true
}

// read takes the pipeline as it is stored now, and keeps the focus where it was.
func (e *editor) read(target pipe, s page.Snapshot) {
	added := e.focus == "added"
	e.pipe, e.id = target, target.id()
	e.recs, e.inside = nil, false
	if from, ok := s.(page.StoredSteps); ok {
		e.recs = from.StepRecords(target.record())
	}
	if len(e.recs) == 0 && len(target.steps()) > 0 {
		e.inside = true
		for i, st := range target.steps() {
			detail := map[string]any{"name": st.Name, "stepKind": st.Kind, "harness": st.Harness, "prompt": st.Prompt, "expect": st.Expect, "command": st.Command, "action": st.Action, "args": st.Args}
			e.recs = append(e.recs, domain.Record{Kind: "step", ID: cmp.Or(st.ID, strconv.Itoa(i)), Props: detail})
		}
	}
	if added && len(e.recs) > 0 {
		e.focus = "step:" + e.recs[len(e.recs)-1].ID
		e.remember("the new step", detach(e.id, e.recs[len(e.recs)-1].ID))
	}
	e.top = pipelineSettings(target, s)
	rows := e.left()
	if e.want != "" && slices.Contains(rows, e.want) {
		e.focus, e.want = e.want, ""
	}
	if !slices.Contains(rows, e.focus) { // it was taken out: the next one takes its place
		e.focus = rows[max(0, min(e.was, len(rows)-1))]
	}
	e.readStep(s)
}

// readStep reads the settings of the step in focus.
func (e *editor) readStep(s page.Snapshot) {
	e.set, e.shared, e.setOf, e.was = nil, nil, e.focus, e.leftAt()
	step, ok := e.step()
	if !ok {
		e.right = false
		return
	}
	e.set = stepSettings(e.recs, e.stepAt(), s)
	for _, rel := range s.Relations("has_step") {
		if rel.To == step.Ref() && rel.From.Kind == "pipeline" && rel.From.ID != e.id {
			if other, ok := s.Record(rel.From); ok && !other.BoolProp("archived") {
				e.shared = append(e.shared, other.Title())
			}
		}
	}
}

// follow reads the settings again when the focus went to another step.
func (e *editor) follow(s page.Snapshot) {
	if e.setOf != e.focus {
		e.readStep(s)
	}
}

func pick(key, label string, on int, opts ...option) setting {
	return setting{key: key, label: label, on: on, opts: opts}
}

func yesNo(on bool) int {
	if on {
		return 1
	}
	return 0
}

func pipelineSettings(target pipe, s page.Snapshot) []setting {
	same := "always the same task"
	if target.worksOn() != "" {
		same = "always " + target.worksOn()
	}
	own := s.Flag("pipeline.auto_worktree", true)
	if v, set := target.record().Props["useWorktree"]; set && v != nil && v != "" {
		own = target.record().BoolProp("useWorktree")
	}
	return []setting{
		pick("works-on", "Works on", yesNo(target.worksOn() != ""), option{noTask, "the task you start it on"}, option{sameTask, same}),
		pick("works-in", "Works in", yesNo(!own), option{ownCopy, "its own copy of the code"}, option{inFolder, "the folder itself"}),
	}
}

// goesBackTo is the step that a failed step sends the run back to, as the engine finds it: by
// ID or name, and never a later one.
func goesBackTo(steps []domain.Record, at int) int {
	want := strings.TrimSpace(steps[at].StringProp("loopBackTo"))
	if want == "" {
		return -1
	}
	for _, of := range []func(domain.Record) string{
		func(r domain.Record) string { return r.ID },
		func(r domain.Record) string { return cmp.Or(r.StringProp("name"), r.Title()) },
	} {
		if i := slices.IndexFunc(steps[:at+1], func(r domain.Record) bool { return strings.EqualFold(strings.TrimSpace(of(r)), want) }); i >= 0 {
			return i
		}
	}
	return -1
}

func goBacks(step domain.Record) int {
	if n := step.IntProp("maxRetries"); n > 0 {
		return min(n, domain.MostGoBacks)
	}
	return domain.UsualGoBacks
}

func recordName(step domain.Record) string {
	return stepName(cmp.Or(step.StringProp("name"), step.Title()))
}

func recordArgs(step domain.Record) map[string]any {
	args, _ := step.Props["args"].(map[string]any)
	return args
}

func stepSettings(steps []domain.Record, at int, s page.Snapshot) []setting {
	step := steps[at]
	kind, expect := kindOf(step.StringProp("stepKind")), step.StringProp("expect")
	does := []option{{kindAgent, "an agent"}, {kindCommand, "a command"}, {kindMabuchii, "Mabuchii"}, {byYou, "you"}, {byCheck, "a check"}}
	by := kind
	if kind == kindGate {
		if by = byCheck; asksOwner(expect) {
			by = byYou
		}
	}
	out := []setting{
		{key: "name", label: "Name", text: recordName(step)},
		pick("by", "Done by", slices.IndexFunc(does, func(o option) bool { return o.id() == by }), does...),
	}
	text := func(key, label, value, empty string) {
		out = append(out, setting{key: key, label: label, text: cmp.Or(oneLine(value), empty)})
	}
	prompt := shown(step.StringProp("prompt"))
	switch by {
	case kindAgent:
		text("agent", "Which agent", upper(step.StringProp("harness")), "The usual one")
		text("told", "Told to", prompt, "Nothing yet")
	case kindCommand:
		text("command", "Command", step.StringProp("command"), "Nothing yet")
	case kindMabuchii:
		text("does", "What it does", upper(mabuchiiDoes(step.StringProp("action"), recordArgs(step), s)), "")
	case byYou:
		text("told", "You look at", prompt, "Nothing written yet")
		return out // the engine lets only the owner end this step
	case byCheck:
		text("expect", "Looks for", "“"+expect+"”", "")
	}
	back, on := goesBackTo(steps, at), 0
	fails := []option{{failStop, "stop"}, {failRetry, "do it again"}}
	if at > 0 {
		label := "go back to…"
		if back >= 0 && back < at {
			label = "go back to " + recordName(steps[back])
		}
		fails = append(fails, option{failBack, label})
	}
	if back == at {
		on = 1
	} else if back >= 0 {
		on = 2
	}
	out = append(out, pick("fails", "If it fails", on, fails...))
	if back >= 0 {
		var times []option
		for n := 1; n <= domain.MostGoBacks; n++ {
			times = append(times, option{strconv.Itoa(n), strconv.Itoa(n)})
		}
		out = append(out, pick("times", "At most", goBacks(step)-1, times...))
	}
	if by == kindAgent || by == kindCommand {
		out = append(out,
			pick("clean", "Before it", yesNo(step.BoolProp("requireCleanTree")), option{no, "start right away"}, option{yes, "only if all is committed"}),
			pick("commit", "After it", yesNo(step.BoolProp("commitAfterStep")), option{no, "go on"}, option{yes, "commit what changed"}))
		text("protect", "Must not touch", strings.Join(domain.Strings(step.Props["lockedFiles"]), ", "), "No files named")
	}
	return out
}

// facts is what holds for a step and can't be chosen, in pairs of a label and a text.
func stepFacts(steps []domain.Record, at int, others []string) [][2]string {
	step := steps[at]
	kind, expect := kindOf(step.StringProp("stepKind")), step.StringProp("expect")
	var out [][2]string
	add := func(label, text string) { out = append(out, [2]string{label, text}) }
	if kind == kindAgent {
		gets := "the task with its notes"
		if at > 0 {
			gets += ", and what the steps before it gave"
		}
		add("Gets", gets)
	}
	switch {
	case kind == kindAgent:
		add("Done when", "it says so")
	case kind == kindCommand:
		add("Done when", "it ends without an error")
	case kind == kindGate && asksOwner(expect):
		add("Done when", "you say so, with a. x stops the run")
	case kind == kindGate:
		add("Done when", "that text is in what came out of the step before it")
	default:
		add("Done when", "it worked")
	}
	if back := goesBackTo(steps, at); back >= 0 {
		add("After that", fmt.Sprintf("if it still fails after going back %s, the run stops and needs you", plural(goBacks(step), "time", "times")))
	} else if kind != kindGate || !asksOwner(expect) {
		add("After that", "the run needs you")
	}
	if (kind == kindAgent || kind == kindCommand) && step.BoolProp("commitAfterStep") {
		add("Commits", "in its own copy of the code, everything. In a folder that others use too, all that changed while a step was at work, whoever changed it")
	}
	if len(others) > 0 {
		add("Also in", strings.Join(others, ", ")+". A change counts there too")
	}
	return out
}

// story says in a few sentences what the pipeline does, from its settings.
func (e editor) story(s page.Snapshot) string {
	var out strings.Builder
	if on := e.pipe.worksOn(); on != "" {
		fmt.Fprintf(&out, "It always works on “%s”.", on)
	} else {
		out.WriteString("You start it on a task.")
	}
	if len(e.recs) == 0 {
		return out.String() + " It has no steps yet, so it does nothing."
	}
	stops := false
	for i, step := range e.recs {
		name := recordName(step)
		kind, expect := kindOf(step.StringProp("stepKind")), step.StringProp("expect")
		text := ""
		switch {
		case kind == kindAgent:
			text = fmt.Sprintf("%s does “%s”", agentName(step.StringProp("harness")), name)
		case kind == kindCommand:
			text = fmt.Sprintf("a command does “%s”", name)
		case kind == kindGate && asksOwner(expect):
			text = fmt.Sprintf("you check “%s”", name)
		case kind == kindGate:
			text = fmt.Sprintf("it goes on only if “%s” came out", expect)
		default:
			text = "Mabuchii " + mabuchiiDoes(step.StringProp("action"), recordArgs(step), s)
		}
		if i > 0 {
			text = "then " + text
		}
		if back := goesBackTo(e.recs, i); back == i {
			text += fmt.Sprintf(" (again if it fails, at most %s)", plural(goBacks(step), "time", "times"))
		} else if back >= 0 {
			text += fmt.Sprintf(" (back to “%s” if it fails, at most %s)", recordName(e.recs[back]), plural(goBacks(step), "time", "times"))
		} else {
			stops = true
		}
		out.WriteString(" " + upper(text) + ".")
	}
	if stops {
		out.WriteString(" If a step fails for good, the run stops and needs you.")
	}
	return out.String()
}
