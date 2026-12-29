package dispatch

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// stepRig is a step "wash" that the agent in p1 has since the clock of the rig.
type stepRig struct {
	*messageRig
	start time.Time
}

func newStepRig(t *testing.T, step map[string]any) *stepRig {
	r := &stepRig{messageRig: newMessageRig(t)}
	r.start = r.clock.Truncate(time.Second)
	r.set("setting", domain.MessageQueueSetting, "value", domain.QueueAway)
	props := map[string]any{"title": "Wash", "name": "Wash", "stepKind": "agent"}
	for name, value := range step {
		props[name] = value
	}
	r.create("step", "wash", props)
	r.create("run", "r1", map[string]any{"title": "Laundry", "status": "running", "stepLogs": []pipeline.StepResult{
		{ID: "wash", Name: "Wash", Kind: "agent", Status: "running", PaneID: "p1", Token: "tok"},
	}})
	run, _ := r.st.Get(t.Context(), domain.Ref{Kind: "run", ID: "r1"})
	if _, err := pipeline.PlanCheckIn(t.Context(), r.st, pipeline.StepNow(t.Context(), r.st, run, "wash"), pipeline.CheckInPlan{
		RunID: "r1", PaneID: "p1", Token: "tok", Number: 1, Started: r.start, Since: r.start,
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *stepRig) create(kind, id string, props map[string]any) {
	r.t.Helper()
	if _, err := r.st.Create(r.t.Context(), kind, id, props); err != nil {
		r.t.Fatal(err)
	}
}

// at goes to a minute of the step, second by second around it, and says what the pane got there.
func (r *stepRig) at(minute float64) string {
	return r.atTime(r.start.Add(time.Duration(minute * float64(time.Minute))))
}

// atTime goes to a timestamp, second by second around it, and says what the pane got there.
func (r *stepRig) atTime(at time.Time) string {
	r.desk.sent = nil
	for second := range 6 {
		r.courier.round(r.t.Context(), at.Add(time.Duration(second)*time.Second))
	}
	var got []string
	for _, text := range r.desk.sent {
		got = append(got, strings.Split(text, "?")[0])
	}
	return strings.Join(got, "|")
}

func (r *stepRig) say(args map[string]any) (Result, error) {
	for name, value := range map[string]any{"runId": "r1", "stepId": "wash", "paneId": "p1", "token": "tok"} {
		if _, has := args[name]; !has {
			args[name] = value
		}
	}
	return r.run(r.t.Context(), false, "check_in.answer", args)
}

// decisions are the titles of what the owner has to answer.
func (r *stepRig) decisions() string {
	recs, _ := r.st.List(r.t.Context(), domain.Query{Kind: "decision"})
	var out []string
	for _, rec := range recs {
		if domain.NeedsAnswer(rec) {
			out = append(out, rec.Title())
		}
	}
	return strings.Join(out, "|")
}

func (r *stepRig) states() string {
	recs, _ := r.st.CheckInsOf(r.t.Context(), "tok")
	var out []string
	for _, rec := range recs {
		out = append(out, rec.StringProp("state"))
	}
	return strings.Join(out, " ")
}

func (r *stepRig) expect(what, got, want string) {
	r.t.Helper()
	if got != want {
		r.t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

const (
	askDone = "Are you done"
	askLong = "What's taking so long"
	isStuck = "You have been on this for long. Are you stuck"
)

func TestAStepIsAskedUntilItIsDone(t *testing.T) {
	r := newStepRig(t, nil)
	for _, c := range []struct {
		minute    float64
		got, asks string
	}{
		{9.8, "", ""}, {10, askDone, ""}, {15, "", ""}, {20, askDone, ""}, {30, askLong, ""}, {35, "", ""},
		{39.5, "", ""}, {40, isStuck, "Wash: its agent does not answer"}, {50, isStuck, "Wash: its agent does not answer"},
	} {
		r.expect("asked", r.at(c.minute), c.got)
		r.expect("the owner is asked", r.decisions(), c.asks)
	}
	if last := r.desk.sent[0]; !strings.Contains(last, `bright check_in answer --runId "r1" --stepId "wash" --paneId "p1" --token tok --doing`) || !strings.Contains(last, `MCP tool check_in.answer: {"stuck": true`) {
		t.Errorf("the agent is not told how to answer: %s", last)
	}
	if _, err := r.say(map[string]any{"doing": "folding", "holdup": "nothing", "left": "two shirts"}); err != nil {
		t.Fatal(err)
	}
	r.expect("after an answer the owner has nothing to do", r.decisions(), "")
	list := r.must(false, "check_in.list", map[string]any{"runId": "r1"}).Data.([]domain.Record)
	if i := slices.IndexFunc(list, func(c domain.Record) bool { return c.StringProp("state") == domain.CheckInAnswered }); i < 0 ||
		list[i].IntProp("number") != 5 || list[i].StringProp("left") != "two shirts" || list[i].StringProp("doing") != "folding" {
		t.Errorf("the answer does not stand with the last question: %v", list)
	}

	// A restart: another courier goes on from the records, and what was missed is asked once.
	r.courier = r.d.newCourier(r.desk)
	r.expect("nothing twice", r.at(50.2), "")
	r.expect("after a long rest", r.at(85), isStuck)

	// Looking costs nothing as long as nothing happens.
	before := r.st.Epoch()
	r.at(86)
	if r.st.Epoch() != before {
		t.Error("it writes although nothing happened")
	}

	r.must(false, "pipeline.complete_step", map[string]any{"runId": "r1", "stepId": "wash", "paneId": "p1", "token": "tok"})
	r.expect("after the end", r.at(90), "")
	if open, _ := r.st.OpenCheckIns(t.Context()); len(open) != 0 {
		t.Errorf("there is still something to come: %v", open)
	}
	if _, err := r.say(map[string]any{"doing": "more"}); err == nil {
		t.Error("an ended step takes an answer")
	}
}

func TestAProgramThatLosesWhatIsTypedIsLeftAlone(t *testing.T) {
	r := newStepRig(t, nil)
	r.desk.busy = true
	r.expect("busy", r.at(10)+r.at(20), "")
	r.expect("one waits, and one is planned", r.states(), "waiting planned")
	r.expect("busy", r.at(30)+r.at(40), "")
	r.expect("the later question took its place", r.states(), "dropped dropped waiting planned")
	r.desk.busy = false
	r.expect("free", r.at(47), isStuck)
	r.expect("it was asked only just now", r.at(50), "")
	r.expect("the one after that", r.at(60), isStuck)

	// A question that waits does not go out when the step ends first.
	r.desk.busy = true
	r.at(70)
	r.set("run", "r1", "status", "cancelled")
	r.desk.busy = false
	r.expect("cancelled", r.at(71), "")
	r.expect("nothing is left", r.states(), "dropped dropped asked asked dropped")
}

func TestAStuckAgentReachesTheOwner(t *testing.T) {
	r := newStepRig(t, nil)
	for _, wrong := range []map[string]any{
		{}, {"doing": "washing", "stuck": true}, {"doing": "washing", "token": "old"},
	} {
		if _, err := r.say(wrong); err == nil {
			t.Errorf("%v is taken", wrong)
		}
	}
	if _, err := r.say(map[string]any{"doing": "washing", "holdup": "no soap", "stuck": true}); err != nil {
		t.Fatal(err)
	}
	r.expect("the owner is asked", r.decisions(), "Wash is stuck: no soap")
	_, _ = r.say(map[string]any{"doing": "washing", "holdup": "no water", "stuck": true})
	r.expect("one at a time", r.decisions(), "Wash is stuck: no water")
	r.expect("what it said itself stands beside the plan", r.states(), "planned answered answered")
	r.set("run", "r1", "status", "failed")
	r.at(1)
	r.expect("the step ended", r.decisions(), "")
}

func TestAnAnswerCanBeFasterThanTheKeeper(t *testing.T) {
	r := newStepRig(t, nil)
	at := r.start.Add(30 * time.Minute)
	r.courier.round(t.Context(), at) // in one round it goes out, and only the next one notes that
	if len(r.desk.sent) != 1 {
		t.Fatalf("sent: %v", r.desk.sent)
	}
	res, err := r.say(map[string]any{"doing": "folding"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := res.Data.(domain.Record); rec.StringProp("askedAt") == "" || rec.StringProp("text") == "" {
		t.Errorf("it is not known that Bright asked: %v", rec.Props)
	}
}

func TestTheStepSaysWhenAndWhat(t *testing.T) {
	r := newStepRig(t, map[string]any{"askDoneAfter": []any{2}, "askDoneText": "Clean yet?", "askLongAfter": 5, "askLongEvery": 3, "askStuckAfter": 0})
	r.expect("its own times and text", strings.Join([]string{r.at(1), r.at(2), r.at(5), r.at(8)}, ","), ",Clean yet,"+askLong+","+askLong)
	r.set("step", "wash", "noCheckIns", true)
	r.expect("off", r.at(11), "")
	r.set("step", "wash", "noCheckIns", false)
	r.expect("on again", r.at(14), askLong)
	r.desk.panes = []mux.PaneInfo{{ID: "p1", Alive: true, Shell: mux.ShellPrompt}}
	r.expect("a shell would run it", r.at(17), "")
}

func TestCheckInsFollowARunThatGoesOn(t *testing.T) {
	for token, want := range map[string]string{"tok": askDone, "of a fresh agent": ""} {
		r := newStepRig(t, nil)
		r.create("run", "r2", map[string]any{"title": "Laundry", "status": "running", "goesOnFrom": "r1", "stepLogs": []pipeline.StepResult{
			{ID: "wash", Name: "Wash", Kind: "agent", Status: "running", PaneID: "p1", Token: token},
		}})
		r.set("run", "r1", "status", "cancelled")
		r.set("run", "r1", "goesOnAs", "r2")
		r.expect("the agent with the step now is "+token, r.at(10), want)
		if want != "" && !strings.Contains(r.desk.sent[0], `--runId "r2"`) {
			t.Errorf("it names the old run: %s", r.desk.sent[0])
		}
		if _, err := r.say(map[string]any{"doing": "folding"}); (err == nil) != (want != "") {
			t.Errorf("an answer with the old run ID and token %q: %v", token, err)
		}
	}
}

func TestStepsHaveTheFieldsForCheckIns(t *testing.T) {
	r := newMessageRig(t)
	noun, err := r.st.Get(t.Context(), domain.Ref{Kind: "noun", ID: "step"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"noCheckIns", "askDoneAfter", "askDoneText", "askLongAfter", "askLongEvery", "askLongText", "askStuckAfter", "askStuckEvery", "askStuckText", "askStuckAgain"} {
		if _, has := noun.NounSchema().PropertySpec(name); !has {
			t.Errorf("a step has no %s", name)
		}
	}
	if err := store.SeedDefaults(t.Context(), r.st); err != nil {
		t.Fatal(err)
	}
}

// works lets a program of this kind work in p1.
func (r *stepRig) works(harness string) {
	r.desk.panes = []mux.PaneInfo{{ID: "p1", Alive: true, Harness: harness, Status: "running"}}
	r.desk.busy = true
	r.at(0)
}

func (r *stepRig) details() string {
	recs, _ := r.st.List(r.t.Context(), domain.Query{Kind: "decision", Filters: map[string]string{"status": "open"}})
	if len(recs) != 1 {
		r.t.Fatalf("%d open decisions", len(recs))
	}
	return recs[0].StringProp("details")
}

func TestAnAgentAtWorkIsAskedWhatTakesSoLong(t *testing.T) {
	r := newStepRig(t, nil)
	r.works("claude")
	r.must(false, "pane.send", map[string]any{"id": "p1", "text": "from another agent"})
	r.expect("if it is done waits", r.at(10)+r.at(20), "")
	r.expect("what takes so long does not", r.at(30), askLong)
	if r.desk.typedAtWork != 1 {
		t.Error("it did not go out as a text for an agent at work")
	}
	r.expect("one waits unread, so there is no second", r.at(40), "")
	r.expect("the owner hears of it", r.decisions(), "Wash: its agent is busy, has not read it yet")
	if text := r.details(); !strings.Contains(text, "had none yet") {
		t.Error(text)
	}
	r.desk.busy = false
	r.expect("free again", r.at(50), "from another agent|"+isStuck)
	r.at(54)
	r.at(64)
	r.expect("it could read it, and says nothing", r.decisions(), "Wash: its agent does not answer")
}

func TestAnAgentAtWorkIsNeverAskedInTheWrongMoment(t *testing.T) {
	for what, set := range map[string]func(r *stepRig, on bool){
		"it asks the owner something": func(r *stepRig, on bool) { r.desk.asks = on },
		"it waits for the owner": func(r *stepRig, on bool) {
			r.desk.panes[0].Status = map[bool]string{true: "needs_input", false: "running"}[on]
		},
		"the owner's text is in there": func(r *stepRig, on bool) { r.desk.typed = on },
		"the owner is typing there":    func(r *stepRig, on bool) { r.desk.at = on },
		"only a shell is there": func(r *stepRig, on bool) {
			r.desk.panes[0].Shell = map[bool]mux.ShellState{true: mux.ShellPrompt}[on]
		},
	} {
		r := newStepRig(t, nil)
		r.works("claude")
		set(r, true)
		r.expect(what, r.at(30), "")
		set(r, false)
		if got := r.at(31) + r.at(40); got != askLong && got != isStuck {
			t.Errorf("%s, and then not any more: %q", what, got)
		}
	}
}

func TestTheOwnerHearsThatAnAgentCannotBeAsked(t *testing.T) {
	r := newStepRig(t, nil)
	r.set("harness", "codex", domain.KeepsTyping, false)
	r.works("codex")
	r.expect("nobody is told of the short question", r.at(20)+r.decisions(), "")
	r.expect("nothing is typed", r.at(30), "")
	const told = "Wash: its agent is busy and could not be asked"
	r.expect("the owner is told", r.decisions(), told)
	if text := r.details(); !strings.Contains(text, "busy for 30 minutes without a break") {
		t.Error(text)
	}
	r.expect("once", r.at(40)+r.decisions(), told)
	r.desk.busy = false
	r.expect("it gets the question", r.at(43), isStuck)
	r.expect("so that is settled", r.decisions(), "")
	r.expect("asked again", r.at(50), isStuck)
	r.expect("and once more, still silent", r.at(53.2)+r.at(60), isStuck)
	r.expect("that it is silent stays", r.decisions(), "Wash: its agent does not answer")
	res, _ := r.say(map[string]any{"doing": "folding"})
	r.set("check_in", res.Data.(domain.Record).ID, "answeredAt", r.start.Add(61*time.Minute).UTC().Format(time.RFC3339))
	r.desk.busy = true
	r.expect("once for each step", r.at(70)+r.at(80)+r.decisions(), "")
}

func TestTheOwnerLetsAStuckAgentGoOn(t *testing.T) {
	r := newStepRig(t, nil)
	r.at(40)
	_, _ = r.say(map[string]any{"doing": "washing", "left": "two shirts"})
	r.expect("not stuck", r.decisions(), "")
	_, _ = r.say(map[string]any{"doing": "washing", "holdup": "no soap", "left": "two shirts", "stuck": true})
	_, _ = r.say(map[string]any{"doing": "washing", "holdup": "still no soap", "stuck": true})
	stuck := func() int {
		return len(r.must(false, "check_in.list", map[string]any{"stuck": true}).Data.([]domain.Record))
	}
	if stuck() != 1 {
		t.Error("the stuck one is not in the list")
	}
	recs, _ := r.st.List(t.Context(), domain.Query{Kind: "decision", Filters: map[string]string{"status": "open"}})
	pick := func(choice, notes string) error {
		_, err := r.run(t.Context(), true, "decision.answer", map[string]any{"id": recs[0].ID, "picked": []any{choice}, "notes": notes})
		return err
	}
	r.desk.sent = nil
	if pick(domain.StepGetsText, "") == nil || r.decisions() == "" {
		t.Error("without words there is nothing to write, so the owner is still asked")
	}
	if err := pick(domain.StepGoesOn, ""); err != nil || len(r.desk.sent) != 0 || stuck() != 0 {
		t.Errorf("%v, the agent got %v", err, r.desk.sent)
	}
	plans, _ := r.st.OpenCheckIns(t.Context())
	rest := time.Until(domain.CheckInTime(plans[0], "restUntil"))
	if rest < 39*time.Minute || rest > 40*time.Minute {
		t.Errorf("it rests for %v", rest)
	}
	r.set("check_in", plans[0].ID, "restUntil", r.start.Add(83*time.Minute).UTC().Format(time.RFC3339))
	r.expect("it rests", r.at(50)+r.at(60)+r.at(82)+r.decisions(), "")
	r.expect("and is asked again", r.at(83), isStuck)
}

func TestWhatTheOwnerWritesGoesToTheStuckAgent(t *testing.T) {
	r := newStepRig(t, nil)
	_, _ = r.say(map[string]any{"doing": "washing", "holdup": "no soap", "stuck": true})
	recs, _ := r.st.List(t.Context(), domain.Query{Kind: "decision", Filters: map[string]string{"status": "open"}})
	r.must(true, "question.answer_batch", map[string]any{"answers": []any{map[string]any{"id": recs[0].ID, "picked": []any{domain.StepGetsText}, "notes": "take the blue one"}}})
	r.expect("the words, not the option", strings.Join(r.desk.sent, "|"), "take the blue one")
}

// renewed is a runner that gives steps to fresh agents.
type renewed struct {
	pipeline.Runner
	got []string
}

func (n *renewed) FreshAgent(run, step, note string) error {
	n.got = append(n.got, run+" "+step+" "+note)
	return nil
}

func TestTheOwnerGivesAStuckStepToAFreshAgent(t *testing.T) {
	r := newStepRig(t, nil)
	engine := &renewed{}
	r.d.pipeline = engine
	r.create("queue_entry", "e1", map[string]any{"title": "sock"})
	r.set("run", "r1", "values", map[string]any{"entryId": "e1"})
	if _, err := r.say(map[string]any{"doing": "washing", "holdup": "no soap", "stuck": true}); err != nil {
		t.Fatal(err)
	}
	recs, _ := r.st.List(t.Context(), domain.Query{Kind: "decision", Filters: map[string]string{"status": "open"}})
	if d := recs[0]; d.StringProp("runId") != "r1" || d.StringProp("queueEntryId") != "e1" {
		t.Errorf("the decision does not say what waits for it: %v", d.Props)
	}
	r.desk.sent = nil
	r.must(true, "decision.answer", map[string]any{"id": recs[0].ID, "picked": `["` + domain.StepFreshAgent + `"]`, "notes": "take the blue one"})
	r.expect("the engine is asked", strings.Join(engine.got, "|"), "r1 wash take the blue one")
	r.expect("the old agent gets nothing, and nobody waits any more", strings.Join(r.desk.sent, "|")+r.decisions(), "")
}

type following struct {
	pipeline.Runner
	runs []string
}

func (f following) Active() ([]string, error) { return f.runs, nil }

func TestARunThatARestartLeftBehindIsNotAsked(t *testing.T) {
	r := newStepRig(t, nil)
	r.d.pipeline = following{}
	r.expect("nobody follows it", r.at(10), "")
	r.d.pipeline = following{runs: []string{"r1"}}
	r.expect("somebody follows it", r.at(11), askDone)
}

// sleep lets the computer sleep from one minute of the step to another.
func (r *stepRig) sleep(from, to float64) {
	for _, minute := range []float64{from, to} {
		r.courier.tick(r.t.Context(), r.start.Add(time.Duration(minute*float64(time.Minute))), courierEvery)
	}
}

func TestTheTimeOfASleepDoesNotCountAsWaiting(t *testing.T) {
	r := newStepRig(t, nil)
	r.expect("before the sleep", r.at(30), askLong)
	r.sleep(31, 331)
	r.expect("awake again", r.at(331.5)+r.decisions(), "")
	r.courier = r.d.newCourier(r.desk) // the sleep stands in the records
	r.expect("9 minutes of it were awake", r.at(339)+r.decisions(), "")
	r.expect("the next question comes in its time", r.at(340), isStuck)
	r.expect("and now it is silent", r.decisions(), "Wash: its agent does not answer")

	// The rest that the owner gave the agent stands still in a sleep as well.
	plans, _ := r.st.OpenCheckIns(t.Context())
	r.set("check_in", plans[0].ID, "restUntil", r.start.Add(380*time.Minute).UTC().Format(time.RFC3339))
	r.sleep(350, 450)
	r.expect("it rests", r.at(451)+r.at(479), "")
	r.expect("and is asked again", r.at(480), isStuck)
}

func TestARoundThatComesLateIsNoSleep(t *testing.T) {
	r := newStepRig(t, nil)
	r.at(30)
	r.courier.tick(t.Context(), r.start.Add(31*time.Minute), courierEvery)
	r.courier.tick(t.Context(), r.start.Add(41*time.Minute), 10*time.Minute) // the computer was awake all the time
	r.expect("a silent agent is reported", r.decisions(), "Wash: its agent does not answer")
}

func TestBusyTimeAcrossASleepDoesNotSubtractSleepTwice(t *testing.T) {
	r := newStepRig(t, nil)
	r.set("harness", "codex", domain.KeepsTyping, false)
	r.desk.panes = []mux.PaneInfo{{ID: "p1", Alive: true, Harness: "codex", Status: "running"}}
	r.desk.busy = true

	// The first tick keeps a live monotonic timestamp in k.free.
	t0 := r.clock
	r.courier.tick(t.Context(), t0, courierEvery)
	t1 := t0.Add(10 * time.Minute)
	r.courier.tick(t.Context(), t1, t1.Sub(t0))

	// Five hours of sleep: wall time jumps five hours while awake time is one tick.
	t2 := t1.Add(5*time.Hour + courierEvery)
	r.courier.tick(t.Context(), t2, courierEvery)

	// Twenty more awake minutes (30 awake total): askLong waits and tellNotAsked reports busy time.
	t3 := t2.Add(20 * time.Minute)
	r.courier.tick(t.Context(), t3, t3.Sub(t2))
	t4 := t3.Add(2 * time.Second)
	r.courier.tick(t.Context(), t4, t4.Sub(t3))

	r.expect("the owner is told", r.decisions(), "Wash: its agent is busy and could not be asked")
	if text := r.details(); !strings.Contains(text, "busy for 30 minutes without a break") {
		t.Errorf("busy notice subtracted sleep twice: %s", text)
	}
}

func TestRestGrantedAfterWakeDoesNotInheritPreviousSleep(t *testing.T) {
	r := newStepRig(t, nil)
	// Place the step start ~331 minutes ago so the sleep before grant is 5 hours.
	r.start = time.Now().UTC().Truncate(time.Second).Add(-331 * time.Minute)
	plans, _ := r.st.OpenCheckIns(t.Context())
	r.set("check_in", plans[0].ID, "startedAt", r.start.Format(time.RFC3339))
	r.set("check_in", plans[0].ID, "since", r.start.Format(time.RFC3339))
	r.set("check_in", plans[0].ID, "dueAt", r.start.Add(10*time.Minute).Format(time.RFC3339))

	r.expect("before the sleep", r.at(30), askLong)
	r.courier.tick(t.Context(), r.start.Add(31*time.Minute), courierEvery)

	// The computer sleeps for 5 hours and wakes. Before the next courier scan processes that sleep,
	// the owner grants a 40-minute rest.
	r.must(true, "check_in.go_on", map[string]any{"runId": "r1", "stepId": "wash"})

	plans, _ = r.st.OpenCheckIns(t.Context())
	restFrom, restUntil := domain.CheckInTime(plans[0], "restFrom"), domain.CheckInTime(plans[0], "restUntil")
	if restFrom.IsZero() {
		t.Fatal("restFrom was not recorded")
	}
	if got := restUntil.Sub(restFrom); got != 40*time.Minute {
		t.Fatalf("initial rest duration = %v, want 40m", got)
	}

	// Now the keeper scans at wake (<= restFrom) and learns of the 5-hour sleep that ended before
	// the rest began.
	r.courier.tick(t.Context(), restFrom, courierEvery)

	plans, _ = r.st.OpenCheckIns(t.Context())
	restFrom, restUntil = domain.CheckInTime(plans[0], "restFrom"), domain.CheckInTime(plans[0], "restUntil")
	if got := restUntil.Sub(restFrom); got != 40*time.Minute {
		t.Fatalf("rest duration = %v, want 40m (previous sleep leaked into rest)", got)
	}
	r.expect("it rests for 40 minutes, not 5 hours and 40 minutes", r.atTime(restUntil.Add(-time.Minute))+r.decisions(), "")
	r.expect("and is asked right after the 40-minute rest", r.atTime(restUntil), isStuck)

	// A sleep that overlaps an active rest lengthens it only by the overlapping time.
	plans, _ = r.st.OpenCheckIns(t.Context())
	restFrom2 := restUntil.Add(20 * time.Minute)
	restUntil2 := restFrom2.Add(40 * time.Minute)
	r.set("check_in", plans[0].ID, "restFrom", restFrom2.Format(time.RFC3339))
	r.set("check_in", plans[0].ID, "restUntil", restUntil2.Format(time.RFC3339))
	sleepStart := restFrom2.Add(-10 * time.Minute)
	sleepEnd := restFrom2.Add(90 * time.Minute)
	r.courier.tick(t.Context(), sleepStart, sleepStart.Sub(restFrom))
	r.courier.tick(t.Context(), sleepEnd, courierEvery) // 10m before restFrom2, 90m overlapping the active rest
	extended := restUntil2.Add(90 * time.Minute)
	plans, _ = r.st.OpenCheckIns(t.Context())
	if got := domain.CheckInTime(plans[0], "restUntil"); !got.Equal(extended) {
		t.Fatalf("extended restUntil = %v, want %v", got, extended)
	}
	r.expect("only the overlapping sleep extends the rest", r.atTime(sleepEnd.Add(time.Minute))+r.atTime(extended.Add(-time.Minute)), "")
	r.expect("and is asked after the extended rest", r.atTime(extended), isStuck)
}
