package pipeline

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// planCheckIns notes that an agent has a step now. From then on what stands next to the panes asks
// it how it goes, also after a restart, until the step has ended.
func (e *Engine) planCheckIns(ctx context.Context, runID, stepID, paneID, token string) {
	if e.store == nil || token == "" {
		return
	}
	run, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
	if err != nil {
		return
	}
	_, _ = PlanCheckIn(ctx, e.store, StepNow(ctx, e.store, run, stepID), CheckInPlan{
		RunID: runID, TaskID: run.StringProp("taskId"), PaneID: paneID, Token: token, Number: 1, Started: time.Now(), Since: time.Now(),
	})
}

// CheckInPlan is which agent has a step since when, and after which time it is asked next.
type CheckInPlan struct {
	RunID, TaskID, PaneID, Token string
	Number                       int
	Started, Since               time.Time
	RestFrom, RestUntil          time.Time // the owner let the agent go on from then until then
	Slept                        domain.Sleeps
}

// PlanCheckIn writes down the next question for an agent. Planning the same one twice makes one.
func PlanCheckIn(ctx context.Context, st *store.Store, step StepSpec, p CheckInPlan) (domain.Record, error) {
	ref := domain.Ref{Kind: "check_in", ID: fmt.Sprintf("check-%s-%d", p.Token, p.Number)}
	if rec, err := st.Get(ctx, ref); err == nil {
		return rec, nil
	}
	props := map[string]any{
		"title": fmt.Sprintf("%s: check-in %d", step.Name, p.Number), "state": domain.CheckInPlanned, "number": p.Number,
		"runId": p.RunID, "stepId": step.ID, "paneId": p.PaneID, "taskId": p.TaskID, "token": p.Token,
		"startedAt": stamp(p.Started),
	}
	if !p.RestFrom.IsZero() {
		props["restFrom"] = stamp(p.RestFrom)
	}
	if !p.RestUntil.IsZero() {
		props["restUntil"] = stamp(p.RestUntil)
	}
	if len(p.Slept) > 0 {
		props["slept"] = p.Slept
	}
	maps.Copy(props, NextCheckIn(step, p.Started, p.Since, p.RestUntil, p.Slept))
	return st.Create(store.Automatic(ctx), ref.Kind, ref.ID, props)
}

// NextCheckIn is what a planned check-in says about the first question after since, or about the
// one that stands at the end of the rest that the owner gave the agent. Time in which the computer
// slept does not count.
func NextCheckIn(step StepSpec, started, since, restUntil time.Time, slept domain.Sleeps) map[string]any {
	next := step.Next(slept.Awake(started.Truncate(time.Second), since.Truncate(time.Second)))
	at := slept.After(started, next.After)
	if next.After > 0 && restUntil.After(at) {
		at = restUntil
		if last, ok := step.Last(slept.Awake(started, restUntil)); ok {
			next = last
		}
	}
	due := stamp(at)
	if step.NoCheckIns || next.After == 0 {
		due = ""
	}
	return map[string]any{"since": stamp(since), "dueAt": due, "text": next.Text, "wantsAnswer": next.Long, "asksIfStuck": next.Stuck}
}

// stamp leaves out what is smaller than a second, always in the same way, so that a question that
// was asked is not the next one again.
func stamp(at time.Time) string { return at.UTC().Truncate(time.Second).Format(time.RFC3339) }

// StepNow is a step of a run as it is now, so that a change of its check-ins counts at once. One that
// is nowhere any more has only its ID.
func StepNow(ctx context.Context, st *store.Store, run domain.Record, stepID string) StepSpec {
	if rec, err := st.Get(ctx, domain.Ref{Kind: "step", ID: stepID}); err == nil {
		return StepSpecs([]domain.Record{rec})[0]
	}
	pipe, _ := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")})
	for _, steps := range [][]StepSpec{ParseSteps(pipe), ParseSteps(run)} {
		if i := slices.IndexFunc(steps, func(s StepSpec) bool { return s.ID == stepID }); i >= 0 {
			return normalizeStepSpec(steps[i], i)
		}
	}
	return StepSpec{ID: stepID, Name: stepID}
}

// RunOfAgent is the run in which the agent with this token has a step now, also when that run goes on
// under another ID after a restart. It is false when the agent does not have the step any more: the
// run has ended, another agent got the step, or it was said to be done.
func RunOfAgent(ctx context.Context, st *store.Store, runID, stepID, token string) (domain.Record, bool, error) {
	run, err := st.RunNow(ctx, runID)
	if errors.Is(err, store.ErrNotFound) {
		return run, false, nil
	}
	if err != nil {
		return run, false, err
	}
	logs := ParseStepLogs(run)
	i := slices.IndexFunc(logs, func(l StepResult) bool { return l.ID == stepID })
	if domain.RunEnded(run) || i < 0 || logs[i].Token != token || logs[i].Status != "running" && logs[i].Status != "needs_input" {
		return run, false, nil
	}
	// The agent can say that it is done under each ID that the run had.
	for _, id := range []string{runID, run.ID, run.StringProp("goesOnFrom")} {
		said, err := st.Get(ctx, domain.Ref{Kind: "step_signal", ID: StepSignalID(id, stepID)})
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return run, false, err
		}
		if err == nil && said.StringProp("token") == token {
			return run, false, nil
		}
	}
	return run, true, nil
}

// CheckInMessage is what the agent reads: the question of the step, and the command that answers it.
// The command has every value in it, because a pane that was open before does not have them.
func CheckInMessage(step StepSpec, plan domain.Record) string {
	ids := fmt.Sprintf(" --runId %q --stepId %q --paneId %q --token %s",
		plan.StringProp("runId"), step.ID, plan.StringProp("paneId"), plan.StringProp("token"))
	text := plan.StringProp("text")
	if !plan.BoolProp("wantsAnswer") {
		end := " --summary \"<summary>\""
		if len(step.Answers) > 0 {
			end = " --answer \"<one of: " + strings.Join(slices.Sorted(maps.Keys(step.Answers)), ", ") + ">\" --reason \"<why>\""
		}
		return text + "\n\nTo hand it in:\n  bright pipeline complete_step" + ids + end + handoffPart(step)
	}
	command := "\n  bright check_in answer" + ids +
		" --doing \"<what you do now>\" --holdup \"<what holds it up, or nothing>\" --left \"<what is still to do>\""
	if !plan.BoolProp("asksIfStuck") {
		return text + "\n\nAnswer with this command, a text here is not read:" + command +
			"\nAdd --stuck if you cannot go on or need something from the owner. Then keep going."
	}
	return text + "\n\nIf you are stuck, send a stuck status now with Bright's MCP tool check_in.answer: " +
		fmt.Sprintf(`{"stuck": true, "doing": "<what you do now>", "holdup": "<what you need>", "left": "<what is still to do>", "runId": %q, "stepId": %q, "paneId": %q, "token": %q}`,
			plan.StringProp("runId"), step.ID, plan.StringProp("paneId"), plan.StringProp("token")) +
		"\nIf you are not stuck, answer the same way without stuck: what is left." +
		"\nWithout MCP, use this command, with --stuck if you are stuck:" + command +
		"\nA text here is not read. After that go on with your work. When you are done, hand it in as usual."
}
