package pipeline

import (
	"context"
	"fmt"
	"strings"
)

// gateStep waits for a person, or looks for a text in the output before it.
func (e *Engine) gateStep(ctx context.Context, step StepSpec, lastOutput string, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	want := strings.TrimSpace(step.Expect)
	if want == "" || strings.EqualFold(want, "APPROVE") {
		// Interactive approval / QA checklist gate: block serially until approved or cancelled.
		if onProgress != nil {
			onProgress("needs_input", "", "", "Waiting for QA approval — press a (approve) or x (cancel)", step.Prompt)
		}
		select {
		case note := <-advanceCh:
			if strings.TrimSpace(note) == "" {
				return "Approved by reviewer", "Approved by reviewer", nil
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
