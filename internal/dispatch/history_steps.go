package dispatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/sysmon"
)

const (
	stepsLookEvery   = 24 * time.Hour // while the owner did not say yes
	stepsRemoveEvery = 6 * time.Hour
	stepsRunsShown   = 5
	stepsPause       = 50 * time.Millisecond // between two pieces, for those who want to save
)

// errStepsNotAllowed ends a run when the owner's yes is not there, or is not for this rule.
var errStepsNotAllowed = errors.New("old steps stay in the history until the owner says yes on the System page")

// stepsConsent is what a yes to the rule says.
func stepsConsent(rule store.StepRule) sysmon.Consent {
	return sysmon.Consent{Title: "Old steps in the history", Part: domain.PartDisk, Print: rule.Name(), Since: time.Now(), Commands: []sysmon.Command{{When: fmt.Sprintf("After %d days", rule.Days()), Text: rule.Of()}}}
}

// stepsYes is the owner's yes, and whether it is for the rule as it is now.
func (d *Dispatcher) stepsYes(rule store.StepRule) (yes sysmon.Consent, said, counts bool) {
	yes, said = d.system.consents()[domain.HistoryStepsRow]
	return yes, said, said && rule.Off() == "" && yes.Same(stepsConsent(rule))
}

// stepsRow is the row of the System page: what could go, or when it last ran and what it removed.
func (d *Dispatcher) stepsRow(ctx context.Context) (domain.SystemRow, error) {
	rule, err := d.store.StepRule(ctx)
	if err != nil {
		return domain.SystemRow{}, err
	}
	yes, said, counts := d.stepsYes(rule)
	row := domain.SystemRow{
		ID: domain.HistoryStepsRow, Source: domain.SystemBright, Part: domain.PartDisk, Name: "Old steps in the history", Group: "bright", Safety: domain.SystemCareful,
		Purpose: fmt.Sprintf("Unfinished answers, older than %d days", rule.Days()),
		Loses:   "Removed entries never come back. The file of the database does not get smaller: Bright uses the room again",
	}
	runs, err := d.store.StepRuns(ctx, true, stepsRunsShown)
	if err != nil {
		return row, err
	}
	looks, err := d.store.StepRuns(ctx, false, 1)
	if err != nil {
		return row, err
	}
	switch {
	case rule.Off() != "":
		row.Belongs, row.Reason = "off", rule.Off()
	case counts:
		row.Belongs = "allowed " + yes.Since.Local().Format("2006-01-02")
		row.Reason = "You said yes on " + stepsTime(yes.Since) + ". It starts in a few minutes"
		if len(runs) > 0 && runs[0].Started.After(yes.Since) {
			row.Reason, row.Measured = "It last ran "+stepsRan(runs[0]), runs[0].Started
		}
	default:
		row.Belongs, row.Verbs = "not allowed yet", []string{domain.SystemAllow}
		row.Reason = "Nothing is removed before you saw what goes and said yes"
		if said {
			row.Belongs, row.Reason = "not allowed any more", "The rule changed since your yes of "+stepsTime(yes.Since)+", so nothing is removed"
		}
		if len(looks) > 0 && looks[0].Rule == rule.Name() {
			row.Bytes, row.Measured = looks[0].Bytes, looks[0].Started
			row.Reason = fmt.Sprintf("%d entries can go. %s", looks[0].Entries, row.Reason)
		}
	}
	if said {
		row.Verbs = append(row.Verbs, domain.SystemRevoke)
	}
	if len(runs) == 0 {
		return row, nil
	}
	entries, bytes, err := d.store.StepsRemoved(ctx)
	if err != nil {
		return row, err
	}
	row.Reason += fmt.Sprintf(". Removed so far: %d entries, %s", entries, domain.SystemSize(bytes))
	for i, run := range runs {
		row.Children = append(row.Children, domain.SystemRow{
			ID: fmt.Sprintf("%s/%d", row.ID, i), Source: row.Source, Part: row.Part, Name: stepsTime(run.Started), Purpose: fmt.Sprintf("%d entries removed", run.Entries), Group: row.Group,
			Belongs: domain.SystemSize(run.Bytes), Safety: row.Safety, Reason: "It ran " + stepsRan(run) + ". The rule was: " + run.Rule,
		})
	}
	return row, nil
}

func stepsTime(t time.Time) string { return t.Local().Format("2 Jan 2006 15:04") }

func stepsRan(run store.StepRun) string {
	text := fmt.Sprintf("on %s and removed %d entries, %s", stepsTime(run.Started), run.Entries, domain.SystemSize(run.Bytes))
	if run.Ended.IsZero() {
		text += ". It has not ended yet, and goes on later if it was cut off"
	}
	return text
}

// planSteps looks through the history again, so that the question is about what is there now.
func (d *Dispatcher) planSteps(ctx context.Context, ask domain.SystemAsk) (domain.SystemPlan, error) {
	rule, err := d.store.StepRule(ctx)
	if err != nil {
		return domain.SystemPlan{}, err
	}
	row, err := d.stepsRow(ctx)
	if err != nil {
		return domain.SystemPlan{}, err
	}
	if !row.Offers(ask.Verb) {
		return domain.SystemPlan{}, fmt.Errorf("%s: %s", row.Name, row.Reason)
	}
	plan := domain.SystemPlan{Ask: ask, Row: row, Command: rule.Name(), Head: row.Purpose}
	if ask.Verb == domain.SystemRevoke {
		plan.Title, plan.Text = "Keep all steps in the history from now on?", "Bright removes nothing from the history any more, until you say yes again. What was removed does not come back."
		return plan, nil
	}
	found, err := d.lookForSteps(ctx, rule)
	if err != nil {
		return plan, err
	}
	plan.Title, plan.Bytes = "Remove old steps from the history?", found.Bytes
	plan.Text = found.Table() + "\nThey are saved again and again while an answer is written. First and last entries, finished answers and changes of anything else stay.\n" +
		"This cannot be undone. After your yes it goes on by itself, a few times a day. Take it back here with t."
	return plan, nil
}

// lookForSteps counts what would go, and keeps the answer for the page.
func (d *Dispatcher) lookForSteps(ctx context.Context, rule store.StepRule) (domain.HistorySteps, error) {
	now := time.Now()
	found, err := d.store.LookForSteps(ctx, rule, now)
	if err != nil || rule.Off() != "" {
		return found, err
	}
	return found, d.store.RememberSteps(ctx, found, now)
}

// doSteps keeps the owner's yes or takes it away. The daemon does the rest.
func (d *Dispatcher) doSteps(ctx context.Context, agreed domain.SystemPlan) (domain.SystemDone, error) {
	if agreed.Ask.Verb == domain.SystemRevoke {
		return domain.SystemDone{Text: "Nothing is removed from the history any more"}, d.system.say(domain.HistoryStepsRow, nil)
	}
	rule, err := d.store.StepRule(ctx)
	if err != nil {
		return domain.SystemDone{}, err
	}
	if rule.Off() != "" || rule.Name() != agreed.Command {
		return domain.SystemDone{}, errors.New("the rule was changed since the question, so nothing was done. Look again")
	}
	yes := stepsConsent(rule)
	return domain.SystemDone{Text: "Old steps go from the history now, in small pieces"}, d.system.say(domain.HistoryStepsRow, &yes)
}

// TidyHistory removes old steps when the owner said yes and it is time. Without the yes it only
// counts them, so that the System page can say what would go.
func (d *Dispatcher) TidyHistory(ctx context.Context) error {
	rule, err := d.store.StepRule(ctx)
	if err != nil || rule.Off() != "" {
		return err
	}
	yes, _, counts := d.stepsYes(rule)
	last, err := d.store.StepRuns(ctx, counts, 1)
	if err != nil {
		return err
	}
	every := stepsLookEvery
	if counts {
		every = stepsRemoveEvery
	}
	if len(last) > 0 && last[0].Rule == rule.Name() && !last[0].Ended.IsZero() && time.Since(last[0].Started) < every && !(counts && last[0].Started.Before(yes.Since)) {
		return nil
	}
	if !counts {
		_, err = d.lookForSteps(ctx, rule)
		return err
	}
	_, err = d.store.RemoveSteps(ctx, rule, time.Now(), func(ctx context.Context) error { return d.stepsMay(ctx, rule.Name()) })
	if errors.Is(err, errStepsNotAllowed) {
		return nil // taken back or changed while it ran
	}
	return err
}

// stepsMay is asked before each piece: the yes and the settings still have to be there, and be
// about the rule that the run started with. A yes to another rule starts another run.
func (d *Dispatcher) stepsMay(ctx context.Context, started string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(stepsPause):
	}
	rule, err := d.store.StepRule(ctx)
	if err != nil {
		return err
	}
	if _, _, counts := d.stepsYes(rule); !counts || rule.Name() != started {
		return errStepsNotAllowed
	}
	return nil
}

// showSteps answers what would go. Nothing is removed.
func (d *Dispatcher) showSteps(ctx context.Context, actionID string) (Result, error) {
	rule, err := d.store.StepRule(ctx)
	if err != nil {
		return Result{}, err
	}
	found, err := d.lookForSteps(ctx, rule)
	if err != nil {
		return Result{}, err
	}
	text := found.Off
	if text == "" {
		text = fmt.Sprintf("%d old steps could go, %s. Nothing was removed", found.Entries, domain.SystemSize(found.Bytes))
	}
	return Result{ActionID: actionID, Message: text, Data: found}, nil
}
