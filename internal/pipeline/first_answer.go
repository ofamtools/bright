package pipeline

import (
	"context"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// StepWord is with what an agent wants to end its step.
type StepWord struct{ Token, Status, Answer, Reason, Handoff string }

// SaidAlready refuses a second answer for a step: the first one counts. The same once more is no
// error, and the record of the first is given back then. A step that no agent has yet takes any.
func SaidAlready(ctx context.Context, st *store.Store, run domain.Record, log StepResult, word StepWord) (domain.Record, error) {
	if log.Token == "" {
		return domain.Record{}, nil
	}
	first, there, err := saidBy(ctx, st, run.ID, log)
	if err != nil {
		return domain.Record{}, fmt.Errorf("what was said before cannot be read, say it once more: %w", err)
	}
	const counts = "the first answer counts, and only the owner can stop the run: tell them what is wrong"
	if there {
		wait := agentWait{token: log.Token, strict: true}
		steps := StepsOfRun(ctx, st, run)
		if i := findStep(steps, log.ID); i >= 0 {
			wait.step = steps[i]
		}
		if _, ends := signalled(wait, first); ends {
			before := StepWord{log.Token, first.StringProp("status"), first.StringProp("answer"), first.StringProp("reason"), first.StringProp("handoff")}
			if before == word {
				return first, nil
			}
			return domain.Record{}, fmt.Errorf("the step %q has ended already, with %s: %s", log.Name, orStatus(before), counts)
		}
	}
	if log.Status != "running" && log.Status != "needs_input" {
		return domain.Record{}, fmt.Errorf("the step %q does not wait any more, it is %s: %s", log.Name, log.Status, counts)
	}
	return domain.Record{}, nil
}

func orStatus(word StepWord) string {
	if word.Answer != "" {
		return word.Answer
	}
	return word.Status
}
