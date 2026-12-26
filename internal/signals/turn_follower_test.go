package signals

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// saved is a made-up Claude conversation on disk.
type saved struct {
	t    *testing.T
	path string
}

func newSaved(t *testing.T, home, session string) saved {
	t.Helper()
	path := filepath.Join(home, ".claude", "projects", "-work", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return saved{t, path}
}

func (s saved) line(v map[string]any) {
	s.t.Helper()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(v); err != nil {
		s.t.Fatal(err)
	}
}

func (s saved) ask(id, text string, at time.Time) {
	s.line(map[string]any{"type": "user", "promptId": id, "timestamp": at.UTC().Format(time.RFC3339Nano), "message": map[string]any{"content": text}})
}

func (s saved) queue(id, text string, at time.Time) {
	s.line(map[string]any{"type": "attachment", "uuid": id, "timestamp": at.UTC().Format(time.RFC3339Nano),
		"attachment": map[string]any{"type": "queued_command", "commandMode": "prompt", "source_uuid": id, "prompt": text, "timestamp": at.UTC().Format(time.RFC3339Nano)}})
}

func (s saved) say(id, stop, text string) {
	s.line(map[string]any{"type": "assistant", "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"message": map[string]any{"id": id, "stop_reason": stop, "content": []any{map[string]any{"type": "text", "text": text}}}})
}

func (p hookPane) look(f *Follower, path string, try int) {
	f.do(context.Background(), followJob{pane: "p", tool: "claude", path: path, try: try})
}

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

const longAnswer = "The first line that the screen lost.\n\nThe last line."

func TestSavedConversationGivesWholeTextsWithoutHooks(t *testing.T) {
	p, home := newHookPane(t), t.TempDir()
	p.typed("t1", "3nPlease look at the build of today")
	p.set("turn", "t1", map[string]any{"textState": "open", "status": "done", "starStatus": "starred", "tags": []string{"keep"}})
	now := time.Now()
	other := newSaved(t, home, "other")
	other.ask("o1", "Something else entirely", now)
	s := newSaved(t, home, "s1")
	s.ask("p1", "Please look at the build of today\nand at the tests", now)
	s.say("m1", "tool_use", "Looking.")
	s.queue("q1", "Please hurry up a bit", now.Add(time.Second))
	s.say("m2", "end_turn", longAnswer)

	f := NewFollower(p.ex, home)
	p.look(f, "", 0)
	turns := p.turns(2)
	whole := p.get("t1")
	p.check(whole, "Please look at the build of today\nand at the tests", longAnswer, "done")
	if !domain.TurnIsWhole(whole) || whole.StringProp("captureSource") != "transcript" || whole.StringProp("sessionId") != "s1" ||
		whole.StringProp("starStatus") != "starred" || !strings.HasPrefix(whole.Title(), "Please look") {
		t.Errorf("turn: %v", whole.Props)
	}
	queued := turns[0]
	if queued.ID == "t1" {
		queued = turns[1]
	}
	p.check(queued, "Please hurry up a bit", longAnswer, "done")
	if queued.StringProp("answeredWith") != "t1" || !domain.TurnIsWhole(queued) {
		t.Errorf("queued: %v", queued.Props)
	}

	// A second look, and one of a daemon that was started again, write nothing.
	writes := 0
	defer p.st.Subscribe(func(domain.Event) { writes++ })()
	p.look(f, "", 0)
	p.look(NewFollower(p.ex, home), "", 0)
	if p.turns(2); writes != 0 {
		t.Errorf("%d writes for texts that were there", writes)
	}
}

func TestHookAndSavedConversationMakeOneTurn(t *testing.T) {
	p, home := newHookPane(t), t.TempDir()
	s := newSaved(t, home, "s1")
	p.typed("t1", "go on with it")
	p.prompt("p1", "go on with it")
	if got := p.get("t1").StringProp("textState"); got != "open" {
		t.Errorf("at work: %q", got)
	}
	s.ask("p1", "go on with it", time.Now())
	s.say("m1", "end_turn", "Went on.")
	p.stop("p1", "Went on.")
	if !domain.TurnIsWhole(p.get("t1")) {
		t.Errorf("after the hook: %v", p.get("t1").Props)
	}
	p.look(NewFollower(p.ex, home), s.path, 0)
	p.check(p.turns(1)[0], "go on with it", "Went on.", "done")

	// The tool resumes the conversation under a new name and takes the old lines along.
	lines, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	again := newSaved(t, home, "s2")
	if err := os.WriteFile(again.path, lines, 0o600); err != nil {
		t.Fatal(err)
	}
	p.typed("t2", "and now the rest of it")
	p.set("turn", "t2", map[string]any{"textState": "open"})
	again.ask("p2", "and now the rest of it", time.Now())
	again.say("m2", "end_turn", "Done.")
	p.look(NewFollower(p.ex, home), again.path, 0)
	p.turns(2)
	p.check(p.get("t2"), "and now the rest of it", "Done.", "done")
}

func TestTurnInNoConversationStaysWithTheScreen(t *testing.T) {
	p, home := newHookPane(t), t.TempDir()
	p.typed("t1", "yes")
	p.set("turn", "t1", map[string]any{"textState": "open", "status": "done"})
	// Two conversations took the same word at the same time: no guess.
	for _, name := range []string{"a", "b"} {
		s := newSaved(t, home, name)
		s.ask("p", "yes", time.Now())
		s.say("m", "end_turn", "Answer of "+name)
	}
	f := NewFollower(p.ex, home)
	p.look(f, "", 0)
	if got := p.get("t1").StringProp("textState"); got != "open" {
		t.Errorf("it looks again before it gives up, got %q", got)
	}
	p.look(f, "", len(lookAgain))
	if tr := p.turns(1)[0]; tr.StringProp("textState") != "screen" || tr.StringProp("response") != "screen junk" {
		t.Errorf("turn: %v", tr.Props)
	}
}

func TestSettingKeepsTurnsToTheScreen(t *testing.T) {
	p, home := newHookPane(t), t.TempDir()
	ctx := context.Background()
	if _, err := p.st.Create(ctx, "setting", domain.TurnTextSetting, map[string]any{"value": domain.TurnTextScreen}); err != nil {
		t.Fatal(err)
	}
	p.typed("t1", "please go on with it")
	s := newSaved(t, home, "s1")
	s.ask("p1", "please go on with it", time.Now())
	s.say("m1", "end_turn", "Went on.")
	p.prompt("p1", "please go on with it")
	p.stop("p1", "Went on.")
	patch := map[string]any{}
	if p.ex.AwaitText(ctx, p.get("t1"), "claude", "idle", patch) || patch["textState"] != "screen" {
		t.Errorf("patch: %v", patch)
	}
	p.set("turn", "t1", patch)
	p.look(NewFollower(p.ex, home), s.path, 0)
	if tr := p.turns(1)[0]; tr.StringProp("response") != "screen junk" || tr.StringProp("textState") != "screen" {
		t.Errorf("turn: %v", tr.Props)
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

func TestFillGivesOldTurnsWholeTexts(t *testing.T) {
	p, home := newHookPane(t), t.TempDir()
	ctx := context.Background()
	at := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	old := func(id, pane, harness, prompt, response string, after time.Duration) {
		t.Helper()
		if _, err := p.st.Create(store.CreatedAt(ctx, at.Add(after)), "turn", id, map[string]any{
			"paneId": pane, "harness": harness, "prompt": prompt, "response": response, "status": "done", "starStatus": "starred",
		}); err != nil {
			t.Fatal(err)
		}
	}
	old("t1", "p", "claude", "iPlease check the numbers", "The last line. ctx 60%", 0)
	old("t2", "p", "shell", "make", "ok", time.Minute)
	old("t3", "p", "claude", "a question that nobody saved", "cut", time.Hour)
	s := newSaved(t, home, "s1")
	s.ask("p1", "Please check the numbers", at.Add(time.Second))
	s.say("m1", "end_turn", longAnswer)
	s.ask("p2", "one that Bright missed", at.Add(2*time.Minute))
	s.say("m2", "end_turn", "Answered all the same.")
	before := p.get("t1")

	writes := 0
	defer p.st.Subscribe(func(domain.Event) { writes++ })()
	rep, err := FillTurns(ctx, p.st, home, false)
	if err != nil || writes != 0 || rep.Found != 1 || rep.Added != 1 || rep.NotFound != 1 || rep.Shell != 1 {
		t.Fatalf("dry run: %+v, %d writes, %v", rep, writes, err)
	}
	if _, err := FillTurns(ctx, p.st, home, true); err != nil {
		t.Fatal(err)
	}
	p.turns(4)
	got := p.get("t1")
	p.check(got, "Please check the numbers", longAnswer, "done")
	if got.StringProp("starStatus") != "starred" || !got.CreatedAt.Equal(before.CreatedAt) || !got.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("the star or the times changed: %v %v", got.UpdatedAt, before.UpdatedAt)
	}
	for _, tr := range p.turns(4) {
		if tr.StringProp("prompt") == "one that Bright missed" && !tr.CreatedAt.Equal(at.Add(2*time.Minute)) {
			t.Errorf("added at %v", tr.CreatedAt)
		}
	}
	writes = 0
	if rep, err := FillTurns(ctx, p.st, home, true); err != nil || writes != 0 || rep.Added != 0 || rep.Improved != 0 {
		t.Errorf("second time: %+v, %d writes, %v", rep, writes, err)
	}
}
