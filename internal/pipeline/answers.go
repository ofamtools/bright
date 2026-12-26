package pipeline

import (
	"context"
	"fmt"
	"strconv"

	"bright/internal/domain"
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
	say    string //
	reason string // what the step that comes next has to know
	why    error  // with to -1
}

// nextStep says which step comes after one that ended. It is the only place that decides it.
func (e *Engine) nextStep(_ context.Context, end stepEnd) stepNext {
	if end.err == nil {
		return stepNext{to: end.at + 1}
	}
	to, retry, limit, ok := tryStepLoopBack(end.steps, end.at, end.err, end.memory, end.logs, end.manifest)
	if !ok {
		return stepNext{to: -1, why: end.err}
	}
	return stepNext{to: to, back: true, say: fmt.Sprintf("Looping back from %s to %s (retry %d/%d)", normalizeStepSpec(end.steps[end.at], end.at).Name, end.steps[to].Name, retry, limit)}
}

// remembered is the output that a step gave before for the same commit or files, if it keeps it.
func (e *Engine) remembered(_ context.Context, _ StepSpec, _ RunManifest) (output string, ok bool) {
	return "", false
}

// answersNotBuilt refuses the fields of a step that nothing obeys yet, instead of running without them.
func answersNotBuilt(steps []StepSpec) error {
	for i, s := range steps {
		name := normalizeStepSpec(s, i).Name
		switch {
		case len(s.Answers) > 0:
			return domain.NotBuilt("the field answers of the step " + strconv.Quote(name))
		case len(s.NotBy) > 0:
			return domain.NotBuilt("the field notBy of the step " + strconv.Quote(name))
		case s.Remember != "":
			return domain.NotBuilt("the field remember of the step " + strconv.Quote(name))
		case s.OnlyWhenSent:
			return domain.NotBuilt("the field onlyWhenSent of the step " + strconv.Quote(name))
		case s.PaneID != "":
			return domain.NotBuilt("the field paneId of the step " + strconv.Quote(name))
		}
	}
	return nil
}
