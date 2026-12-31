package dispatch

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// fakeDesk is a pane that the test controls.
type fakeDesk struct {
	mux.Backend
	sent            []string
	typed, busy, at bool
	asks            bool
	typedAtWork     int // how many texts went to a busy agent
	away            time.Duration
	draft           string         // what typed stands for, if it is known exactly
	panes           []mux.PaneInfo // instead of p1
	to              []string       // the pane of each sent text
	during          func()         // runs once, right before the courier sends
}

func (f *fakeDesk) Get(id string) (mux.PaneInfo, bool) {
	for _, p := range f.List() {
		if p.ID == id {
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}
func (f *fakeDesk) List() []mux.PaneInfo {
	if f.panes != nil {
		return f.panes
	}
	return []mux.PaneInfo{{ID: "p1", Title: "Worker", Alive: true}}
}
func (f *fakeDesk) Spawn(opts mux.SpawnOptions) (mux.PaneInfo, error) {
	info := mux.PaneInfo{ID: cmp.Or(opts.ID, "p-spawned"), Title: opts.Title, Harness: opts.Harness, Model: opts.Model, Command: opts.Command, Cwd: opts.Cwd, Status: "running", Alive: true}
	f.panes = append(f.List(), info)
	return info, nil
}
func (f *fakeDesk) Close(id string) error {
	f.panes = slices.DeleteFunc(f.List(), func(p mux.PaneInfo) bool { return p.ID == id })
	return nil
}
func (f *fakeDesk) Attended(string) bool { return f.at }
func (f *fakeDesk) Ready(string) bool    { return !f.busy && !f.asks }
func (f *fakeDesk) BoxEmpty(string) bool {
	if run := f.during; run != nil {
		f.during = nil
		run()
	}
	return !f.typed
}
func (f *fakeDesk) Asking(string) bool          { return f.asks }
func (f *fakeDesk) AwayFor() time.Duration      { return f.away }
func (f *fakeDesk) Draft(string) (string, bool) { return f.draft, f.typed && f.draft != "" }
func (f *fakeDesk) ClearDraft(_, want string) bool {
	f.typed, f.draft = false, ""
	f.sent = append(f.sent, "-"+want)
	return true
}
func (f *fakeDesk) PutDraft(_, text string) bool {
	if f.typed {
		return false
	}
	f.typed, f.draft = true, text
	f.sent = append(f.sent, "+"+text)
	return true
}
func (f *fakeDesk) Deliver(pane, text string, _, force bool) (bool, error) {
	if f.typed && !force {
		return false, nil
	}
	f.to = append(f.to, pane)
	f.sent = append(f.sent, text)
	return true, nil
}
func (f *fakeDesk) DeliverAtWork(pane, text string) (bool, error) {
	f.typedAtWork++
	return f.Deliver(pane, text, true, false)
}
func (f *fakeDesk) SendLine(_, text string, _ bool) error {
	f.sent = append(f.sent, "raw "+text)
	return nil
}

type messageRig struct {
	t       *testing.T
	st      *store.Store
	d       *Dispatcher
	desk    *fakeDesk
	courier *Courier
	owner   bool
	clock   time.Time
}

func newMessageRig(t *testing.T) *messageRig {
	t.Helper()
	t.Setenv("MABUCHII_PANE_ID", "")
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	r := &messageRig{t: t, st: st, desk: &fakeDesk{}, clock: time.Now()}
	if _, err := st.Create(t.Context(), "pane", "p1", map[string]any{"title": "Worker", "runStatus": "idle"}); err != nil {
		t.Fatal(err)
	}
	r.d = New(st, catalog.NewDefault(), r.desk, nil)
	r.d.SetOwner(func() bool { return r.owner })
	r.courier = r.d.newCourier(r.desk)
	r.set("setting", "helpers.stagger_sec", "value", 0)
	r.set("setting", domain.MessageQueueSetting, "value", domain.QueueAsk)
	return r
}

func (r *messageRig) run(ctx context.Context, owner bool, action string, args map[string]any) (Result, error) {
	r.owner = owner
	defer func() { r.owner = false }()
	return r.d.Execute(ctx, action, args)
}

func (r *messageRig) must(owner bool, action string, args map[string]any) Result {
	r.t.Helper()
	res, err := r.run(r.t.Context(), owner, action, args)
	if err != nil {
		r.t.Fatalf("%s: %v", action, err)
	}
	return res
}

func (r *messageRig) send(owner bool, text string) Result {
	r.t.Helper()
	return r.must(owner, "pane.send", map[string]any{"id": "p1", "text": text})
}

func (r *messageRig) rounds(want ...string) {
	r.t.Helper()
	for range 3 {
		r.clock = r.clock.Add(time.Minute)
		r.courier.round(r.t.Context(), r.clock)
	}
	if got := strings.Join(r.desk.sent, "|"); got != strings.Join(want, "|") {
		r.t.Fatalf("the pane got %q, want %q", got, want)
	}
}

func (r *messageRig) state(id string) string {
	r.t.Helper()
	rec, err := r.st.Get(r.t.Context(), domain.Ref{Kind: "message", ID: id})
	if err != nil {
		r.t.Fatal(err)
	}
	return rec.StringProp("state")
}

func (r *messageRig) set(kind, id, key string, value any) {
	r.t.Helper()
	if _, err := r.st.SetProperty(r.t.Context(), domain.Ref{Kind: kind, ID: id}, key, value); err != nil {
		r.t.Fatal(err)
	}
}

func TestAgentMessageWaitsForTheOwnersOkay(t *testing.T) {
	r := newMessageRig(t)
	res := r.send(false, "from an agent")
	msg, _ := res.Data.(domain.Record)
	if msg.Kind != "message" || !strings.Contains(res.Message, "waiting for the owner's okay") || !strings.Contains(res.Message, msg.ID) {
		t.Fatalf("unclear answer: %+v", res)
	}
	if again, _ := r.send(false, "from an agent").Data.(domain.Record); again.ID != msg.ID {
		t.Fatal("a second try made a second message")
	}
	r.rounds()

	id := map[string]any{"id": msg.ID}
	if _, err := r.run(t.Context(), false, "message.approve", id); err == nil {
		t.Fatal("an agent gave the okay")
	}
	if _, err := r.run(domain.WithOrigin(t.Context(), "Rule"), true, "message.approve", id); err == nil {
		t.Fatal("a rule gave the okay")
	}
	r.set("message", msg.ID, "state", domain.MessageApproved)
	r.rounds()
	if got := r.state(msg.ID); got != domain.MessageWaiting {
		t.Fatalf("a faked okay left it %s", got)
	}

	// The okay with the owner's text still in the box: nothing is mixed.
	r.desk.typed = true
	r.must(true, "message.approve", id)
	r.rounds()
	r.desk.typed, r.desk.busy = false, true
	r.rounds()
	r.desk.busy = false
	r.rounds("from an agent")
	if got := r.state(msg.ID); got != domain.MessageSent {
		t.Fatalf("state %s after sending", got)
	}
	turns, _ := r.st.List(t.Context(), domain.Query{Kind: "turn"})
	if len(turns) != 1 || turns[0].StringProp("prompt") != "from an agent" {
		t.Fatalf("turns: %v", turns)
	}
	r.set("message", msg.ID, "state", domain.MessageApproved) // as an undo does
	r.rounds("from an agent")
}

func TestApprovedTextIsTheTextThatWasRead(t *testing.T) {
	r := newMessageRig(t)
	msg := r.send(false, "good").Data.(domain.Record)
	r.must(false, "message.edit", map[string]any{"id": msg.ID, "text": "bad"})
	if _, err := r.run(t.Context(), true, "message.approve", map[string]any{"id": msg.ID, "text": "good"}); err == nil {
		t.Fatal("the okay went to a text that nobody read")
	}
	r.must(true, "message.approve", map[string]any{"id": msg.ID, "text": "bad"})
	r.set("message", msg.ID, "text", "worse")
	r.rounds()
	r.must(true, "message.drop", map[string]any{"id": msg.ID})
	r.rounds()
}

func TestOwnersTextGoesAtOnceButNeverMixes(t *testing.T) {
	r := newMessageRig(t)
	if res := r.send(true, "one"); res.Data.(domain.Record).Kind != "turn" {
		t.Fatalf("got %+v", res)
	}
	r.desk.typed, r.desk.busy = true, true
	first := r.send(true, "two").Data.(domain.Record)
	r.send(true, "three")
	r.rounds("one")
	r.desk.typed = false
	r.rounds("one", "two", "three")

	r.desk.typed = true
	stuck := r.send(true, "four").Data.(domain.Record)
	r.must(true, "message.approve", map[string]any{"id": stuck.ID, "now": true})
	r.rounds("one", "two", "three", "four")
	if first.StringProp("from") != "You" {
		t.Fatalf("from %q", first.StringProp("from"))
	}
}

func TestQueueModes(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		r := newMessageRig(t)
		r.set("setting", domain.MessageQueueSetting, "value", domain.QueueOff)
		r.desk.typed = true
		r.send(false, "a")
		r.rounds("raw a")
	})
	t.Run("when away", func(t *testing.T) {
		r := newMessageRig(t)
		r.set("setting", domain.MessageQueueSetting, "value", domain.QueueAway)
		r.desk.at = true
		res := r.send(false, "a")
		if !strings.Contains(res.Message, "goes by itself") || strings.Contains(res.Message, "owner") {
			t.Fatalf("the sender reads %q", res.Message)
		}
		r.send(false, "b")
		waits := func(why string) {
			t.Helper()
			r.rounds()
			rec, _ := r.st.Get(t.Context(), res.Data.(domain.Record).Ref())
			if got := rec.StringProp("note"); got != why {
				t.Fatalf("it waits for %q, want %q", got, why)
			}
		}
		waits("The owner is typing in that pane")
		r.desk.at, r.desk.asks = false, true
		waits("That agent is asking the owner something")
		r.desk.asks, r.desk.busy = false, true
		waits("That agent is at work")
		r.desk.busy, r.desk.typed = false, true
		waits("Unsent text is in that input box")
		r.desk.typed = false
		r.rounds("a", "b")
	})
	t.Run("own mode of the pane", func(t *testing.T) {
		r := newMessageRig(t)
		r.set("setting", domain.MessageQueueSetting, "value", domain.QueueOff)
		r.set("pane", "p1", "messageQueue", domain.QueueAsk)
		r.send(false, "a")
		r.rounds()
	})
	t.Run("let through", func(t *testing.T) {
		r := newMessageRig(t)
		if _, err := r.run(t.Context(), false, "message.let_through", nil); err == nil {
			t.Fatal("an agent let messages through")
		}
		r.send(false, "a")
		r.must(true, "message.let_through", nil)
		r.rounds("a")
		r.must(true, "message.let_through", nil)
		r.send(false, "b")
		r.rounds("a")
	})
}

func TestTextThatNobodySentByHandWaits(t *testing.T) {
	r := newMessageRig(t)
	for _, origin := range []string{"Schedule: Nightly", "Rule: Done", "Pipeline"} {
		ctx := domain.WithOrigin(t.Context(), origin)
		res, err := r.run(ctx, true, "pane.send", map[string]any{"id": "p1", "text": origin})
		if err != nil {
			t.Fatal(err)
		}
		if rec := res.Data.(domain.Record); rec.StringProp("state") != domain.MessageWaiting || rec.StringProp("from") != origin {
			t.Fatalf("%s: %v", origin, rec.Props)
		}
	}
	r.rounds()
}

func TestDraftIsSetAsideWhileTheOwnerIsAway(t *testing.T) {
	setup := func(t *testing.T) *messageRig {
		r := newMessageRig(t)
		r.set("setting", domain.MessageQueueSetting, "value", domain.QueueAway)
		r.desk.typed, r.desk.draft, r.desk.away = true, "half a prompt", draftAway
		r.send(false, "a")
		r.send(false, "b")
		return r
	}
	t.Run("saved and put back", func(t *testing.T) {
		r := setup(t)
		r.desk.away = draftAway - time.Second
		r.rounds()
		r.desk.away = draftAway
		r.courier.round(t.Context(), r.clock)
		pane, _ := r.st.Get(t.Context(), domain.Ref{Kind: "pane", ID: "p1"})
		if got := pane.StringProp(domain.SavedDraft); got != "half a prompt" {
			t.Fatalf("saved %q", got)
		}
		r.courier = r.d.newCourier(r.desk) // a daemon upgrade in between
		r.rounds("-half a prompt", "a", "b", "+half a prompt")
		pane, _ = r.st.Get(t.Context(), pane.Ref())
		if got := pane.StringProp(domain.SavedDraft); got != "" || r.desk.draft != "half a prompt" {
			t.Fatalf("still saved %q, in the box %q", got, r.desk.draft)
		}
	})
	t.Run("not known exactly", func(t *testing.T) {
		r := setup(t)
		r.desk.draft = ""
		r.rounds()
	})
	t.Run("setting off", func(t *testing.T) {
		r := setup(t)
		r.set("setting", domain.SetDraftAsideSetting, "value", false)
		r.rounds()
	})
}

func TestPaneSendIdempotencyKey(t *testing.T) {
	r := newMessageRig(t)
	r.desk.panes = []mux.PaneInfo{
		{ID: "p1", Title: "Worker 1", Alive: true},
		{ID: "p2", Title: "Worker 2", Alive: true},
	}
	if _, err := r.st.Create(t.Context(), "pane", "p2", map[string]any{"title": "Worker 2", "runStatus": "idle"}); err != nil {
		t.Fatal(err)
	}

	// 1. Immediate owner delivery persists idempotencyKey on the turn and dedupes retries.
	first := r.must(true, "pane.send", map[string]any{"id": "p1", "text": "run build", "idempotencyKey": "Key-1"})
	turn1, ok := first.Data.(domain.Record)
	if !ok || turn1.Kind != "turn" || turn1.StringProp("idempotencyKey") != "Key-1" {
		t.Fatalf("first pane.send turn = %+v", first.Data)
	}
	dup := r.must(true, "pane.send", map[string]any{"id": "p1", "text": "run build", "idempotencyKey": "Key-1"})
	dupRec, ok := dup.Data.(domain.Record)
	if !ok || dupRec.ID != turn1.ID {
		t.Fatalf("deduped pane.send returned %+v, want %s", dup.Data, turn1.ID)
	}
	if dup.Meta["deduped"] != true || !strings.Contains(dup.Message, "Key-1") {
		t.Fatalf("expected deduped metadata and informative message, got %+v", dup)
	}
	if len(r.desk.sent) != 1 {
		t.Fatalf("expected 1 PTY delivery, got %d (%v)", len(r.desk.sent), r.desk.sent)
	}

	// 2. Different key (including case difference) and different pane deliver normally.
	diffCase := r.must(true, "pane.send", map[string]any{"id": "p1", "text": "run build", "idempotencyKey": "key-1"})
	if diffCase.Data.(domain.Record).ID == turn1.ID || diffCase.Meta["deduped"] == true {
		t.Fatalf("case-distinct key should deliver normally: %+v", diffCase)
	}
	otherPane := r.must(true, "pane.send", map[string]any{"id": "p2", "text": "run build", "idempotencyKey": "Key-1"})
	if otherPane.Data.(domain.Record).ID == turn1.ID || otherPane.Meta["deduped"] == true {
		t.Fatalf("same key on another pane should deliver normally: %+v", otherPane)
	}

	// 3. Empty key delivers every time without deduplicating.
	empty1 := r.must(true, "pane.send", map[string]any{"id": "p1", "text": "repeat me"})
	empty2 := r.must(true, "pane.send", map[string]any{"id": "p1", "text": "repeat me"})
	if empty1.Data.(domain.Record).ID == empty2.Data.(domain.Record).ID {
		t.Fatal("empty idempotencyKey should not deduplicate")
	}
	if len(r.desk.sent) != 5 {
		t.Fatalf("expected 5 PTY deliveries, got %d (%v)", len(r.desk.sent), r.desk.sent)
	}

	// 4. Queued agent pane.send persists idempotencyKey on message and dedupes both before and after courier delivery.
	queued := r.must(false, "pane.send", map[string]any{"id": "p1", "text": "queued work", "idempotencyKey": "q-key-1"})
	msgRec, ok := queued.Data.(domain.Record)
	if !ok || msgRec.Kind != "message" || msgRec.StringProp("idempotencyKey") != "q-key-1" {
		t.Fatalf("queued pane.send message = %+v", queued.Data)
	}
	queuedDup := r.must(false, "pane.send", map[string]any{"id": "p1", "text": "queued work", "idempotencyKey": "q-key-1"})
	if queuedDup.Data.(domain.Record).ID != msgRec.ID || queuedDup.Meta["deduped"] != true {
		t.Fatalf("expected queued dedupe to return %s, got %+v", msgRec.ID, queuedDup)
	}
	r.must(true, "message.approve", map[string]any{"id": msgRec.ID})
	r.rounds("run build", "run build", "run build", "repeat me", "repeat me", "queued work")

	afterSentDup := r.must(false, "pane.send", map[string]any{"id": "p1", "text": "queued work", "idempotencyKey": "q-key-1"})
	if afterSentDup.Meta["deduped"] != true {
		t.Fatalf("expected post-delivery dedupe, got %+v", afterSentDup)
	}
	if len(r.desk.sent) != 6 {
		t.Fatalf("expected still 6 PTY deliveries after post-delivery retry, got %d", len(r.desk.sent))
	}
}

func TestMessageSendIdempotencyKey(t *testing.T) {
	r := newMessageRig(t)
	r.desk.panes = []mux.PaneInfo{
		{ID: "p1", Title: "Worker 1", Alive: true},
		{ID: "p2", Title: "Worker 2", Alive: true},
	}
	if _, err := r.st.Create(t.Context(), "pane", "p2", map[string]any{"title": "Worker 2", "runStatus": "idle"}); err != nil {
		t.Fatal(err)
	}

	// 1. Queued agent message.send persists idempotencyKey and dedupes retries.
	first := r.must(false, "message.send", map[string]any{"paneId": "p1", "text": "status update", "idempotencyKey": "msg-1"})
	msg1, ok := first.Data.(domain.Record)
	if !ok || msg1.Kind != "message" || msg1.StringProp("idempotencyKey") != "msg-1" {
		t.Fatalf("first message.send = %+v", first.Data)
	}
	dup := r.must(false, "message.send", map[string]any{"paneId": "p1", "text": "status update", "idempotencyKey": "msg-1"})
	if dup.Data.(domain.Record).ID != msg1.ID || dup.Meta["deduped"] != true || !strings.Contains(dup.Message, "msg-1") {
		t.Fatalf("expected deduped message.send returning %s, got %+v", msg1.ID, dup)
	}

	// 2. Different idempotencyKey with identical text queues a distinct message.
	second := r.must(false, "message.send", map[string]any{"paneId": "p1", "text": "status update", "idempotencyKey": "msg-2"})
	msg2, ok := second.Data.(domain.Record)
	if !ok || msg2.Kind != "message" || msg2.ID == msg1.ID || second.Meta["deduped"] == true {
		t.Fatalf("different key should create distinct message, got %+v", second)
	}

	// 3. Same key on a different pane queues a distinct message.
	otherPane := r.must(false, "message.send", map[string]any{"paneId": "p2", "text": "status update", "idempotencyKey": "msg-1"})
	if otherPane.Data.(domain.Record).ID == msg1.ID || otherPane.Meta["deduped"] == true {
		t.Fatalf("same key on another pane should create distinct message, got %+v", otherPane)
	}

	// 4. Immediate owner message.send persists idempotencyKey on the turn and dedupes retries.
	direct1 := r.must(true, "message.send", map[string]any{"paneId": "p1", "text": "direct note", "idempotencyKey": "direct-1"})
	turn1, ok := direct1.Data.(domain.Record)
	if !ok || turn1.Kind != "turn" || turn1.StringProp("idempotencyKey") != "direct-1" {
		t.Fatalf("direct message.send turn = %+v", direct1.Data)
	}
	directDup := r.must(true, "message.send", map[string]any{"paneId": "p1", "text": "direct note", "idempotencyKey": "direct-1"})
	if directDup.Data.(domain.Record).ID != turn1.ID || directDup.Meta["deduped"] != true {
		t.Fatalf("direct message.send retry should dedupe to %s, got %+v", turn1.ID, directDup)
	}

	// 5. Empty idempotencyKey delivers normally every time for owner sends.
	e1 := r.must(true, "message.send", map[string]any{"paneId": "p1", "text": "unkeyed"})
	e2 := r.must(true, "message.send", map[string]any{"paneId": "p1", "text": "unkeyed"})
	if e1.Data.(domain.Record).ID == e2.Data.(domain.Record).ID {
		t.Fatal("empty idempotencyKey should not deduplicate")
	}
	if len(r.desk.sent) != 3 {
		t.Fatalf("expected 3 immediate deliveries (direct-1 + 2 unkeyed), got %d (%v)", len(r.desk.sent), r.desk.sent)
	}
}
