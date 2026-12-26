package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// checkInEvery is how often the keeper looks if a question is due.
const checkInEvery = time.Second

// checkInKeeper asks the agents of steps that are not done yet how it goes. All it knows is in the
// records, so it goes on after a restart. Each agent on a step has one planned check-in and at most
// one that waits. Only the courier's own goroutine uses it.
type checkInKeeper struct {
	d     *Dispatcher
	store *store.Store
	desk  paneDesk
	next  time.Time
}

func newCheckInKeeper(d *Dispatcher, st *store.Store, desk paneDesk) *checkInKeeper {
	return &checkInKeeper{d: d, store: st, desk: desk}
}

func (k *checkInKeeper) round(ctx context.Context, now time.Time) {
	if now.Before(k.next) {
		return
	}
	open, err := k.store.OpenCheckIns(ctx)
	if err != nil {
		return
	}
	k.next = now.Add(checkInEvery)
	ctx = domain.WithOrigin(ctx, "Bright")
	seen := map[string]bool{}
	for _, rec := range open {
		token := rec.StringProp("token")
		if seen[token] {
			continue
		}
		seen[token] = true
		var plan, waits domain.Record
		for _, of := range open {
			switch {
			case of.StringProp("token") != token:
			case of.StringProp("state") == domain.CheckInWaiting:
				waits = of
				k.next = now // what waits may go in any round, so its step is looked at in each
			default:
				plan = of
			}
		}
		k.look(ctx, plan, waits, now)
	}
}

// look does what is due for one agent on one step. waits can be empty.
func (k *checkInKeeper) look(ctx context.Context, plan, waits domain.Record, now time.Time) {
	about := plan
	if about.ID == "" {
		about = waits
	}
	paneID := about.StringProp("paneId")
	run, has, err := pipeline.RunOfAgent(ctx, k.store, about.StringProp("runId"), about.StringProp("stepId"), about.StringProp("token"))
	if err != nil {
		return
	}
	pane, here := k.desk.Get(paneID)
	if !has || here && !pane.Alive || !here && k.d.paneRecord(ctx, paneID).StringProp("runStatus") == "exited" {
		k.end(ctx, plan, waits)
		return
	}
	if !here || !k.d.follows(run.ID) { // another Bright runs that pane, and asks there; or a restart left the run behind
		return
	}
	if waits.ID != "" && !k.stillWaits(ctx, waits) {
		waits = domain.Record{}
	}
	if plan.ID == "" {
		return
	}
	step := pipeline.StepNow(ctx, k.store, run, plan.StringProp("stepId"))
	started, since := domain.CheckInTime(plan, "startedAt"), domain.CheckInTime(plan, "since")
	next := pipeline.NextCheckIn(step, started, since)
	next["runId"] = run.ID
	if differs(plan, next) { // the step was changed, or its run goes on under another ID
		if plan, err = k.patch(ctx, plan, next); err != nil {
			return
		}
	}
	if step.NoCheckIns {
		k.drop(ctx, waits, "Check-ins were turned off")
		return
	}
	question, due := step.Last(now.Sub(started))
	if !due || now.Before(domain.CheckInTime(plan, "dueAt")) {
		return
	}
	later := func() { _, _ = k.patch(ctx, plan, pipeline.NextCheckIn(step, started, now)) }
	past, err := k.store.CheckInsOf(ctx, plan.StringProp("token"))
	if err != nil {
		return
	}
	heard, silent := lastHeard(past)
	gap := step.Next(question.After).After - question.After
	switch {
	case pane.Shell == mux.ShellPrompt: // it would run the question as a command
		later()
		return
	case waits.ID != "" && waits.StringProp("text") == question.Text: // it still waits, and is enough
		later()
		return
	case !heard.IsZero() && now.Sub(heard) < gap/2: // that was only just now
		later()
		return
	}
	k.drop(ctx, waits, "A later question took its place")
	if question.Long && silent.ID != "" {
		k.d.tellOwnerAboutStep(ctx, silent, step.Name+": its agent does not answer", run,
			"Bright asked: "+silent.StringProp("text")+"\n\nThe agent got it and said nothing.")
	}
	k.ask(ctx, plan, step, question, now)
}

// ask sends the question on its way. The next one is planned before, and the state changes before the
// message is made: after a crash, a lost question beats one that comes twice.
func (k *checkInKeeper) ask(ctx context.Context, plan domain.Record, step pipeline.StepSpec, question domain.CheckInQuestion, now time.Time) {
	if _, err := pipeline.PlanCheckIn(ctx, k.store, step, pipeline.CheckInPlan{
		RunID: plan.StringProp("runId"), TaskID: plan.StringProp("taskId"), PaneID: plan.StringProp("paneId"), Token: plan.StringProp("token"),
		Number: plan.IntProp("number") + 1, Started: domain.CheckInTime(plan, "startedAt"), Since: now,
	}); err != nil {
		return
	}
	plan, err := k.patch(ctx, plan, map[string]any{
		"state": domain.CheckInWaiting, "text": question.Text, "wantsAnswer": question.Long, "note": "Waits until the agent is free",
	})
	if err != nil {
		return
	}
	message, err := k.d.queueText(ctx, PaneText{
		PaneID: plan.StringProp("paneId"), TaskID: plan.StringProp("taskId"), Text: pipeline.CheckInMessage(step, plan),
	}, domain.MessageWaiting)
	if err != nil {
		k.drop(ctx, plan, "Bright could not send it: "+err.Error())
		return
	}
	_, _ = k.patch(ctx, plan, map[string]any{"messageId": message.ID})
	k.next = now
}

// stillWaits follows the message of a check-in.
func (k *checkInKeeper) stillWaits(ctx context.Context, waits domain.Record) bool {
	message, err := k.store.Get(ctx, domain.Ref{Kind: "message", ID: waits.StringProp("messageId")})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return true
	}
	switch message.StringProp("state") {
	case domain.MessageWaiting, domain.MessageApproved:
		return true
	case domain.MessageSent:
		_, _ = k.patchWaiting(ctx, waits, map[string]any{"state": domain.CheckInAsked, "askedAt": message.StringProp("sentAt"), "note": ""})
	default:
		_, _ = k.patchWaiting(ctx, waits, map[string]any{"state": domain.CheckInDropped, "note": "Its message was not sent"})
	}
	return false
}

// drop takes back a check-in that waits, unless it went out just now.
func (k *checkInKeeper) drop(ctx context.Context, waits domain.Record, why string) {
	if waits.ID == "" {
		return
	}
	k.d.takeBackMessage(ctx, waits.StringProp("messageId"))
	if k.stillWaits(ctx, waits) { // the message is there still, so the next round tries again
		return
	}
	if rec, err := k.store.Get(ctx, waits.Ref()); err == nil && rec.StringProp("state") == domain.CheckInDropped {
		_, _ = k.patch(ctx, rec, map[string]any{"note": why})
	}
}

// end is for a step that the agent does not have any more. The plan goes last: as long as it is
// there, the rest is tried again.
func (k *checkInKeeper) end(ctx context.Context, plan, waits domain.Record) {
	k.drop(ctx, waits, "The step ended before")
	token := cmp.Or(plan.StringProp("token"), waits.StringProp("token"))
	if err := k.d.settleStepDecision(ctx, token); err != nil || plan.ID == "" {
		return
	}
	_ = k.store.Delete(store.Automatic(ctx), plan.Ref())
}

func (k *checkInKeeper) patch(ctx context.Context, rec domain.Record, props map[string]any) (domain.Record, error) {
	return k.store.Patch(store.Automatic(ctx), rec.Ref(), props)
}

// patchWaiting leaves a check-in alone that the agent answered meanwhile.
func (k *checkInKeeper) patchWaiting(ctx context.Context, rec domain.Record, props map[string]any) (domain.Record, error) {
	return k.store.PatchIf(store.Automatic(ctx), rec.Ref(), props, func(now domain.Record) error {
		if now.StringProp("state") != domain.CheckInWaiting {
			return errors.New("it does not wait any more")
		}
		return nil
	})
}

// follows reports whether somebody waits for the steps of a run.
func (d *Dispatcher) follows(runID string) bool {
	busy, ok := d.pipeline.(interface{ Active() ([]string, error) })
	if !ok {
		return true
	}
	active, err := busy.Active()
	return err != nil || slices.Contains(active, runID)
}

func differs(rec domain.Record, props map[string]any) bool {
	for name, value := range props {
		if domain.FormatValue(rec.Props[name]) != domain.FormatValue(value) {
			return true
		}
	}
	return false
}

// lastHeard is when a question last went to the agent or something came from it, and the last
// question if it wanted an answer and got none.
func lastHeard(past []domain.Record) (at time.Time, silent domain.Record) {
	for _, rec := range past {
		state := rec.StringProp("state")
		if state != domain.CheckInAsked && state != domain.CheckInAnswered {
			continue
		}
		if moment := domain.CheckInMoment(rec); !moment.Before(at) {
			at, silent = moment, domain.Record{}
			if state == domain.CheckInAsked && rec.BoolProp("wantsAnswer") {
				silent = rec
			}
		}
	}
	return at, silent
}

// takeBackMessage drops a message that did not go out yet.
func (d *Dispatcher) takeBackMessage(ctx context.Context, id string) {
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "message", ID: id})
	if err != nil || rec.StringProp("state") != domain.MessageWaiting && rec.StringProp("state") != domain.MessageApproved {
		return
	}
	_, _ = d.holdMessage(store.Automatic(ctx), rec, "message.drop", domain.MessageDropped, nil, "")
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
// page. The answer is typed into the pane of the agent. There is one at a time for each step.
func (d *Dispatcher) tellOwnerAboutStep(ctx context.Context, about domain.Record, title string, run domain.Record, details string) {
	started := domain.CheckInTime(about, "startedAt")
	details = fmt.Sprintf("%s\n\nThe step has been running since %s, in the run “%s”. What you answer goes to its agent.",
		details, started.Local().Format("15:04"), run.Title())
	asked, open, err := d.stepDecision(ctx, about.StringProp("token"))
	if err != nil {
		return
	}
	if open {
		if asked.Title() != title || asked.StringProp("details") != details {
			_, _ = d.store.Patch(ctx, asked.Ref(), map[string]any{"title": title, "details": details})
		}
	} else {
		res, err := d.Execute(domain.WithOrigin(ctx, "Bright"), "decision.ask", map[string]any{
			"title": title, "details": details, "paneId": about.StringProp("paneId"), "taskId": about.StringProp("taskId"),
		})
		if err != nil {
			return
		}
		asked, _ = res.Data.(domain.Record)
	}
	_, _ = d.store.Patch(store.Automatic(ctx), about.Ref(), map[string]any{"decisionId": asked.ID})
}

// settleStepDecision closes what the owner has no need to answer any more.
func (d *Dispatcher) settleStepDecision(ctx context.Context, token string) error {
	asked, open, err := d.stepDecision(ctx, token)
	if err != nil || !open {
		return err
	}
	_, err = d.Execute(domain.WithOrigin(ctx, "Bright"), "decision.dismiss", map[string]any{"id": asked.ID})
	return err
}

func (d *Dispatcher) dispatchCheckIn(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if actionID == "check_in.answer" {
		return d.answerCheckIn(ctx, args)
	}
	filters := map[string]string{}
	if runID := strArg(args, "runId"); runID != "" {
		filters["runId"] = runID
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "check_in", Filters: filters})
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		return domain.CheckInMoment(a).Compare(domain.CheckInMoment(b))
	})
	return Result{ActionID: actionID, Message: fmt.Sprintf("%d check-in(s)", len(recs)), Data: recs}, err
}

// answerCheckIn keeps what an agent says about its step. It ends nothing.
func (d *Dispatcher) answerCheckIn(ctx context.Context, args map[string]any) (Result, error) {
	own := func(name, env string) string { return cmp.Or(strArg(args, name), strings.TrimSpace(os.Getenv(env))) }
	runID, stepID := own("runId", "BRIGHT_RUN_ID"), own("stepId", "BRIGHT_STEP_ID")
	paneID, token := own("paneId", "BRIGHT_PANE_ID"), own("token", "BRIGHT_STEP_TOKEN")
	said := map[string]any{"stuck": boolArg(args, "stuck", false)}
	for _, name := range []string{"doing", "holdup", "left"} {
		said[name] = strings.TrimSpace(strArg(args, name))
	}
	switch {
	case runID == "" || stepID == "" || token == "":
		return Result{}, errors.New("runId, stepId and token are needed (give them, or run this where BRIGHT_RUN_ID, BRIGHT_STEP_ID and BRIGHT_STEP_TOKEN are set)")
	case said["doing"] == "":
		return Result{}, errors.New("doing is needed: what you do now")
	case said["stuck"] == true && said["holdup"] == "":
		return Result{}, errors.New("with stuck, holdup is needed: the owner has to know what you need")
	}
	run, has, err := pipeline.RunOfAgent(ctx, d.store, runID, stepID, token)
	if err != nil || !has {
		return Result{}, cmp.Or(err, fmt.Errorf("the step %s of the run %s does not wait for you: it has ended, or the token is not the one of its agent now", stepID, runID))
	}
	past, err := d.store.CheckInsOf(ctx, token)
	if err != nil {
		return Result{}, err
	}
	said["state"], said["answeredAt"], said["note"] = domain.CheckInAnswered, time.Now().UTC().Format(time.RFC3339), ""
	step := pipeline.StepNow(ctx, d.store, run, stepID)
	var rec domain.Record
	started := time.Now()
	for _, one := range past {
		if at := domain.CheckInTime(one, "startedAt"); !at.IsZero() {
			started, paneID = at, cmp.Or(one.StringProp("paneId"), paneID)
		}
		if state := one.StringProp("state"); state == domain.CheckInWaiting || state == domain.CheckInAsked {
			rec = one
		}
	}
	if rec.ID != "" {
		if rec.StringProp("state") == domain.CheckInWaiting {
			d.takeBackMessage(ctx, rec.StringProp("messageId"))
			if message, err := d.store.Get(ctx, domain.Ref{Kind: "message", ID: rec.StringProp("messageId")}); err == nil && message.StringProp("state") == domain.MessageSent {
				said["askedAt"] = message.StringProp("sentAt") // the answer came before the keeper saw that it went out
			}
		}
		rec, err = d.store.Patch(store.Automatic(ctx), rec.Ref(), said)
	} else { // it says so by itself
		said["title"], said["runId"], said["stepId"], said["paneId"], said["token"] = step.Name+": how it goes", run.ID, stepID, paneID, token
		said["taskId"], said["startedAt"] = run.StringProp("taskId"), started.UTC().Format(time.RFC3339)
		rec, err = d.store.Create(store.Automatic(ctx), "check_in", "", said)
	}
	if err != nil {
		return Result{}, err
	}
	message := "Noted. Keep going, and hand it in when you are done"
	if rec.BoolProp("stuck") {
		text := "**It needs:** " + rec.StringProp("holdup") + "\n\n**It does now:** " + rec.StringProp("doing")
		if left := rec.StringProp("left"); left != "" {
			text += "\n\n**Still to do:** " + left
		}
		d.tellOwnerAboutStep(ctx, rec, step.Name+" is stuck: "+domain.FirstLine(rec.StringProp("holdup")), run, text)
		message = "Noted. The owner is asked, and the answer is typed into your pane"
	} else {
		err = d.settleStepDecision(ctx, token)
	}
	return Result{ActionID: "check_in.answer", Message: message, Data: rec}, err
}
