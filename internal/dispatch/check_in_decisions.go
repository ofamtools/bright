package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// stepNews is what the owner has to hear about the agent of a step.
type stepNews struct {
	about       domain.Record // the check-in that it comes from
	run         domain.Record
	step        pipeline.StepSpec
	now         time.Time
	title, text string
	mark        map[string]any // goes on the check-in as well
}

// tellOfSilence tells the owner once about a question that got no answer in time.
func (k *checkInKeeper) tellOfSilence(ctx context.Context, run domain.Record, step pipeline.StepSpec, silent domain.Record, rest, now time.Time, slept domain.Sleeps) {
	asked := domain.CheckInTime(silent, "askedAt")
	busy, could := notReadYet(silent), asked
	if at := domain.CheckInTime(silent, "freeAt"); at.After(could) {
		could = at
	}
	if silent.ID == "" || asked.Before(rest) || slept.Awake(could, now) < step.AnswerWithin(silent.BoolProp("asksIfStuck")) {
		return
	}
	if open, is, err := k.d.stepDecision(ctx, silent.StringProp("token")); err != nil || is && (busy || !silent.BoolProp("toldBusy") || open.ID != silent.StringProp("decisionId")) {
		return // what the agent said itself counts more
	}
	news := stepNews{about: silent, run: run, step: step, now: now, mark: map[string]any{"toldBusy": busy},
		title: step.Name + ": its agent does not answer",
		text:  fmt.Sprintf("Mabuchii asked at %s: %s\n\nThe agent got it and said nothing.", asked.Local().Format("15:04"), silent.StringProp("text"))}
	switch {
	case busy:
		news.title = step.Name + ": its agent is busy, has not read it yet"
		news.text = fmt.Sprintf("Mabuchii asked at %s, while the agent worked: %s\n\nIt reads that at its next pause, and it had none yet.", asked.Local().Format("15:04"), silent.StringProp("text"))
	case could != asked:
		news.text = fmt.Sprintf("Mabuchii asked at %s, while the agent worked: %s\n\nIt had a break at %s and said nothing.", asked.Local().Format("15:04"), silent.StringProp("text"), could.Local().Format("15:04"))
	}
	_ = k.d.tellOwnerAboutStep(ctx, news)
}

// tellNotAsked tells the owner about an agent that works without a break and cannot be asked. That
// comes once for each step.
func (k *checkInKeeper) tellNotAsked(ctx context.Context, run domain.Record, step pipeline.StepSpec, past []domain.Record, waits domain.Record, pane mux.PaneInfo, now time.Time, slept domain.Sleeps) {
	if !waits.BoolProp("wantsAnswer") || pane.Status == "needs_input" || k.desk.Asking(pane.ID) ||
		slices.ContainsFunc(past, func(rec domain.Record) bool { return rec.BoolProp("notAsked") }) {
		return
	}
	why := "Its program does not keep what is typed while it works, so Mabuchii typed nothing."
	if k.d.keepsTyping(ctx, pane) {
		if slept.Awake(domain.CheckInTime(waits, "dueAt"), now) < step.AnswerWithin(waits.BoolProp("asksIfStuck")) {
			return // its box can be empty soon
		}
		message, _ := k.store.Get(ctx, domain.Ref{Kind: "message", ID: waits.StringProp("messageId")})
		why = "Mabuchii typed nothing: " + cmp.Or(message.StringProp("note"), "the question still waits") + "."
	}
	if _, open, err := k.d.stepDecision(ctx, waits.StringProp("token")); err != nil || open {
		return
	}
	_ = k.d.tellOwnerAboutStep(ctx, stepNews{about: waits, run: run, step: step, now: now,
		title: step.Name + ": its agent is busy and could not be asked",
		text: fmt.Sprintf("It has been busy for %s without a break and could not be asked: %s\n\n%s This goes away when the agent is free and gets the question.",
			minutesLong(slept.Awake(k.busySince(past, waits), now)), waits.StringProp("text"), why),
		mark: map[string]any{"notAsked": true, "note": "It worked without a break and could not be asked"},
	})
}

// busySince is when the agent was last seen free. After a restart nobody has seen that, but a
// question that still waits has waited all the time.
func (k *checkInKeeper) busySince(past []domain.Record, waits domain.Record) time.Time {
	since := k.free[waits.StringProp("token")]
	for _, rec := range slices.Backward(past) {
		switch {
		case rec.StringProp("state") == domain.CheckInPlanned:
			continue
		case rec.ID != waits.ID && rec.StringProp("note") != laterQuestion:
			return since
		}
		if due := domain.CheckInTime(rec, "dueAt"); !due.IsZero() && due.Before(since) {
			since = due
		}
	}
	return since
}

func minutesLong(d time.Duration) string {
	n := int(d.Round(time.Minute).Minutes())
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}

// stepDecision is what the owner was asked about this agent on its step and has not answered yet.
func (d *Dispatcher) stepDecision(ctx context.Context, token string) (domain.Record, bool, error) {
	past, err := d.store.CheckInsOf(ctx, token)
	for _, rec := range past {
		if id := rec.StringProp("decisionId"); id != "" {
			if asked, err := d.store.Get(ctx, domain.Ref{Kind: "decision", ID: id}); err == nil && domain.NeedsAnswer(asked) {
				return asked, true, nil
			}
		}
	}
	return domain.Record{}, false, err
}

// tellOwnerAboutStep makes a decision for the owner, because that is what the owner sees on every
// page. There is one at a time for each step, and later news bring it up to date.
func (d *Dispatcher) tellOwnerAboutStep(ctx context.Context, news stepNews) error {
	started := domain.CheckInTime(news.about, "startedAt")
	details := fmt.Sprintf("%s\n\nThe step has been running for %s, since %s, in the run “%s”.\n\n"+
		"- **%s**: Mabuchii asks nothing for %s.\n- **%s**: put your words in your notes. Or answer in your own words, they go to the agent as well.\n"+
		"- **%s**: this one is stopped, and a new one starts the step again. In a pane that you opened it is told to leave the step, and may end its turn first. The new one gets what this one said last, and your notes.\n- **%s**: you see what it does.",
		news.text, minutesLong(news.now.Sub(started)), started.Local().Format("15:04"), news.run.Title(),
		domain.StepGoesOn, minutesLong(news.step.Rest()), domain.StepGetsText, domain.StepFreshAgent, domain.StepPaneOpens)
	asked, open, err := d.stepDecision(ctx, news.about.StringProp("token"))
	if err != nil {
		return err
	}
	if open {
		_, err = d.store.Patch(ctx, asked.Ref(), map[string]any{"title": news.title, "details": details})
	} else {
		var res Result
		res, err = d.Execute(domain.WithOrigin(ctx, "Mabuchii"), "decision.ask", map[string]any{
			"title": news.title, "details": details, "paneId": news.about.StringProp("paneId"), "taskId": news.about.StringProp("taskId"),
			"choices": []any{domain.StepGoesOn, domain.StepGetsText, domain.StepFreshAgent, domain.StepPaneOpens},
			"runId":   news.run.ID, "queueEntryId": d.entryOfRun(ctx, news.run),
		})
		asked, _ = res.Data.(domain.Record)
	}
	if err != nil {
		return err
	}
	mark := map[string]any{"decisionId": asked.ID}
	for name, value := range news.mark {
		mark[name] = value
	}
	_, err = d.store.Patch(store.Automatic(ctx), news.about.Ref(), mark)
	return err
}

// settleStepDecision closes what the owner has no need to answer any more.
func (d *Dispatcher) settleStepDecision(ctx context.Context, token string) error {
	asked, open, err := d.stepDecision(ctx, token)
	if err != nil || !open {
		return err
	}
	_, err = d.Execute(domain.WithOrigin(ctx, "Mabuchii"), "decision.dismiss", map[string]any{"id": asked.ID})
	return err
}

// settleNotAsked closes the news that an agent could not be asked, now that this check-in went out.
// News that the agent is stuck or silent stay.
func (d *Dispatcher) settleNotAsked(ctx context.Context, sent domain.Record) {
	token := sent.StringProp("token")
	asked, open, err := d.stepDecision(ctx, token)
	if err != nil || !open {
		return
	}
	past, err := d.store.CheckInsOf(ctx, token)
	if err != nil || slices.ContainsFunc(past, func(rec domain.Record) bool {
		wentOut := rec.ID != sent.ID && rec.StringProp("state") != domain.CheckInDropped
		return rec.StringProp("decisionId") == asked.ID && (wentOut || !rec.BoolProp("notAsked"))
	}) {
		return
	}
	_ = d.settleStepDecision(ctx, token)
}

// letStepGoOn gives the agent of a step a rest from questions, and closes what the owner was asked.
func (d *Dispatcher) letStepGoOn(ctx context.Context, runID, stepID string) (Result, error) {
	open, err := d.store.OpenCheckIns(ctx)
	if err != nil {
		return Result{}, err
	}
	var plan, waits domain.Record
	for _, rec := range open {
		switch {
		case rec.StringProp("runId") != runID || rec.StringProp("stepId") != stepID:
		case rec.StringProp("state") == domain.CheckInWaiting:
			waits = rec
		default:
			plan = rec
		}
	}
	if plan.ID == "" {
		return Result{}, fmt.Errorf("no agent has the step %s of the run %s now", stepID, runID)
	}
	run, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
	if err != nil {
		return Result{}, err
	}
	rest := pipeline.StepNow(ctx, d.store, run, stepID).Rest()
	from := time.Now().UTC().Truncate(time.Second)
	plan, err = d.store.Patch(store.Automatic(ctx), plan.Ref(), map[string]any{
		"restFrom":  from.Format(time.RFC3339),
		"restUntil": from.Add(rest).Format(time.RFC3339),
	})
	if err != nil {
		return Result{}, err
	}
	d.takeBackMessage(ctx, waits.StringProp("messageId"))
	return Result{ActionID: "check_in.go_on", Message: "It goes on. Mabuchii asks nothing for " + minutesLong(rest), Done: plan},
		d.settleStepDecision(ctx, plan.StringProp("token"))
}

// giveToFreshAgent has the step done by a new agent, and closes what the owner was asked about the
// old one.
func (d *Dispatcher) giveToFreshAgent(ctx context.Context, runID, stepID, note string) (Result, error) {
	engine, can := d.pipeline.(pipeline.Renewer)
	if !can {
		return Result{}, errors.New("a step gets a fresh agent only where Mabuchii runs it: start the daemon")
	}
	run, err := d.store.RunNow(ctx, runID)
	if err != nil {
		return Result{}, err
	}
	old := ""
	for _, log := range pipeline.ParseStepLogs(run) {
		if log.ID == stepID {
			old = log.Token
		}
	}
	if err := engine.FreshAgent(run.ID, stepID, note); err != nil {
		return Result{}, err
	}
	return Result{ActionID: "check_in.fresh_agent", Message: "A fresh agent starts the step again, as soon as the old one is out of the way", Done: map[string]any{"runId": run.ID, "stepId": stepID}},
		d.settleStepDecision(ctx, old)
}

// entryOfRun is what waits in a queue for this run, or "", also when that was deleted.
func (d *Dispatcher) entryOfRun(ctx context.Context, run domain.Record) string {
	values, _ := run.Props["values"].(map[string]any)
	id, _ := values["entryId"].(string)
	if _, err := d.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id}); id == "" || err != nil {
		return ""
	}
	return id
}

var errWordsMissing = errors.New("put what the agent shall read in your notes, or answer in your own words")

// answersMabuchii does what the owner chose, when it was Mabuchii itself that asked.
func (d *Dispatcher) answersMabuchii(ctx context.Context, asked domain.Record) (handled bool, message string, err error) {
	if handled, message, err = d.answersStep(ctx, asked); handled {
		return handled, message, err
	}
	return d.answersMainFolder(ctx, asked)
}

// stillAsked opens a decision again, because nothing came of the answer.
func (d *Dispatcher) stillAsked(ctx context.Context, asked domain.Record, why error) error {
	_, err := d.store.Patch(ctx, asked.Ref(), map[string]any{"status": "open", "answer": nil, domain.PickedProp: nil})
	return errors.Join(why, err)
}

// answersStep does what the owner chose for a step that takes too long. Any other answer goes to the
// agent, as with every decision.
func (d *Dispatcher) answersStep(ctx context.Context, asked domain.Record) (handled bool, message string, err error) {
	chosen := asked.StringProp("answer")
	if !slices.Contains([]string{domain.StepGoesOn, domain.StepGetsText, domain.StepFreshAgent, domain.StepPaneOpens}, chosen) {
		return false, "", nil
	}
	of, err := d.store.List(ctx, domain.Query{Kind: "check_in", Filters: map[string]string{"decisionId": asked.ID}})
	if err != nil || len(of) == 0 {
		return false, "", err
	}
	about := of[0]
	run, err := d.store.RunNow(ctx, about.StringProp("runId")) // it can go on under another ID after a restart
	if err != nil {
		return true, "", err
	}
	var res Result
	switch notes := strings.TrimSpace(asked.StringProp("notes")); chosen {
	case domain.StepGoesOn:
		res, err = d.Execute(ctx, "check_in.go_on", map[string]any{"runId": run.ID, "stepId": about.StringProp("stepId")})
		if err == nil && notes != "" {
			_, err = d.Execute(ctx, "pane.send", map[string]any{"id": about.StringProp("paneId"), "text": notes})
		}
	case domain.StepGetsText:
		if err = errWordsMissing; notes != "" {
			res, err = d.Execute(ctx, "pane.send", map[string]any{"id": about.StringProp("paneId"), "text": notes})
		}
	case domain.StepFreshAgent:
		res, err = d.Execute(ctx, "check_in.fresh_agent", map[string]any{"runId": run.ID, "stepId": about.StringProp("stepId"), "note": notes})
	case domain.StepPaneOpens:
		res, err = d.Execute(ctx, "pane.attach", map[string]any{"id": about.StringProp("paneId")})
	}
	if err != nil {
		return true, "", d.stillAsked(ctx, asked, err)
	}
	return true, res.Message, nil
}
