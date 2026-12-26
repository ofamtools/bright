package pipeline

import (
	"context"
	"fmt"
	"strings"
)

// asksPerson reports whether a gate waits for a person.
func asksPerson(step StepSpec) bool {
	want := strings.TrimSpace(step.Expect)
	return want == "" || strings.EqualFold(want, "APPROVE")
}

// gateStep waits for a person, or looks for a text in the output before it.
func (e *Engine) gateStep(ctx context.Context, step StepSpec, lastOutput string, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	want := strings.TrimSpace(step.Expect)
	if asksPerson(step) {
		// Interactive approval / QA checklist gate: block serially until approved or cancelled.
		e.hears(advanceCh)
		defer e.deaf(advanceCh)
		if onProgress != nil {
			onProgress("needs_input", "", "", "Waiting for QA approval — press a (approve) or x (cancel)", step.Prompt)
		}
		if len(step.Answers) > 0 {
			return answeredGate(ctx, step, advanceCh, onProgress)
		}
		select {
		case note := <-advanceCh:
			if strings.TrimSpace(note) == "" {
				return "Approved", "Approved", nil
			}
			msg := "Approved: " + note
			return msg, msg, nil
		case <-ctx.Done():
			return "Gate cancelled", "Gate cancelled", ctx.Err()
		}
	}
	if !strings.Contains(strings.ToLower(lastOutput), strings.ToLower(want)) {
		return lastOutput, lastOutput, fmt.Errorf("gate failed: expected %q in prior output", want)
	}
	msg := fmt.Sprintf("gate matched %q", want)
	return msg, msg, nil
}

// answeredGate waits until a person gives one of the answers of the step. Only to let it go on
// counts as passed when none is named for that.
func answeredGate(ctx context.Context, step StepSpec, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	for {
		if onProgress != nil {
			onProgress("needs_input", "", "", "Waiting for you: "+howPersonAnswers(step), step.Prompt)
		}
		select {
		case note := <-advanceCh:
			said, ok := personSays(step, note)
			if !ok && said.Answer == "" {
				said.Answer, ok = saidPassed, true
			}
			if ok {
				return said.fields(), said.text(""), nil
			}
		case <-ctx.Done():
			return "Gate cancelled", "Gate cancelled", ctx.Err()
		}
	}
}
