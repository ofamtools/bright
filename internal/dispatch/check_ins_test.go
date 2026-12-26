package dispatch

import (
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/store"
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
	r.desk.sent = nil
	at := r.start.Add(time.Duration(minute * float64(time.Minute)))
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
)

func TestAStepIsAskedUntilItIsDone(t *testing.T) {
	r := newStepRig(t, nil)
	for _, c := range []struct {
		minute    float64
		got, asks string
	}{
		{9.8, "", ""}, {10, askDone, ""}, {15, "", ""}, {20, askDone, ""}, {30, askLong, ""}, {35, "", ""},
		{40, askLong, "Wash: its agent does not answer"}, {50, askLong, "Wash: its agent does not answer"},
	} {
		r.expect("asked", r.at(c.minute), c.got)
		r.expect("the owner is asked", r.decisions(), c.asks)
	}
	if last := r.desk.sent[0]; !strings.Contains(last, `bright check_in answer --runId "r1" --stepId "wash" --paneId "p1" --token tok --doing`) {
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
	r.expect("after a long rest", r.at(85), askLong)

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

func TestABusyAgentIsNotInterrupted(t *testing.T) {
	r := newStepRig(t, nil)
	r.desk.busy = true
	r.expect("busy", r.at(10)+r.at(20), "")
	r.expect("one waits, and one is planned", r.states(), "waiting planned")
	r.expect("busy", r.at(30)+r.at(40), "")
	r.expect("the later question took its place", r.states(), "dropped waiting planned")
	r.expect("nobody was asked, so nobody is silent", r.decisions(), "")
	r.desk.busy = false
	r.expect("free", r.at(47), askLong)
	recs, _ := r.st.CheckInsOf(t.Context(), "tok")
	if _, err := r.st.Patch(t.Context(), recs[1].Ref(), map[string]any{"askedAt": r.start.Add(47 * time.Minute).UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	r.expect("it was asked only just now", r.at(50), "")
	r.expect("the one after that", r.at(60), askLong)

	// A question that waits does not go out when the step ends first.
	r.desk.busy = true
	r.at(70)
	r.set("run", "r1", "status", "cancelled")
	r.desk.busy = false
	r.expect("cancelled", r.at(71), "")
	r.expect("nothing is left", r.states(), "dropped asked asked dropped")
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
	r := newStepRig(t, map[string]any{"askDoneAfter": []any{2}, "askDoneText": "Clean yet?", "askLongAfter": 5, "askLongEvery": 3})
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
	for _, name := range []string{"noCheckIns", "askDoneAfter", "askDoneText", "askLongAfter", "askLongEvery", "askLongText"} {
		if _, has := noun.NounSchema().PropertySpec(name); !has {
			t.Errorf("a step has no %s", name)
		}
	}
	if err := store.SeedDefaults(t.Context(), r.st); err != nil {
		t.Fatal(err)
	}
}
