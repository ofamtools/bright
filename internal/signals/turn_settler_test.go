package signals

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
)

func (p hookPane) set(kind, id string, props map[string]any) {
	p.t.Helper()
	if _, err := p.st.Patch(context.Background(), domain.Ref{Kind: kind, ID: id}, props); err != nil {
		p.t.Fatal(err)
	}
}

func (p hookPane) get(id string) domain.Record {
	p.t.Helper()
	tr, err := p.st.Get(context.Background(), domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		p.t.Fatal(err)
	}
	return tr
}

// atHome is a pane whose database lies in the home directory of the conversations.
func atHome(t *testing.T) (hookPane, string) {
	t.Helper()
	newHookPane(t) // it takes the wait out of prompts
	home := t.TempDir()
	t.Setenv("HOME", home)
	st, err := store.Open(filepath.Join(home, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Create(context.Background(), "pane", "p", map[string]any{"harness": "claude"}); err != nil {
		t.Fatal(err)
	}
	return hookPane{t, st, NewExtractor(st)}, home
}

func (p hookPane) atRest(id, prompt string) {
	p.typed(id, prompt)
	p.set("turn", id, map[string]any{"harness": "claude", "textState": "open", "status": "done"})
}

func TestTurnWithoutHooksKeepsOnlyWhereItsTextIs(t *testing.T) {
	p, home := atHome(t)
	talk := faketalk.New(t, home, "s1")
	p.atRest("t1", "3nPlease look at the build of today")
	talk.Ask("p1", "Please look at the build of today\nand at the tests", time.Now())
	p.atRest("t2", "Please hurry up a bit")
	talk.Queue("q1", "Please hurry up a bit", time.Now())

	p.ex.Settle(context.Background(), "p")
	if got := p.get("t1").StringProp("textState"); got != "open" {
		t.Errorf("the agent is at work: %q", got)
	}
	talk.Answer("m1", "A long answer.")
	p.ex.Settle(context.Background(), "p")
	first, second := p.get("t1"), p.get("t2")
	p.check(first, "3nPlease look at the build of today", "screen junk", "done")
	if !domain.TurnIsWhole(first) || first.StringProp("transcriptPath") != talk.Path() || first.StringProp("sessionId") != "s1" || first.StringProp("promptId") != "p1" {
		t.Errorf("turn: %v", first.Props)
	}
	if !domain.TurnIsWhole(second) || second.StringProp("answeredWith") != "t1" {
		t.Errorf("sent during work: %v", second.Props)
	}
	writes := 0
	defer p.st.Subscribe(func(domain.Event) { writes++ })()
	if p.ex.Settle(context.Background(), "p"); writes != 0 {
		t.Errorf("%d writes for turns that are settled", writes)
	}
}

func TestTurnInNoConversationStaysWithTheScreen(t *testing.T) {
	p, _ := atHome(t)
	p.atRest("t1", "yes")
	p.ex.Settle(context.Background(), "p")
	if tr := p.turns(1)[0]; tr.StringProp("textState") != "screen" || tr.StringProp("response") != "screen junk" {
		t.Errorf("turn: %v", tr.Props)
	}
}

func TestSettingKeepsTurnsToTheScreen(t *testing.T) {
	p, _ := atHome(t)
	ctx := context.Background()
	if _, err := p.st.Create(ctx, "setting", domain.TurnTextSetting, map[string]any{"value": domain.TurnTextScreen}); err != nil {
		t.Fatal(err)
	}
	p.typed("t1", "please go on with it")
	p.prompt("p1", "please go on with it")
	p.stop("p1", "Went on.")
	patch := map[string]any{}
	if p.ex.AwaitText(ctx, p.get("t1"), "claude", "idle", patch) || patch["textState"] != "screen" {
		t.Errorf("patch: %v", patch)
	}
	if tr := p.turns(1)[0]; tr.StringProp("response") != "screen junk" {
		t.Errorf("turn: %v", tr.Props)
	}
}

func TestSettlerLooksOnceForManyCallsAndStops(t *testing.T) {
	p, home := atHome(t)
	talk := faketalk.New(t, home, "s1")
	p.atRest("t1", "please look at the build")
	talk.Ask("p1", "please look at the build", time.Now())
	talk.Answer("m1", "Looked.")
	s := NewSettler(p.ex)
	for range 20 {
		s.Later("p")
	}
	time.Sleep(settleAfter + 500*time.Millisecond)
	s.Later("p")
	s.Stop()
	if !domain.TurnIsWhole(p.get("t1")) {
		t.Errorf("turn: %v", p.get("t1").Props)
	}
}

func TestBackgroundSessionReportsForThePaneThatShowsIt(t *testing.T) {
	p := newHookPane(t)
	ctx := context.Background()
	if _, err := p.st.Create(ctx, "pane", "born", map[string]any{"harness": "antigravity"}); err != nil {
		t.Fatal(err)
	}
	p.typed("t1", "what is left to do here")
	send := func(event string, fields map[string]any) HookIngestResult {
		fields["paneId"], fields["harness"], fields["event"] = "born", "claude", event
		fields["hook_event_name"], fields["session_id"], fields["detached"] = event, "s1", true
		raw, _ := json.Marshal(fields)
		ev, err := ParseHookPayload(raw)
		if err != nil {
			t.Fatal(err)
		}
		return p.ex.IngestHook(ctx, ev)
	}
	if res := send("UserPromptSubmit", map[string]any{"prompt": "what is left to do here", "prompt_id": "p1"}); res.PaneID != "p" {
		t.Errorf("prompt went to %q", res.PaneID)
	}
	if res := send("Stop", map[string]any{"last_assistant_message": "Nothing.", "prompt_id": "p1"}); res.PaneID != "p" {
		t.Errorf("answer went to %q", res.PaneID)
	}
	p.check(p.turns(1)[0], "what is left to do here", "Nothing.", "done")
	if turns := p.ex.paneTurns(ctx, "born"); len(turns) != 0 {
		t.Errorf("the pane it was born in has %d turns", len(turns))
	}
}

func TestSettlerDueThrottlesUnchangedStatus(t *testing.T) {
	s := NewSettler(nil)
	for _, st := range []string{"running", "needs_input", "idle"} {
		if !s.Due("p-"+st, st) {
			t.Fatalf("first Due(%q) = false, want true", st)
		}
		if s.Due("p-"+st, st) {
			t.Fatalf("immediate repeat Due(%q) = true, want false (must throttle unchanged status)", st)
		}
	}
	// Transitioning to a new status is always due immediately.
	if !s.Due("p-needs_input", "running") {
		t.Fatalf("status transition needs_input -> running should be due immediately")
	}
	if !s.Due("p-needs_input", "idle") {
		t.Fatalf("status transition running -> idle should be due immediately")
	}
}
