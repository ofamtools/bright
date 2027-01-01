package queues

import (
	"encoding/json"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// data is a laundry: no name in it is one that the program could know.
type data struct {
	page.Snapshot
	found Found
	steps map[string][]page.StepResult // by run
	recs  []domain.Record
	off   string
	reads int
}

func (d data) Flag(key string, fallback bool) bool { return fallback && d.off != key }

func (data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d *data) QueueRecords() (Found, bool)                { return d.found, true }
func (d *data) Now() time.Time                             { return now }
func (d *data) Search() string                             { return "" }
func (d *data) FilterMode(string) domain.FilterModeSpec    { return domain.FilterModeSpec{} }
func (d *data) Starred(domain.Record) bool                 { return false }
func (d *data) PaneTitle(id string) string                 { return "title of " + id }
func (d *data) PaneAlive(id string) bool                   { return id == "p1" }
func (d *data) Steps(domain.Record) []page.Step            { return nil }
func (d *data) Text(r domain.Record, prop string) string   { return r.StringProp(prop) }
func (d *data) Current(r domain.Ref) (domain.Record, bool) { return d.Record(r) }

func (d *data) Run(r domain.Record) page.RunInfo {
	d.reads++
	return page.RunInfo{Results: d.steps[r.ID]}
}

func (d *data) Record(ref domain.Ref) (domain.Record, bool) {
	i := slices.IndexFunc(d.recs, func(r domain.Record) bool { return r.Ref() == ref })
	if i < 0 {
		return domain.Record{}, false
	}
	return d.recs[i], true
}

func (d *data) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range d.recs {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}

func (d *data) Schemas() []domain.NounSchema {
	return []domain.NounSchema{{Kind: "parcel", Plural: "Parcels", LabelProp: "title", Columns: []string{"title", "shelf"},
		Properties: []domain.PropertySpec{{Name: "title"}, {Name: "shelf", Label: "On the Shelf"}, {Name: "heat", Label: "Degrees"}}}}
}

func rec(kind, id string, age time.Duration, props map[string]any) domain.Record {
	return domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: now.Add(-age), UpdatedAt: now.Add(-age)}
}

func sock(id, state string, age time.Duration, props map[string]any) domain.Record {
	all := map[string]any{"title": "Sock " + id, "queueId": "basket", "state": state, "branch": "drawer/" + id, "paneId": "p1"}
	for k, v := range props {
		all[k] = v
	}
	return rec("queue_entry", id, age, all)
}

func laundry() *data {
	step := func(id, name, status, out string) page.StepResult {
		return page.StepResult{ID: id, Name: name, Status: status, Output: out, DurationMs: 3000}
	}
	d := &data{steps: map[string][]page.StepResult{
		"r1": {step("wash", "Wash", "passed", `{"heat":40,"sockIds":["a","b"]}`), step("dry", "Dry", "running", "half dry\n")},
		"r0": {step("wash", "Wash", "passed", "clean"), step("dry", "Dry", "passed", ""), step("fold", "Fold", "passed", "")},
		"s1": {step("carry", "Carry", "passed", ""), step("shelve", "Shelve", "passed", "")},
		"s2": {step("ring", "Ring the bell", "pending", "")},
	}}
	d.found = Found{
		Stamp:  1,
		Queues: []domain.Record{rec("queue", "basket", time.Hour, map[string]any{"title": "Basket", "starts": "by_key", "runPipelineId": "laundry"})},
		Entries: []domain.Record{
			sock("a", "taken", 9*time.Minute, map[string]any{"runId": "r1"}),
			sock("b", "ready", 3*time.Minute, map[string]any{"title": "A very long name of a sock that has a long story"}),
			sock("c", "waits_for_you", 2*time.Hour, map[string]any{"reason": "is it blue?"}),
			sock("d", "given_back", 3*24*time.Hour, map[string]any{"reason": "a hole\n✗ in the  heel", "runId": "r0", "paneId": "p2"}),
			sock("e", "done", 4*24*time.Hour, map[string]any{"runId": "r0", "text": "It is grey now"}),
		},
		Runs: []domain.Record{
			rec("run", "r1", time.Minute, map[string]any{"title": "Laundry", "pipelineId": "laundry", "status": "running"}),
			rec("run", "r0", time.Hour, map[string]any{"title": "Laundry", "pipelineId": "laundry", "status": "passed", "values": map[string]any{"queueId": "basket"}}),
			rec("run", "s1", 50*time.Minute, map[string]any{"title": "Cupboard", "status": "passed", "startedByRunId": "r0"}),
			rec("run", "s2", 40*time.Minute, map[string]any{"title": "Bell", "pipelineId": "bell", "status": "queued", "startedByRunId": "s1"}),
		},
	}
	d.recs = []domain.Record{
		rec("pipeline", "laundry", 0, map[string]any{"title": "Laundry"}),
		rec("pipeline", "bell", 0, map[string]any{"title": "Bell"}),
		rec("binding", "k", 0, map[string]any{"key": "B", "mode": "normal", "action": "pipeline.run", "label": "ring now", "args": map[string]any{"id": "bell"}}),
	}
	return d
}

type driver struct {
	*testing.T
	p    *Page
	s    *data
	w, h int
}

func open(t *testing.T, s *data, w, h int) *driver {
	d := &driver{t, Spec().New().(*Page), s, w, h}
	d.do(page.Settle{W: w, H: h})
	return d
}

func (d *driver) do(in page.Intent) []page.Effect { return d.p.Do(in, d.s) }

func (d *driver) screen() []string {
	scr := render.NewScreen(d.w, d.h)
	d.p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: d.w, H: d.h}, Live: true}, d.s)
	out := make([]string, d.h)
	for y := range out {
		var b strings.Builder
		for x := range d.w {
			if r := scr.CellAt(x, y).Rune; r != 0 {
				b.WriteRune(r)
			} else {
				b.WriteByte(' ')
			}
		}
		out[y] = strings.TrimRight(b.String(), " ")
	}
	return out
}

// at is the cell where a text starts in the first line that has it.
func (d *driver) at(text, in string) int {
	d.Helper()
	for _, l := range d.screen() {
		if strings.Contains(l, in) {
			if i := strings.Index(l, text); i >= 0 {
				return len([]rune(l[:i]))
			}
		}
	}
	d.Fatalf("no %q in a line with %q:\n%s", text, in, strings.Join(d.screen(), "\n"))
	return 0
}

func (d *driver) wants(texts ...string) {
	d.Helper()
	all := strings.Join(d.screen(), "\n")
	for _, t := range texts {
		if !strings.Contains(all, t) {
			d.Errorf("no %q on the page:\n%s", t, all)
		}
	}
}

func (d *driver) on(kind, id string) {
	d.Helper()
	d.p.reveal(domain.Ref{Kind: kind, ID: id})
	d.do(page.Settle{W: d.w, H: d.h})
}

func TestOneRowOfHeadsServesAllGroupsAndTheQueueNamesThem(t *testing.T) {
	d := open(t, laundry(), 140, 50)
	d.wants("IN THIS RUN  1", "NEXT  1", "WAITS FOR YOU  1", "GIVEN BACK  1", "EARLIER RUNS  1", "WHAT ")
	how, age := d.at("HOW IT IS", "HOW IT IS"), 0
	for _, l := range d.screen() {
		if strings.Contains(l, "HOW IT IS") {
			age = len([]rune(l))
		}
	}
	for text, in := range map[string]string{"at Dry": "drawer/a", "ready": "drawer/b", "is it blue?": "drawer/c", "a hole": "drawer/d", "done": "1h"} {
		if got := d.at(text, in); got != how {
			t.Errorf("%q starts at %d, its head at %d", text, got, how)
		}
	}
	for _, name := range []string{"drawer/a", "drawer/b", "drawer/c", "drawer/d"} {
		for _, l := range d.screen() {
			if strings.Contains(l, name) && len([]rune(l)) != age {
				t.Errorf("the age ends at %d and its head at %d: %s", len([]rune(l)), age, l)
			}
		}
	}

	d.s.found.Queues[0].Props["page"] = `{"run":"Load at {{wash.heat}}","entry":"Sock","groups":{"taken":"In the drum"},"notes":{"next":"when it is full"},"results":{"wash":"{{wash.sockIds}} socks"}}`
	d.s.found.Stamp++
	d.do(page.Settle{W: 140, H: 50})
	d.wants("Load at 40 at work: Dry", "SOCK ", "IN THE DRUM  1", "NEXT  1  when it is full", "2 socks")
}

func TestAStepShowsWhatItGaveUnderDeclaredNames(t *testing.T) {
	s := laundry()
	d := open(t, s, 140, 50)
	d.wants("heat 40 · sockIds 2", "half dry")
	s.found.Queues[0].Props["page"] = `{"makes":"parcel"}`
	s.found.Stamp++
	d.do(page.Settle{W: 140, H: 50})
	d.wants("Degrees 40 · sockIds 2")
}

func TestTheTriesAreATableAndTheReasonStaysText(t *testing.T) {
	d := open(t, laundry(), 100, 50)
	d.on("queue_entry", "d")
	d.do(page.Command{Name: "open"})
	d.wants("given back 3 days ago", "✗ in the  heel")
	if all := strings.Join(d.screen(), "\n"); strings.Contains(all, "HOW MABUCHII FOUND IT") {
		t.Errorf("a table without tries:\n%s", all)
	}
	d.s.found.Entries[3].Props["tries"] = []any{map[string]any{"what": "with the red one", "ok": true, "result": "stays white", "seconds": 61}}
	d.s.found.Stamp++
	d.do(page.Settle{W: 100, H: 50})
	d.wants("HOW MABUCHII FOUND IT", "✓ with the red one", "stays white", "1m 01s")
}

func TestTheCursorFollowsTheScreenInTwoColumns(t *testing.T) {
	d := open(t, laundry(), 140, 50)
	d.on("run", "r0")
	is := func(kind, id string) {
		t.Helper()
		if want := (target{kind, id}); d.p.now.on() != want {
			t.Fatalf("the cursor is on %v, want %v\n%s", d.p.now.on(), want, strings.Join(d.screen(), "\n"))
		}
	}
	down := func(n int) { d.do(page.Select{Index: d.p.now.cursor().At + n}) }
	is(onKey, "k") // what is still to come is first in line
	d.do(page.JumpRoot{Delta: -9})
	is(onStep, "s1/0")
	down(1)
	is(onStep, "s1/1")
	right := d.p.Facts(d.s).Extra["across"]
	d.do(page.Column{Step: -1})
	is(onStep, "r0/1")
	if left := d.p.Facts(d.s).Extra["across"]; left == right {
		t.Fatalf("the shell must see the step to the other column, got across=%q for both", left)
	}
	down(1)
	is(onStep, "r0/2")
	down(1) // below the columns there is one side only
	is(onEntry, "e")
	down(-1)
	is(onStep, "r0/2")
	d.do(page.Column{Step: 1})
	is(onStep, "s1/1")

	narrow := open(t, laundry(), 80, 50)
	narrow.on("run", "r0")
	if a, b := narrow.at("Fold", "Fold"), narrow.at("Carry", "Carry"); a != b {
		t.Errorf("the runs do not stand below each other: %d and %d", a, b)
	}
}

func TestAKeyReadsNothingAgain(t *testing.T) {
	d := open(t, laundry(), 140, 50)
	before := d.s.reads
	d.do(page.Select{Index: 3})
	d.do(page.Command{Name: "open"})
	d.do(page.Command{Name: "back"})
	d.do(page.Settle{W: 140, H: 50})
	if before == 0 || d.s.reads != before {
		t.Errorf("the keys read %d runs again after %d", d.s.reads-before, before)
	}
	d.s.found.Stamp++
	d.do(page.Settle{W: 140, H: 50})
	if d.s.reads == before {
		t.Error("a change was not read")
	}
}

func TestKeysAskForActions(t *testing.T) {
	d := open(t, laundry(), 140, 50)
	d.s.off = "pipelines.confirm_actions"
	run := func(action string, args map[string]any) page.Effect { return page.Run{Action: action, Args: args} }
	for _, c := range []struct {
		entry, command string
		want           page.Effect
	}{
		{"b", "start_now", run("queue.start", map[string]any{"id": "basket"})},
		{"b", "hold", run("queue.hold", map[string]any{"id": "basket", "on": true})},
		{"c", "close_entry", run("queue.close", map[string]any{"id": "c"})},
		{"d", "hand_in_again", run("queue.add", map[string]any{"queueId": "basket", "title": "Sock d", "branch": "drawer/d", "paneId": "p2"})},
		{"a", "output", page.Open{Ref: domain.Ref{Kind: "run", ID: "r1"}}},
		{"a", "steps", page.Open{Ref: domain.Ref{Kind: "pipeline", ID: "laundry"}}},
		{"a", "its_agent", page.Attach{Pane: "p1", OnAgents: true}},
		{"d", "its_agent", page.Status{Text: "No agent is at work on it now", IsErr: true}},
	} {
		d.on("queue_entry", c.entry)
		if got := d.do(page.Command{Name: c.command}); !reflect.DeepEqual(got, []page.Effect{c.want}) {
			t.Errorf("%s on %s: %+v, want %+v", c.command, c.entry, got, c.want)
		}
	}
	d.on("queue_entry", "b")
	ask, _ := d.do(page.Command{Name: "give_back"})[0].(page.Prompt)
	if ask.Action != "queue.give_back" || ask.Arg != "reason" || fmt.Sprint(ask.Args) != "map[id:b]" {
		t.Errorf("giving back asks %+v", ask)
	}
	d.on("run", "r0")
	d.s.recs[2].Props["args"] = map[string]any{"id": "bell", "loud": true}
	if got := d.do(page.Command{Name: "open"}); !reflect.DeepEqual(got, []page.Effect{page.Bound{Action: "pipeline.run", Args: map[string]any{"id": "bell", "loud": true}}}) {
		t.Errorf("the key of the bell does %+v", got)
	}
}

// A sock that came back gets a fresh agent, and the page goes along with it.
// TestARetryDoesNotLeaveAnOpenQuestionBehind: it is offered only when no run waits for the answer.
func TestARetryDoesNotLeaveAnOpenQuestionBehind(t *testing.T) {
	for status, want := range map[string]page.Effect{
		"needs_input": page.Status{Text: "It waits for your answer. Answer the open question first"},
		"cancelled":   page.Run{Action: "queue.put_back", Args: map[string]any{"id": "c"}},
	} {
		s := laundry()
		s.found.Entries[2].Props["readyRunId"] = "i1"
		s.found.Runs = append(s.found.Runs, rec("run", "i1", time.Minute, map[string]any{"title": "Iron", "status": status}))
		d := open(t, s, 140, 50)
		d.on("queue_entry", "c")
		got := d.do(page.Command{Name: "hand_in_again"})
		if status == "cancelled" {
			q, ok := got[0].(page.Confirm)
			if !ok || q.Target != "Sock c" || q.Detail != "drawer/c" {
				t.Fatalf("retry: %+v", got)
			}
			got = []page.Effect{q.Then}
		}
		if !reflect.DeepEqual(got, []page.Effect{want}) {
			t.Errorf("%s: %+v, want %+v", status, got, want)
		}
		d.do(page.Command{Name: "open"})
		if offered := strings.Contains(strings.Join(d.screen(), "\n"), "Retry this entry"); offered != (status == "cancelled") {
			t.Errorf("%s: retry offered is %v", status, offered)
		}
	}
}

func TestWhatCameBackIsFollowedToItsNextAgent(t *testing.T) {
	d := open(t, laundry(), 140, 50)
	d.on("queue_entry", "d")
	d.do(page.Command{Name: "open"})
	d.wants("Start a fresh agent on it", "See the output")
	if strings.Contains(strings.Join(d.screen(), "\n"), "Open the agent") {
		t.Error("its agent is shut down")
	}

	d.s.found.Stamp++
	d.s.found.Queues[0].Props["readyPipelineId"] = "soak"
	d.s.found.Entries = append(d.s.found.Entries, sock("d2", "getting_ready", 0, map[string]any{"branch": "drawer/d", "paneId": "p2", "replacesId": "d", "readyRunId": "m1"}))
	d.s.found.Runs = append(d.s.found.Runs,
		rec("run", "m1", time.Minute, map[string]any{"title": "Soak", "pipelineId": "soak", "status": "cancelled", "goesOnAs": "m2"}),
		rec("run", "m2", 0, map[string]any{"title": "Soak", "pipelineId": "soak", "status": "running", "goesOnFrom": "m1", "values": map[string]any{"queueId": "basket"}}))
	d.s.steps["m2"] = []page.StepResult{{ID: "mend", Name: "Mend", Status: "running", Pane: "p1"}}
	d.do(page.Settle{W: d.w, H: d.h})
	d.s.recs = append(d.s.recs, rec("decision", "q", 0, map[string]any{"title": "Mend is stuck: no wool", "status": "open", "queueEntryId": "d2"}))
	d.wants("Sock d2", "WHY IT CAME BACK BEFORE", "a hole", "Mend")
	for _, from := range []string{"d2", "d"} { // by the newest hand-in, and by the one before
		d.p.enter(place{onEntry, from})
		if got := d.do(page.Command{Name: "its_agent"}); !reflect.DeepEqual(got, []page.Effect{page.Attach{Pane: "p1", OnAgents: true}}) {
			t.Errorf("the agent of %s: %+v", from, got)
		}
	}
	d.p.enter(place{onEntry, "d2"})
	if got := d.do(page.Command{Name: "answer"}); !reflect.DeepEqual(got, []page.Effect{page.Open{Ref: domain.Ref{Kind: "decision", ID: "q"}}}) {
		t.Errorf("answering it opens %+v", got)
	}
	d.p.home()
	d.do(page.Settle{W: d.w, H: d.h})
	d.wants("Mend is stuck: no wool")
	if list := strings.Join(d.screen(), "\n"); strings.Contains(list, "Sock d ") || strings.Contains(list, "Soak  ") {
		t.Errorf("the old hand-in or the run of one entry stands in the list:\n%s", list)
	}
}

func TestAnEmptyQueueSaysHowSomethingGetsIn(t *testing.T) {
	s := laundry()
	s.found.Entries, s.found.Runs = nil, nil
	open(t, s, 80, 24).wants("Empty. In the folder of the work: mabu queue add")
}

func TestJReachesTheEndOfALongEntry(t *testing.T) {
	d := open(t, laundry(), 80, 14)
	d.on("queue_entry", "d")
	d.do(page.Command{Name: "open"})
	d.do(page.Select{Index: 999})
	d.wants("handed in by title of p2")
	d.do(page.Select{Index: 0})
	d.wants("given back 3 days ago")
}

func TestARunThatWaitsSaysForWhomAndSinceWhen(t *testing.T) {
	bell := rec("run", "s2", 0, map[string]any{"status": "queued", "summary": `Waits until "Laundry" is done`, "waitsSince": now.Add(-3 * time.Hour).Format(time.RFC3339)})
	if words, _ := runWords(run{rec: bell}, now); words != `waits 3 hours until "Laundry" is done` {
		t.Error(words)
	}
}

func TestOldAndForeignRunsAreLeftOut(t *testing.T) {
	s := laundry()
	runs := append(s.found.Runs, rec("run", "other", 0, map[string]any{"pipelineId": "garden"}))
	for i := range 60 {
		runs = append(runs, rec("run", fmt.Sprint("old", i), 1000*time.Hour, map[string]any{"pipelineId": "laundry"}))
	}
	got := map[string]bool{}
	for _, r := range Near(s.found.Queues, s.found.Entries, runs) {
		got[r.ID] = true
	}
	if !got["r0"] || !got["s1"] || !got["s2"] || got["other"] || len(got) != 42 {
		t.Errorf("kept %d runs: %v", len(got), got)
	}
}

// Nothing stands there without the word what it waits for, and nothing is said that is not so.
func TestEveryEntrySaysWhatItWaitsFor(t *testing.T) {
	alone := func(props map[string]any) *data {
		s := laundry()
		s.recs[0].Props["runs"] = domain.RunsOne
		s.found.Entries = []domain.Record{sock("b", "getting_ready", 5*time.Hour, props)}
		return s
	}
	for what, c := range map[string]struct {
		s     *data
		queue map[string]any
		want  string
	}{
		"held":         {alone(nil), map[string]any{"held": true}, "waits: the queue is held"},
		"no turn":      {alone(nil), map[string]any{"readyPipelineId": "laundry"}, "waits for its turn: Laundry does one at a time"},
		"newer":        {alone(map[string]any{"reason": "It has a newer commit"}), nil, "It has a newer commit"},
		"left over":    {alone(map[string]any{"state": "ready", "goesAlong": true, "reason": "Laundry left it"}), nil, "ready, goes along with the next"},
		"cannot look":  {alone(map[string]any{"state": "ready", "reason": "Its branch cannot be read"}), nil, "ready: Its branch cannot be read"},
		"not told":     {alone(map[string]any{"state": "given_back", "told": "Not told yet: no door", "tellAgainAt": now.Format(time.RFC3339Nano)}), nil, "Not told yet: no door. Mabuchii tries it again at"},
		"why it is so": {alone(map[string]any{"state": "ready", "goesAlong": true, "reason": "Laundry left it"}), nil, "Why            Laundry left it"},
	} {
		for k, v := range c.queue {
			c.s.found.Queues[0].Props[k] = v
		}
		d := open(t, c.s, 140, 50)
		d.on("queue_entry", "b")
		t.Log(what)
		d.wants(c.want)
	}

	// Another queue has the only turn.
	s := alone(map[string]any{"state": "ready", "readyAt": now.Add(-time.Minute).Format(time.RFC3339Nano)})
	s.found.Queues[0].Props["starts"] = domain.QueueAtOnce
	s.found.Runs = s.found.Runs[:1]
	s.found.Runs[0].Props["values"] = map[string]any{"queueId": "other"}
	open(t, s, 140, 50).wants("Starts when Laundry is through: only one at a time")

	// One is ready and another one is on its way.
	s = alone(map[string]any{"state": "ready", "readyAt": now.Add(-time.Minute).Format(time.RFC3339Nano)})
	s.found.Queues[0].Props["starts"], s.found.Queues[0].Props["readyPipelineId"] = domain.QueueAfterPause, "iron"
	s.found.Entries = append(s.found.Entries, sock("a", "getting_ready", time.Hour, map[string]any{"readyRunId": "i1"}))
	s.found.Runs = append(s.found.Runs[1:], rec("run", "i1", time.Minute, map[string]any{"title": "Iron", "pipelineId": "iron", "status": "running"}))
	open(t, s, 140, 50).wants("Starts when 1 more is ready, at the latest " + now.Add(9*time.Minute).Local().Format("15:04"))

	// Given back: the run that has it still did not go on without it.
	s = laundry()
	s.found.Entries[3].Props["runId"] = "r1"
	s.found.Entries = s.found.Entries[3:4]
	d := open(t, s, 140, 50)
	d.on("queue_entry", "d")
	d.do(page.Command{Name: "open"})
	if all := strings.Join(d.screen(), "\n"); strings.Contains(all, "without it") {
		t.Errorf("nothing went on yet:\n%s", all)
	}
}

func TestWordsThatOverlapAreCutBetweenCharacters(t *testing.T) {
	said := func(cells []cell, from, to int) string {
		var b strings.Builder
		for _, w := range sliceWords(placedCells(cells, 40), from, to, false) {
			b.WriteString(w.Text)
		}
		return b.String()
	}
	over := []cell{{x: 0, w: 6, text: "abcdef"}, {x: 2, w: 3, text: "xyz"}, {x: 4, w: 10, text: "·─…✓✗│end"}}
	if got := said(over, 0, 40); got != "abcdef…✓✗│end" {
		t.Errorf("a covered cell is left out and the next one goes on after it: %q", got)
	}
	if got := said([]cell{{x: 0, w: 10, text: "日本語"}}, 1, 40); got != " 本語" {
		t.Errorf("half of a wide character is a blank: %q", got)
	}
}

func TestKeptPlacesHaveTheirOldNames(t *testing.T) {
	d := open(t, laundry(), 120, 40)
	d.p.open, d.p.now.at = place{onRun, "r"}, target{onStep, "r/1"}
	raw, err := json.Marshal(d.p.Keep(d.s))
	if want := `"now":{"open":{"kind":"run","id":"r"},"at":{"kind":"step","id":"r/1"}}`; err != nil || !strings.Contains(string(raw), want) {
		t.Errorf("kept %s, want %s in it (%v)", raw, want, err)
	}
}

func TestConfirmQueueChanges(t *testing.T) {
	s := laundry()
	s.found.Entries = append(s.found.Entries, sock("other", "ready", time.Minute, map[string]any{"queueId": "other"}))
	d := open(t, s, 140, 50)
	for _, c := range []struct{ entry, command, action, target, detail string }{
		{"b", "start_now", "queue.start", "Basket", ""},
		{"b", "hold", "queue.hold", "Basket", ""},
		{"c", "close_entry", "queue.close", "Sock c", "drawer/c"},
		{"d", "hand_in_again", "queue.add", "Sock d", "drawer/d"},
	} {
		d.on("queue_entry", c.entry)
		got := d.do(page.Command{Name: c.command})
		if len(got) != 1 {
			t.Fatalf("%s: %v", c.command, got)
		}
		q, ok := got[0].(page.Confirm)
		run, _ := q.Then.(page.Run)
		if !ok || run.Action != c.action || q.Target != c.target || q.Detail != c.detail || q.ConfirmLabel == "" || q.CancelLabel == "" {
			t.Errorf("%s: %+v", c.command, got)
		}
		if c.command == "start_now" && (!strings.Contains(q.Body, "1") || !strings.Contains(q.Body, "A very long name") || !strings.Contains(q.Body, "drawer/b") || strings.Contains(q.Body, "drawer/other")) {
			t.Errorf("ready list: %q", q.Body)
		}
	}
	d.on("run", "r0")
	q, _ := d.do(page.Command{Name: "open"})[0].(page.Confirm)
	start, _ := q.Then.(page.Bound)
	if q.Target != "Bell" || start.Action != "pipeline.run" || start.Args["id"] != "bell" {
		t.Errorf("start binding: %+v", q)
	}
	s = laundry()
	s.found.Queues[0].Props["held"] = true
	q, _ = open(t, s, 140, 50).do(page.Command{Name: "hold"})[0].(page.Confirm)
	run, _ := q.Then.(page.Run)
	if q.ConfirmLabel != "Resume" || run.Action != "queue.hold" || run.Args["on"] != false {
		t.Errorf("resume: %+v", q)
	}
}

func TestQueuesFactsExposeFocusedStepAndAnswerRecords(t *testing.T) {
	s := laundry()
	s.recs = append(s.recs, domain.Record{
		Kind: "step", ID: "dry",
		Props: map[string]any{"name": "Dry", "stepKind": "shell", "command": "make dry"},
	})
	s.found.Entries[3].Props["commit"] = "abc1234"
	ans := rec("answer", "ans-1", 30*time.Minute, map[string]any{
		"title": "Approved", "answer": "approve", "stepId": "dry", "runId": "r0", "branch": "drawer/d", "commit": "abc1234",
	})
	s.found.Answers = append(s.found.Answers, ans)
	s.recs = append(s.recs, ans)
	d := open(t, s, 140, 50)

	// Focusing a step row exposes the matching step record with live execution metadata.
	d.p.open = place{onRun, "r0"}
	d.p.lay(d.s)
	if !d.p.now.find(target{onStep, "r0/1"}) {
		t.Fatal("step target r0/1 not found on run view")
	}
	f := d.p.Facts(d.s)
	if !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "step", ID: "dry"}) || f.Focused.StringProp("runId") != "r0" || f.Focused.StringProp("command") != "make dry" {
		t.Fatalf("onStep focused = %v (has=%v) props=%v, want step:dry", f.Focused.Ref(), f.HasFocused, f.Focused.Props)
	}

	// Focusing an answer row inside an entry's history exposes the answer record.
	d.p.open = place{onEntry, "d"}
	d.p.lay(d.s)
	if !d.p.now.find(target{onMade, "answer/" + ans.ID}) {
		t.Fatalf("answer target %q not found on entry view", ans.ID)
	}
	if f = d.p.Facts(d.s); !f.HasFocused || f.Focused.Ref() != ans.Ref() {
		t.Fatalf("answer row focused = %v (has=%v), want %v", f.Focused.Ref(), f.HasFocused, ans.Ref())
	}
}

func TestTagWorkQueueWaitingRecordsShowChecklistsNotStandaloneTasks(t *testing.T) {
	q := rec("queue", "queue-ready", time.Hour, map[string]any{
		"title":       "Ready Work Queue",
		"queueKind":   "tag_work",
		"matchTags":   []string{"ready"},
		"sourceKinds": []string{"checklist", "checklist_item"},
	})
	s := &data{
		found: Found{Stamp: 1, Queues: []domain.Record{q}},
		recs: []domain.Record{
			rec("checklist", "cl-ready", time.Hour, map[string]any{"title": "Focus List", "tags": []string{"ready"}, "states": []string{"open", "done"}}),
			rec("task", "t-in-focus", time.Minute, map[string]any{"title": "Open focus item", "checklistId": "cl-ready", "status": "open"}),
			rec("checklist", "cl-empty", time.Hour, map[string]any{"title": "Empty Tagged List", "tags": []string{"ready"}, "states": []string{"open", "done"}}),
			rec("checklist", "cl-other", time.Hour, map[string]any{"title": "Other List", "states": []string{"open", "done"}}),
			rec("checklist_item", "ci-ready", time.Minute, map[string]any{"title": "Direct checklist item", "checklistId": "cl-other", "state": "open", "tags": []string{"ready"}}),
			rec("checklist_item", "ci-migrated", time.Minute, map[string]any{"title": "Migrated ghost", "checklistId": "cl-other", "state": "open", "tags": []string{"ready"}, "migratedToTaskId": "t-done"}),
			rec("task", "t-standalone", time.Minute, map[string]any{"title": "Standalone legacy task", "status": "todo", "tags": []string{"ready"}}),
		},
	}
	v := view{b: readBoard(s.found, s), s: s, w: 120}
	got := v.tagQueueWaitingRecords(q)
	var refs []string
	for _, r := range got {
		refs = append(refs, r.Ref().String())
	}
	want := []string{"checklist:cl-ready", "checklist_item:ci-ready"}
	if !slices.Equal(refs, want) {
		t.Fatalf("tagQueueWaitingRecords = %v, want %v", refs, want)
	}
}
