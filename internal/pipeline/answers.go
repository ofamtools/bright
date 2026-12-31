package pipeline

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// The answers of a command, and of a person who only says yes.
const (
	saidPassed = "passed"
	saidFailed = "failed"
)

// stepMemory is what a run has to know about its answers so far. It is saved with the run, so
// that the counts go on after a restart.
type stepMemory struct {
	Counts map[string]int `json:"counts,omitempty"` // how often a step sent the work back
	Skip   []string       `json:"skip,omitempty"`   // passed over until SkipTo has run
	SkipTo string         `json:"skipTo,omitempty"`
}

// stepEnd is a step that has ended, or with at -1 a run that begins.
type stepEnd struct {
	runID    string
	steps    []StepSpec
	at       int
	data     any // what an action gave back
	output   string
	err      error
	memory   *stepMemory  // is changed
	logs     []StepResult // the log of the step gets its line when the work goes back
	manifest *RunManifest
}

// stepNext is where the run goes.
type stepNext struct {
	to     int    // len(steps) when it is through, and -1 when it ends as failed
	back   bool   // the step did not pass; say is what the run says about it
	answer string // what the step answered (passed, failed, etc.)
	say    string //
	reason string // what the step that comes next has to know
	why    error  // with to -1
}

// nextStep says which step comes after one that ended. It is the only place that decides it.
func (e *Engine) nextStep(ctx context.Context, end stepEnd) stepNext {
	if end.at < 0 {
		return stepNext{to: onward(end, 0)}
	}
	step := normalizeStepSpec(end.steps[end.at], end.at)
	said, err := heard(step, end)
	if err != nil {
		return e.failed(ctx, step, end, err)
	}
	if end.memory.SkipTo == step.ID {
		end.memory.Skip, end.memory.SkipTo = nil, ""
	}
	record := ""
	if keepsAnswer(end.steps, step) {
		record = e.keep(ctx, step, end, said)
	}
	way := step.Answers[said.Answer] // without one it goes on
	if way.Go == domain.AnswerEnd {
		return stops(end, said, "it said "+said.Answer)
	}
	sentTo, count := way.To, ""
	if way.Go == domain.AnswerBack || way.Times > 0 {
		n, limit := end.memory.count(step.ID+":"+said.Answer), EffectiveLoopBackMaxRetries(way.Times)
		count = fmt.Sprintf(" (%d of %d)", n, limit)
		if n > limit {
			// The step that comes then can send the work here again, but not for ever.
			if way.Then == "" || way.Then == domain.AnswerEnd || n > limit+domain.MostGoBacks {
				return stops(end, said, fmt.Sprintf("it said %s for the %d. time, and it may only %d times", said.Answer, n, limit))
			}
			sentTo, count = way.Then, fmt.Sprintf(" (for the %d. time)", n)
		} else if len(way.Skip) > 0 {
			end.memory.Skip, end.memory.SkipTo = way.Skip, step.ID
		}
	}
	if sentTo == "" {
		return stepNext{to: onward(end, end.at+1), answer: said.Answer}
	}
	next := stepNext{to: findStep(end.steps, sentTo), back: way.Go == domain.AnswerBack, answer: said.Answer}
	next.reason = fmt.Sprintf("%q said %s%s%s:\n\n%s", step.Name, said.Answer, aboutCommit(said.Commit), count, inOwnWords(joined(cmp.Or(said.Reason, outputEnd(end)), said.Handoff))) +
		e.saidBefore(ctx, end.runID, record)
	if next.back {
		target := end.steps[next.to]
		next.say = fmt.Sprintf("%s said %s%s: %s is next", step.Name, said.Answer, count, target.Name)
		sendsBack(end, next.to, said.Answer+count+" -> "+target.ID)
	}
	return next
}

// failed is the way after a step that ended with an error, or without one of its answers.
func (e *Engine) failed(ctx context.Context, step StepSpec, end stepEnd, err error) stepNext {
	to, retry, limit, ok := tryStepLoopBack(end.steps, end.at, err, end.memory, end.logs, end.manifest)
	if !ok {
		return stepNext{to: -1, why: err}
	}
	next := stepNext{to: to, back: true, say: fmt.Sprintf("Looping back from %s to %s (retry %d/%d)", step.Name, end.steps[to].Name, retry, limit)}
	if usesAnswers(end.steps) {
		next.reason = fmt.Sprintf("%q failed (%d of %d): %v\n\n%s", step.Name, retry, limit, err, inOwnWords(outputEnd(end))) + e.saidBefore(ctx, end.runID, "")
	}
	return next
}

// onward is the next step on the normal way: without those that run only when the work is sent to
// them, and without those that an answer has passed over on the way back to its own step.
func onward(end stepEnd, from int) int {
	until := -1
	if end.memory != nil && end.memory.SkipTo != "" {
		until = findStep(end.steps, end.memory.SkipTo)
	}
	for i := from; i < len(end.steps); i++ {
		if i == until {
			return i
		}
		skipped := i < until && slices.ContainsFunc(end.memory.Skip, func(ref string) bool { return findStep(end.steps, ref) == i })
		if !end.steps[i].OnlyWhenSent && !skipped {
			return i
		}
	}
	return len(end.steps)
}

// stops ends the run as failed.
func stops(end stepEnd, said stepSaid, why string) stepNext {
	note(end, said.Answer+" -> the run ends")
	if said.Reason != "" {
		why += ": " + firstLineCompact(said.Reason, 300)
	}
	return stepNext{to: -1, why: errors.New(why)}
}

// sendsBack marks what runs again, or only this step as not passed when the work goes to a later one.
func sendsBack(end stepEnd, to int, line string) {
	note(end, line)
	if to > end.at {
		end.logs[end.at].Status, end.manifest.Steps[end.at].Status = "failed", "failed"
		return
	}
	for i := to; i <= end.at; i++ {
		end.logs[i].Status, end.manifest.Steps[i].Status = "pending", "pending"
	}
}

func note(end stepEnd, line string) {
	log := &end.logs[end.at]
	log.AttemptLog = append(log.AttemptLog, fmt.Sprintf("attempt %d: %s", log.Attempts, line))
}

// outputEnd is the end of what the step wrote, and where the rest is.
func outputEnd(end stepEnd) string {
	text := lastNonEmptyLines(end.output, 60)
	if path := end.manifest.Steps[end.at].OutputPath; path != "" {
		text += "\n\nAll of it: " + path
	}
	return text
}

func (m *stepMemory) count(key string) int {
	if m.Counts == nil {
		m.Counts = map[string]int{}
	}
	m.Counts[key]++
	return m.Counts[key]
}

func aboutCommit(commit string) string {
	if commit == "" {
		return ""
	}
	return " about commit " + commit[:min(len(commit), 12)]
}

// findStep is the place of a step by its ID or its name, or -1.
func findStep(steps []StepSpec, ref string) int {
	i, _ := ResolveLoopBackTarget(steps, len(steps)-1, ref)
	return i
}

// stepSaid is how a step ended. What it gives back to later steps has the first three and the handoff, also when they are empty.
type stepSaid struct {
	Answer, Reason, Commit string
	Person                 bool
	Earlier                string // the ID of the answer that it was remembered from
	Handoff                string // for the agent that goes on
}

func (s stepSaid) fields() map[string]any {
	out := map[string]any{"answer": s.Answer, "reason": s.Reason, "commit": s.Commit, "handoff": s.Handoff}
	if s.Person {
		out["byPerson"] = true
	}
	if s.Earlier != "" {
		out["earlierAnswerId"] = s.Earlier
	}
	return out
}

// saidIn reads the answer from what a step gave back. A text is never one.
func saidIn(data any) (s stepSaid) {
	if _, isText := data.(string); isText || data == nil {
		return s
	}
	fields, ok := data.(map[string]any)
	if !ok {
		raw, err := json.Marshal(data)
		if err != nil || json.Unmarshal(raw, &fields) != nil {
			return s
		}
	}
	s.Answer, _ = fields["answer"].(string)
	s.Reason, _ = fields["reason"].(string)
	s.Commit, _ = fields["commit"].(string)
	s.Handoff, _ = fields["handoff"].(string)
	s.Person, _ = fields["byPerson"].(bool)
	s.Earlier, _ = fields["earlierAnswerId"].(string)
	return s
}

// heard is the answer of a step that ended. A step with answers that gave none of them has failed.
func heard(step StepSpec, end stepEnd) (stepSaid, error) {
	said := saidIn(end.data)
	if len(step.Answers) == 0 {
		said.Answer = saidPassed
		return said, end.err
	}
	if passesOrFails(step) && said.Answer == "" {
		said.Answer = saidPassed
		if end.err != nil {
			said.Answer = saidFailed
			// Without data it was not the command that failed, but something around it.
			if _, named := step.Answers[saidFailed]; !named || end.data == nil {
				return said, end.err
			}
		}
		return said, nil
	}
	if end.err != nil {
		return said, end.err
	}
	name, ok := answerNamed(step, said.Answer)
	if !ok && !(passesOrFails(step) && said.Answer == saidPassed) {
		return said, fmt.Errorf("it ended with %q, and not with one of its answers: %s", said.Answer, answerNames(step))
	}
	said.Answer = cmp.Or(name, said.Answer)
	return said, nil
}

// passesOrFails reports whether a step has an answer also when it gives none: passed or failed. An
// action has it when the step has one of the two. Another action has to say what came out.
func passesOrFails(step StepSpec) bool {
	switch strings.ToLower(step.Kind) {
	case "shell", "gate":
		return true
	case "agent":
		return false
	}
	_, passed := step.Answers[saidPassed]
	_, failed := step.Answers[saidFailed]
	return passed || failed
}

func answerNamed(step StepSpec, given string) (string, bool) {
	for name := range step.Answers {
		if strings.EqualFold(name, strings.TrimSpace(given)) {
			return name, true
		}
	}
	return "", false
}

func answerNames(step StepSpec) string {
	return strings.Join(slices.Sorted(maps.Keys(step.Answers)), ", ")
}

// personSays is the answer of a person who lets a step go on. A note can name one, as in
// "revise: the title is wrong". Otherwise it is the one that goes on, if there is only one.
func personSays(step StepSpec, note string) (said stepSaid, ok bool) {
	said = stepSaid{Reason: strings.TrimSpace(note), Person: true}
	before, after, _ := strings.Cut(note, ":")
	if name, named := answerNamed(step, before); named {
		said.Answer, said.Reason = name, strings.TrimSpace(after)
		return said, said.Reason != "" || !step.Answers[name].NeedsReason
	}
	for name, way := range step.Answers {
		if way.Go != domain.AnswerOn {
			continue
		}
		if said.Answer != "" {
			return said, false
		}
		said.Answer = name
	}
	return said, said.Answer != ""
}

// howPersonAnswers says what the key for yes does in a step with answers, and what a note does.
func howPersonAnswers(step StepSpec) string {
	notes := "a note can name an answer, as in \"" + slices.Sorted(maps.Keys(step.Answers))[0] + ": why\" (" + answerNames(step) + ")"
	if said, ok := personSays(step, ""); ok {
		return "a says " + said.Answer + " · " + notes
	}
	return notes
}

// text is the answer for people to read.
func (s stepSaid) text(summary string) string {
	parts := []string{"Answer: " + s.Answer, s.Reason, strings.TrimSpace(summary), s.Handoff}
	return joined(parts...)
}

// joined puts an empty line between texts, and leaves out those that are empty.
func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), "\n\n")
}

// CheckAnswer is the answer with which an agent ends a step, or why the step goes on waiting. A step
// without answers takes none. One that asks for a handoff does not end without it.
func CheckAnswer(ctx context.Context, st *store.Store, run domain.Record, log StepResult, paneID, answer, reason, handoff string) (string, error) {
	for what, text := range map[string]string{"reason": reason, "handoff": handoff} {
		if len(text) > mostInPrompt {
			return "", fmt.Errorf("the step %q goes on waiting: the %s has %d characters, and more than %d are too long for the next agent. Keep what matters, and name the file that has the rest", log.Name, what, len(text), mostInPrompt)
		}
	}
	steps := StepsOfRun(ctx, st, run)
	i := findStep(steps, log.ID)
	if i >= 0 && steps[i].Handoff && handoff == "" {
		return "", fmt.Errorf("the step %q goes on waiting: the next agent needs a handoff. Add --handoff with a file or a text that says what was done, what is open and what to look at", steps[i].Name)
	}
	if i < 0 || len(steps[i].Answers) == 0 {
		if answer != "" || reason != "" {
			return "", fmt.Errorf("the step %q has no answers: leave out answer and reason, and use status and summary", log.Name)
		}
		return "", nil
	}
	step := steps[i]
	name, ok := answerNamed(step, answer)
	if !ok {
		return "", fmt.Errorf("the step %q goes on waiting: it ends only with one of its answers. Add --answer with one of: %s", step.Name, answerNames(step))
	}
	if step.Answers[name].NeedsReason && reason == "" {
		return "", fmt.Errorf("the step %q goes on waiting: %s needs a reason. Add --reason with a file or a text", step.Name, name)
	}
	did, err := panesOf(ctx, st, run.ID, steps, step.NotBy)
	if err != nil {
		return "", fmt.Errorf("the step %q goes on waiting, say it once more: %w", step.Name, err)
	}
	if did[paneID] {
		return "", fmt.Errorf("the step %q goes on waiting: its answer must not come from %s, which did one of the steps %s", step.Name, paneID, strings.Join(step.NotBy, ", "))
	}
	return name, nil
}

// asksToSay reports whether a step ends only with what its agent has to say.
func asksToSay(step StepSpec) bool { return len(step.Answers) > 0 || step.Handoff }

// WaitsForAnswer reports whether a run is in a step that ends only with what its agent has to say.
func WaitsForAnswer(ctx context.Context, st *store.Store, run domain.Record) bool {
	steps := StepsOfRun(ctx, st, run)
	return slices.ContainsFunc(ParseStepLogs(run), func(log StepResult) bool {
		i := findStep(steps, log.ID)
		return i >= 0 && asksToSay(steps[i]) && (log.Status == "running" || log.Status == "needs_input")
	})
}

// StepsOfRun are the steps that a run began with. A run from before they were saved has those that
// its pipeline has now.
func StepsOfRun(ctx context.Context, st *store.Store, run domain.Record) []StepSpec {
	steps := ParseSteps(run)
	if len(steps) == 0 {
		if pipe, err := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")}); err == nil {
			steps = enrichStepsFromStore(ctx, st, LoadSteps(ctx, st, pipe))
		}
	}
	return steps
}

// panesOf are the panes that did some steps in a run, in any attempt, or that these steps go to.
// A step that is not in this pipeline has none. Without all of them nobody can say who may answer.
func panesOf(ctx context.Context, st *store.Store, runID string, steps []StepSpec, refs []string) (map[string]bool, error) {
	out, ids := map[string]bool{}, map[string]bool{}
	for _, ref := range refs {
		if i := findStep(steps, ref); i >= 0 {
			ids[steps[i].ID], out[steps[i].PaneID] = true, true
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	runs, err := st.RunAndBefore(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("who did the steps before: %w", err)
	}
	for _, run := range runs {
		for _, log := range ParseStepLogs(run) {
			if ids[log.ID] {
				out[log.PaneID] = true
			}
		}
		panes, err := st.List(ctx, domain.Query{Kind: "pane", Filters: map[string]string{"runId": run.ID}})
		if err != nil {
			return nil, fmt.Errorf("who did the steps before: %w", err)
		}
		for _, pane := range panes {
			if ids[pane.StringProp("stepId")] {
				out[pane.ID] = true
			}
		}
	}
	delete(out, "")
	return out, nil
}

// usesAnswers reports whether a pipeline uses any of the fields that this file is about. One that
// uses none runs as it always did.
func usesAnswers(steps []StepSpec) bool {
	return slices.ContainsFunc(steps, func(s StepSpec) bool {
		return len(s.Answers) > 0 || len(s.NotBy) > 0 || s.Remember != "" || s.OnlyWhenSent || s.PaneID != "" || s.Handoff
	})
}

// keepsAnswer reports whether a step leaves a record: one with answers, one that remembers, and
// one that gets work back, because the others have to know what it did about it.
func keepsAnswer(steps []StepSpec, step StepSpec) bool {
	if asksToSay(step) || step.Remember != "" || step.OnlyWhenSent {
		return true
	}
	return slices.ContainsFunc(steps, func(s StepSpec) bool {
		for _, way := range s.Answers {
			if way.To != "" && (strings.EqualFold(way.To, step.ID) || strings.EqualFold(way.To, step.Name)) {
				return true
			}
		}
		return false
	})
}

// keep writes down what a step said, about which commit, who said it and why.
func (e *Engine) keep(ctx context.Context, step StepSpec, end stepEnd, said stepSaid) (id string) {
	if e.store == nil {
		return ""
	}
	cwd := domain.ResolveCwd(end.manifest.Cwd)
	who, harness, paneID := "", "", ""
	switch {
	case said.Person:
		who = " (you)"
	case strings.EqualFold(step.Kind, "agent"):
		paneID = end.logs[end.at].PaneID
		pane, _ := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
		chosen, _ := e.whoDoes(ctx, step)
		harness = cmp.Or(pane.StringProp("harness"), chosen)
	}
	repo, branch := e.repoAndBranch(ctx, cwd)
	commit := said.Commit
	if commit == "" && !(asksToSay(step) && strings.EqualFold(step.Kind, "agent")) { // else it knew of none
		commit = e.workState(ctx, domain.RememberCommit, cwd)
	}
	props := map[string]any{
		"answer": said.Answer, "reason": said.Reason, "stepId": step.ID, "runId": end.runID,
		"commit": commit, "byPerson": said.Person, "repo": repo, "branch": branch,
		"paneId": paneID, "harness": harness, "output": end.output, "handoff": said.Handoff,
	}
	if said.Earlier != "" {
		who = " (as before)"
		if old, err := e.store.Get(ctx, domain.Ref{Kind: "answer", ID: said.Earlier}); err == nil {
			props["paneId"], props["harness"], props["files"], props["byPerson"] = old.StringProp("paneId"), old.StringProp("harness"), old.StringProp("files"), old.BoolProp("byPerson")
		}
	}
	props["title"] = step.Name + ": " + said.Answer + who
	ctx = store.Automatic(ctx)
	key, state, holds := e.keyFor(ctx, step, end, said)
	if step.Remember == domain.RememberFiles && holds {
		props["files"] = state
	}
	var rec domain.Record
	create := func(id string) error {
		return e.whenFree("what "+step.Name+" said", func() (err error) {
			rec, err = e.store.Create(ctx, "answer", id, props)
			return err
		})
	}
	if key != "" && holds && create(key) == nil {
		return rec.ID
	}
	if create("") != nil || key == "" {
		return rec.ID
	}
	// The one from before does not count any more for the same commit or files.
	_ = e.whenFree("the newer answer of "+step.Name, func() error {
		_, err := e.store.Patch(ctx, domain.Ref{Kind: "answer", ID: key}, map[string]any{"replacedById": rec.ID})
		return err
	})
	return rec.ID
}

// saidBefore lists what the steps of a run said so far, the newest last, without one of them.
func (e *Engine) saidBefore(ctx context.Context, runID, without string) string {
	var b strings.Builder
	for _, rec := range e.answersOf(ctx, runID) {
		if rec.ID == without {
			continue
		}
		why := joined(rec.StringProp("reason"), rec.StringProp("handoff"))
		if why == "" {
			why = lastNonEmptyLines(rec.StringProp("output"), 20)
		}
		fmt.Fprintf(&b, "\n\n- %s%s\n%s", rec.Title(), aboutCommit(rec.StringProp("commit")), inOwnWords(why))
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\nWhat was said before that in this run, the newest last:" + b.String()
}

// handoffs is what the agents of a run left for those after them, only the newest of each step.
func (e *Engine) handoffs(ctx context.Context, runID string) string {
	newest := map[string]domain.Record{}
	for _, rec := range e.answersOf(ctx, runID) {
		if rec.StringProp("handoff") != "" {
			newest[rec.StringProp("stepId")] = rec
		}
	}
	text := ""
	for _, rec := range slices.SortedFunc(maps.Values(newest), byAge) {
		text += "\n\n- " + rec.Title() + aboutCommit(rec.StringProp("commit")) + "\n" + inOwnWords(rec.StringProp("handoff"))
	}
	if text == "" {
		return ""
	}
	return "\n\nHandoff from the agents before you, the newest last:" + text
}

func byAge(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) }

// answersOf is what the steps of a run said so far, the newest last.
func (e *Engine) answersOf(ctx context.Context, runID string) (all []domain.Record) {
	if e.store == nil {
		return nil
	}
	runs, _ := e.store.RunAndBefore(ctx, runID)
	for _, run := range runs {
		recs, _ := e.store.List(ctx, domain.Query{Kind: "answer", Filters: map[string]string{"runId": run.ID}})
		all = append(all, recs...)
	}
	slices.SortFunc(all, byAge)
	return all
}

// lastLook tells a step that is asked again what it said about an earlier commit of this branch, so
// that it reads only what is new. It is empty when that commit is not in the branch any more.
func (e *Engine) lastLook(ctx context.Context, step StepSpec, cwd, head string) string {
	if len(step.Answers) == 0 || head == "" {
		return ""
	}
	repo, branch := e.repoAndBranch(ctx, cwd)
	if repo == "" || branch == "" {
		return ""
	}
	recs, _ := e.store.List(ctx, domain.Query{Kind: "answer", Filters: map[string]string{"stepId": step.ID, "repo": repo, "branch": branch}})
	// What a person let pass, nobody has read.
	recs = slices.DeleteFunc(recs, func(rec domain.Record) bool { return rec.BoolProp("byPerson") })
	if len(recs) == 0 {
		return ""
	}
	last := slices.MaxFunc(recs, byAge)
	commit := last.StringProp("commit")
	if commit == "" {
		return ""
	}
	if _, err := e.gitOut(ctx, cwd, "merge-base", "--is-ancestor", commit, head); err != nil {
		return ""
	}
	text := fmt.Sprintf("This step looked at the branch %s before. The commit it read last is %s, and it said %s", branch, commit, last.StringProp("answer"))
	if reason := last.StringProp("reason"); reason != "" {
		text += ":\n\n" + inOwnWords(reason)
	}
	if commit == head {
		return text + "\n\nNothing was committed since then."
	}
	return text + fmt.Sprintf("\n\nRead only what changed since then: git diff %s..%s", commit, head)
}

// stepBegin is what a step that remembers began with. It is saved until the step has ended.
type stepBegin struct{ about, state, cwd string }

func beginRef(runID, stepID string) domain.Ref {
	return domain.Ref{Kind: "step_signal", ID: StepSignalID(runID, stepID) + ":begin"}
}

// remembered is what a step gave back before for the same commit or files, if it keeps its answer.
// Otherwise it notes what the step begins with, and the step runs. That is so too when the work was
// sent to it: then somebody wants it to look again.
func (e *Engine) remembered(ctx context.Context, step StepSpec, m RunManifest, sentHere bool) (data any, output string, ok bool) {
	if step.Remember == "" || e.store == nil {
		return nil, "", false
	}
	begin, _, err := e.noteBegin(ctx, step, m)
	if err != nil || begin.state == "" || sentHere {
		return nil, "", false
	}
	old, err := e.newestAnswer(ctx, beginKey(begin))
	if err != nil || old.BoolProp("archived") || passesOrFails(step) && old.StringProp("answer") == saidFailed {
		return nil, "", false
	}
	run, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: m.RunID})
	if err != nil {
		return nil, "", false
	}
	if did, err := panesOf(ctx, e.store, m.RunID, StepsOfRun(ctx, e.store, run), step.NotBy); err != nil || did[old.StringProp("paneId")] {
		return nil, "", false
	}
	said := stepSaid{Answer: old.StringProp("answer"), Reason: old.StringProp("reason"), Commit: old.StringProp("commit"), Handoff: old.StringProp("handoff"), Earlier: old.ID}
	if step.Handoff && said.Handoff == "" {
		return nil, "", false
	}
	if _, still := answerNamed(step, said.Answer); !still && said.Answer != saidPassed {
		return nil, "", false
	}
	output = fmt.Sprintf("It said %s before%s, and nothing changed since.\n\n%s", said.Answer, aboutCommit(said.Commit), old.StringProp("output"))
	return said.fields(), strings.TrimSpace(output), true
}

// newestAnswer is the answer with an ID, or the one that came later for the same.
func (e *Engine) newestAnswer(ctx context.Context, id string) (rec domain.Record, err error) {
	for seen := map[string]bool{"": true}; !seen[id]; id = rec.StringProp("replacedById") {
		seen[id] = true
		if rec, err = e.store.Get(ctx, domain.Ref{Kind: "answer", ID: id}); err != nil {
			return rec, err
		}
	}
	return rec, nil
}

func beginKey(b stepBegin) string {
	sum := sha256.Sum256([]byte(b.about + "\n" + b.state))
	return "answer-" + hex.EncodeToString(sum[:])[:24]
}

// keyFor is the ID under which an answer is found again, or "" when it was remembered itself or it is
// not certain what it was about. holds is false for a command that failed: it is tried again.
func (e *Engine) keyFor(ctx context.Context, step StepSpec, end stepEnd, said stepSaid) (key, state string, holds bool) {
	if step.Remember == "" || said.Earlier != "" {
		return "", "", false
	}
	rec, err := e.store.Get(ctx, beginRef(end.runID, step.ID))
	if err != nil || rec.StringProp("state") == "" {
		return "", "", false
	}
	begin := stepBegin{about: rec.StringProp("about"), state: rec.StringProp("state"), cwd: rec.StringProp("cwd")}
	// An agent answers for the commit that it read, also when there is a newer one by then. What a
	// command read is not certain when something changed meanwhile.
	same := said.Commit == begin.state
	if !strings.EqualFold(step.Kind, "agent") || step.Remember != domain.RememberCommit {
		same = e.workState(ctx, step.Remember, begin.cwd) == begin.state
	}
	if !same {
		return "", "", false
	}
	return beginKey(begin), begin.state, !(passesOrFails(step) && said.Answer == saidFailed)
}

// aboutStep is a checksum of what a step does, and in which folder of the repo. What is new in
// every run is left out, and so is what does not change the work itself, as where the answers lead.
// A field that a step gets later counts by itself.
func (e *Engine) aboutStep(ctx context.Context, step StepSpec, m RunManifest, cwd string) string {
	step.Name, step.PaneID, step.Answers, step.NotBy, step.OnlyWhenSent = "", "", nil, nil, false
	step.LoopBackTo, step.MaxRetries, step.WhenDone, step.AutoFreshRetries, step.SilentAutoRetrySec = "", 0, "", 0, 0
	step.CheckInFields = domain.CheckInFields{}
	text := fmt.Sprintf("%+v in %s", step, e.git(ctx, cwd, "rev-parse", "--show-prefix"))
	for _, own := range []string{m.ArtifactsDir, m.RunID} {
		if own != "" {
			text = strings.ReplaceAll(text, own, "<run>")
		}
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// workState is the commit in a folder, or a checksum of its files. It is empty when that cannot be
// said: outside of git, or for a commit when there are changes that are not in it.
func (e *Engine) workState(ctx context.Context, remember, cwd string) string {
	changes, err := e.gitOut(ctx, cwd, "-c", allUntracked, "status", "--porcelain")
	if err != nil {
		return ""
	}
	clean := strings.TrimSpace(changes) == ""
	if remember == domain.RememberCommit {
		if !clean {
			return ""
		}
		return e.head(ctx, cwd)
	}
	if clean {
		return e.git(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD^{tree}")
	}
	// The files as a commit of all of them would have them, made in a copy of the index.
	tmp, err := os.MkdirTemp("", "mabuchii-files-")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(tmp)
	index := filepath.Join(tmp, "index")
	from := e.git(ctx, cwd, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if was, err := os.Stat(from); err == nil {
		raw, err := os.ReadFile(from)
		// The copy keeps the time of the index. Git reads a file again that is as new as its index, and
		// with a newer copy it would take other words of the same length for the same.
		if err != nil || os.WriteFile(index, raw, 0o600) != nil || os.Chtimes(index, was.ModTime(), was.ModTime()) != nil {
			return ""
		}
	}
	ctx = withIndex(ctx, index)
	if _, err := e.gitOut(ctx, cwd, "add", "-A", "--", ":/"); err != nil {
		return ""
	}
	return e.git(ctx, cwd, "write-tree")
}

func (e *Engine) head(ctx context.Context, cwd string) string {
	return e.git(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD")
}

// repoAndBranch are the same in every worktree of a repo. The branch is empty when none is checked out.
func (e *Engine) repoAndBranch(ctx context.Context, cwd string) (repo, branch string) {
	return e.git(ctx, cwd, "rev-parse", "--path-format=absolute", "--git-common-dir"), e.git(ctx, cwd, "symbolic-ref", "--quiet", "--short", "HEAD")
}

// git is what git prints, or nothing when it fails.
func (e *Engine) git(ctx context.Context, cwd string, args ...string) string {
	out, err := e.gitOut(ctx, cwd, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (e *Engine) gitOut(ctx context.Context, cwd string, args ...string) (string, error) {
	e.mu.Lock()
	runner := e.gitRunner
	e.mu.Unlock()
	if runner == nil {
		runner = defaultGitRunner
	}
	return runner(ctx, cwd, args...)
}

// checkSteps refuses what no run can obey, before one is made.
func checkSteps(steps []StepSpec) error {
	for i, s := range steps {
		if s = normalizeStepSpec(s, i); len(s.Answers) > 0 && steps[i].ID == "" {
			return fmt.Errorf("the step %q has answers, so it needs an ID", s.Name)
		}
		if s.Remember != "" && s.Remember != domain.RememberCommit && s.Remember != domain.RememberFiles {
			return fmt.Errorf("the step %q remembers %q: it can be %s or %s", s.Name, s.Remember, domain.RememberCommit, domain.RememberFiles)
		}
		if s.WhenDone != "" && s.WhenDone != domain.WhenDoneKeep && s.WhenDone != domain.WhenDoneStop {
			return fmt.Errorf("the step %q has whenDone %q: it can be %s or %s", s.Name, s.WhenDone, domain.WhenDoneKeep, domain.WhenDoneStop)
		}
		if s.Handoff && !strings.EqualFold(s.Kind, "agent") {
			return fmt.Errorf("the step %q asks for a handoff, and only an agent can write one", s.Name)
		}
		for _, name := range slices.Sorted(maps.Keys(s.Answers)) {
			if err := checkWay(steps, i, s, name); err != nil {
				return fmt.Errorf("the answer %q of the step %q: %w", name, s.Name, err)
			}
		}
	}
	return nil
}

func checkWay(steps []StepSpec, at int, step StepSpec, name string) error {
	way := step.Answers[name]
	if name == "" || name != strings.TrimSpace(name) || strings.Contains(name, ":") {
		return errors.New("it needs a name without spaces around it and without a colon")
	}
	onlyTwo := strings.EqualFold(step.Kind, "shell") || strings.EqualFold(step.Kind, "gate") && !asksPerson(step)
	if onlyTwo && name != saidPassed && name != saidFailed {
		return fmt.Errorf("this step can only say %s or %s", saidPassed, saidFailed)
	}
	for _, to := range []string{way.To, way.Then} {
		if to != "" && to != domain.AnswerEnd && findStep(steps, to) < 0 {
			return fmt.Errorf("it leads to %q, and there is no such step in this pipeline", to)
		}
	}
	switch way.Go {
	case domain.AnswerEnd:
	case domain.AnswerOn:
		if way.To != "" && findStep(steps, way.To) <= at {
			return fmt.Errorf("it goes on to %q, which does not come after it: use %s", way.To, domain.AnswerBack)
		}
	case domain.AnswerBack:
		if findStep(steps, way.To) < 0 {
			return errors.New("it goes back, and does not say to which step")
		}
	default:
		return fmt.Errorf("go is %q: it can be %s, %s or %s", way.Go, domain.AnswerOn, domain.AnswerBack, domain.AnswerEnd)
	}
	return nil
}
