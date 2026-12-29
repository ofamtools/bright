package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// checkInEvery is how often the keeper looks if a question is due.
const checkInEvery = time.Second

const laterQuestion = "A later question took its place"

// checkInKeeper asks the agents of steps that are not done yet how it goes. All it knows is in the
// records, so it goes on after a restart. Each agent on a step has one planned check-in and at most
// one that waits. Only the courier's own goroutine uses it.
type checkInKeeper struct {
	d     *Dispatcher
	store *store.Store
	desk  paneDesk
	next  time.Time
	free  map[string]time.Time // when an agent was last seen free, by token; at first, when it was seen first
	slept domain.Sleeps        // since this keeper began; each plan notes those of its step
}

func newCheckInKeeper(d *Dispatcher, st *store.Store, desk paneDesk) *checkInKeeper {
	return &checkInKeeper{d: d, store: st, desk: desk, free: map[string]time.Time{}}
}

// sleptUntil notes that the computer slept.
func (k *checkInKeeper) sleptUntil(woke time.Time, long time.Duration) {
	k.slept = append(k.slept, domain.Sleep{From: woke.Add(-long).UTC().Truncate(time.Second), To: woke.UTC().Truncate(time.Second)})
}

// newSleeps are those since the step started that its plan does not have yet.
func (k *checkInKeeper) newSleeps(plan domain.Record) (out domain.Sleeps) {
	noted, started := domain.SleepsOf(plan), domain.CheckInTime(plan, "startedAt")
	for _, one := range k.slept {
		if one.To.After(started) && !slices.ContainsFunc(noted, func(s domain.Sleep) bool { return s.To.Equal(one.To) }) {
			out = append(out, one)
		}
	}
	return out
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
	if len(open) == 0 {
		k.slept = nil
	}
	maps.DeleteFunc(k.free, func(token string, _ time.Time) bool {
		return !slices.ContainsFunc(open, func(rec domain.Record) bool { return rec.StringProp("token") == token })
	})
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
		k.end(ctx, plan, waits, now)
		return
	}
	if !here || !k.d.follows(run.ID) { // another Bright runs that pane, and asks there; or a restart left the run behind
		return
	}
	ready := k.desk.Ready(paneID)
	if _, known := k.free[about.StringProp("token")]; ready || !known {
		k.free[about.StringProp("token")] = now
	}
	if waits.ID != "" && !k.stillWaits(ctx, waits, now) {
		waits = domain.Record{}
	}
	if plan.ID == "" {
		return
	}
	step := pipeline.StepNow(ctx, k.store, run, plan.StringProp("stepId"))
	started, since := domain.CheckInTime(plan, "startedAt"), domain.CheckInTime(plan, "since")
	restFrom, rest := domain.CheckInTime(plan, "restFrom"), domain.CheckInTime(plan, "restUntil")
	slept, fresh := domain.SleepsOf(plan), k.newSleeps(plan)
	for _, one := range fresh {
		slept = append(slept, one)
		if one.From.Before(rest) && one.To.After(restFrom) { // the rest that the owner gave the agent stood still as well
			begin := one.From
			if begin.Before(restFrom) {
				begin = restFrom
			}
			rest = rest.Add(one.To.Sub(begin))
		}
	}
	next := pipeline.NextCheckIn(step, started, since, rest, slept)
	next["runId"] = run.ID
	if len(fresh) > 0 { // in one change, so that no sleep counts twice
		next["slept"] = slept
		if !rest.IsZero() {
			next["restUntil"] = rest.UTC().Format(time.RFC3339)
		}
	}
	if len(fresh) > 0 || differs(plan, next) { // the step was changed, or its run goes on under another ID
		if plan, err = k.patch(ctx, plan, next); err != nil {
			return
		}
	}
	if step.NoCheckIns {
		k.drop(ctx, waits, "Check-ins were turned off", now)
		return
	}
	past, err := k.store.CheckInsOf(ctx, plan.StringProp("token"))
	if err != nil {
		return
	}
	if ready {
		past = k.sawBreak(ctx, past, now)
	}
	heard := hear(past)
	k.tellOfSilence(ctx, run, step, heard.silent, rest, now, slept)
	if waits.ID != "" && !ready {
		k.tellNotAsked(ctx, run, step, past, waits, pane, now, slept)
	}
	question, due := step.Last(slept.Awake(started, now))
	if dueAt := domain.CheckInTime(plan, "dueAt"); !due || dueAt.IsZero() || now.Before(dueAt) {
		return
	}
	later := func() { _, _ = k.patch(ctx, plan, pipeline.NextCheckIn(step, started, now, rest, slept)) }
	gap := step.Next(question.After).After - question.After
	switch {
	case pane.Shell == mux.ShellPrompt: // it would run the question as a command
		later()
		return
	case waits.ID != "" && waits.StringProp("text") == question.Text: // it still waits, and is enough
		later()
		return
	case heard.unread.BoolProp("askedAtWork") && !ready: // it could not read that one yet, and one is enough
		later()
		return
	case !heard.at.IsZero() && slept.Awake(heard.at, now) < gap/2: // that was only just now
		later()
		return
	}
	k.drop(ctx, waits, laterQuestion, now)
	k.ask(ctx, plan, step, question, now)
}

// ask sends the question on its way. The next one is planned before, and the state changes before the
// message is made: after a crash, a lost question beats one that comes twice.
func (k *checkInKeeper) ask(ctx context.Context, plan domain.Record, step pipeline.StepSpec, question domain.CheckInQuestion, now time.Time) {
	if _, err := pipeline.PlanCheckIn(ctx, k.store, step, pipeline.CheckInPlan{
		RunID: plan.StringProp("runId"), TaskID: plan.StringProp("taskId"), PaneID: plan.StringProp("paneId"), Token: plan.StringProp("token"),
		Number: plan.IntProp("number") + 1, Started: domain.CheckInTime(plan, "startedAt"), Since: now,
		RestFrom: domain.CheckInTime(plan, "restFrom"), RestUntil: domain.CheckInTime(plan, "restUntil"),
		Slept: domain.SleepsOf(plan),
	}); err != nil {
		return
	}
	plan, err := k.patch(ctx, plan, map[string]any{
		"state": domain.CheckInWaiting, "text": question.Text, "wantsAnswer": question.Long, "asksIfStuck": question.Stuck, "note": "Waits until the agent is free",
	})
	if err != nil {
		return
	}
	message, err := k.d.queueText(ctx, PaneText{
		PaneID: plan.StringProp("paneId"), TaskID: plan.StringProp("taskId"), Text: pipeline.CheckInMessage(step, plan), AlsoAtWork: question.Long,
	}, domain.MessageWaiting)
	if err != nil {
		k.drop(ctx, plan, "Bright could not send it: "+err.Error(), now)
		return
	}
	_, _ = k.patch(ctx, plan, map[string]any{"messageId": message.ID})
	k.next = now
}

// stillWaits follows the message of a check-in.
func (k *checkInKeeper) stillWaits(ctx context.Context, waits domain.Record, now time.Time) bool {
	message, err := k.store.Get(ctx, domain.Ref{Kind: "message", ID: waits.StringProp("messageId")})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return true
	}
	switch message.StringProp("state") {
	case domain.MessageWaiting, domain.MessageApproved:
		return true
	case domain.MessageSent:
		_, _ = k.patchWaiting(ctx, waits, map[string]any{
			"state": domain.CheckInAsked, "askedAt": now.UTC().Format(time.RFC3339), "askedAtWork": message.BoolProp(domain.SentAtWork), "note": "",
		})
		k.d.settleNotAsked(ctx, waits)
		if waits.BoolProp("notAsked") { // it can still go without an answer, which is news of its own
			_, _ = k.patch(ctx, waits, map[string]any{"decisionId": ""})
		}
	default:
		_, _ = k.patchWaiting(ctx, waits, map[string]any{"state": domain.CheckInDropped, "note": "Its message was not sent"})
	}
	return false
}

// drop takes back a check-in that waits, unless it went out just now.
func (k *checkInKeeper) drop(ctx context.Context, waits domain.Record, why string, now time.Time) {
	if waits.ID == "" {
		return
	}
	k.d.takeBackMessage(ctx, waits.StringProp("messageId"))
	if k.stillWaits(ctx, waits, now) { // the message is there still, so the next round tries again
		return
	}
	if rec, err := k.store.Get(ctx, waits.Ref()); err == nil && rec.StringProp("state") == domain.CheckInDropped {
		_, _ = k.patch(ctx, rec, map[string]any{"note": why})
	}
}

// end is for a step that the agent does not have any more. The plan goes last: as long as it is
// there, the rest is tried again.
func (k *checkInKeeper) end(ctx context.Context, plan, waits domain.Record, now time.Time) {
	k.drop(ctx, waits, "The step ended before", now)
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
	busy, ok := d.pipeline.(pipeline.Follower)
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

// heardFrom is what the past check-ins of an agent say.
type heardFrom struct {
	at     time.Time     // when a question last went to it or something came from it
	unread domain.Record // the last question, if it wants an answer and got none
	silent domain.Record // the first one without an answer that the owner has not heard of
}

func hear(past []domain.Record) (h heardFrom) {
	for _, rec := range past {
		state := rec.StringProp("state")
		moment := domain.CheckInMoment(rec)
		if state != domain.CheckInAsked && state != domain.CheckInAnswered || moment.Before(h.at) {
			continue
		}
		h.at, h.unread = moment, domain.Record{}
		switch {
		case state == domain.CheckInAnswered || rec.StringProp("decisionId") != "" && (!rec.BoolProp("toldBusy") || notReadYet(rec)):
			h.silent = domain.Record{}
		case rec.BoolProp("wantsAnswer") && h.silent.ID == "":
			h.silent = rec
		}
		if state == domain.CheckInAsked && rec.BoolProp("wantsAnswer") {
			h.unread = rec
		}
	}
	return h
}

// notReadYet is true for a question that was typed in while the agent worked, until its first break.
func notReadYet(rec domain.Record) bool {
	return rec.StringProp("state") == domain.CheckInAsked && rec.BoolProp("askedAtWork") && rec.StringProp("freeAt") == ""
}

// sawBreak notes that the agent could read by now what it was asked while it worked.
func (k *checkInKeeper) sawBreak(ctx context.Context, past []domain.Record, now time.Time) []domain.Record {
	for i, rec := range past {
		if !notReadYet(rec) {
			continue
		}
		if rec, err := k.patch(ctx, rec, map[string]any{"freeAt": now.UTC().Format(time.RFC3339)}); err == nil {
			past[i] = rec
		}
	}
	return past
}

// takeBackMessage drops a message that did not go out yet.
func (d *Dispatcher) takeBackMessage(ctx context.Context, id string) {
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "message", ID: id})
	if err != nil || rec.StringProp("state") != domain.MessageWaiting && rec.StringProp("state") != domain.MessageApproved {
		return
	}
	_, _ = d.holdMessage(store.Automatic(ctx), rec, "message.drop", domain.MessageDropped, nil, "")
}

func (d *Dispatcher) dispatchCheckIn(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "check_in.answer":
		return d.answerCheckIn(ctx, args)
	case "check_in.go_on":
		return d.letStepGoOn(ctx, strArg(args, "runId"), strArg(args, "stepId"))
	case "check_in.fresh_agent":
		return d.giveToFreshAgent(ctx, strArg(args, "runId"), strArg(args, "stepId"), strArg(args, "note"))
	}
	filters := map[string]string{}
	if runID := strArg(args, "runId"); runID != "" {
		filters["runId"] = runID
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "check_in", Filters: filters})
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		return domain.CheckInMoment(a).Compare(domain.CheckInMoment(b))
	})
	if boolArg(args, "stuck", false) {
		newest := map[string]string{} // an agent can say several times that it is stuck
		for _, rec := range recs {
			newest[rec.StringProp("decisionId")] = rec.ID
		}
		recs = slices.DeleteFunc(recs, func(rec domain.Record) bool {
			asked, err := d.store.Get(ctx, domain.Ref{Kind: "decision", ID: rec.StringProp("decisionId")})
			return err != nil || newest[asked.ID] != rec.ID || !domain.StillStuck(rec, asked)
		})
	}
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
				said["askedAt"], said["askedAtWork"] = message.StringProp("sentAt"), message.BoolProp(domain.SentAtWork) // the answer came before the keeper saw that it went out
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
		err = d.tellOwnerAboutStep(ctx, stepNews{about: rec, run: run, step: step, now: time.Now(),
			title: step.Name + " is stuck: " + domain.FirstLine(rec.StringProp("holdup")), text: text})
		message = "Noted. The owner is asked, and the answer is typed into your pane. Go on with what you can, and hand it in when you are done"
	} else {
		err = d.settleStepDecision(ctx, token)
	}
	return Result{ActionID: "check_in.answer", Message: message, Done: rec}, err
}
