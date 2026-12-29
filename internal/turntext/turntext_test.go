package turntext

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
)

type world struct {
	t    *testing.T
	home string
	st   *store.Store
}

func newWorld(t *testing.T) world {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	st, err := store.Open(filepath.Join(home, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return world{t, home, st}
}

func (w world) turn(id string, props map[string]any) domain.Record {
	w.t.Helper()
	all := map[string]any{"harness": "claude", "paneId": "p", "status": "done", "response": "junk ctx 60%", "captureSource": "vt"}
	for k, v := range props {
		all[k] = v
	}
	rec, err := w.st.Create(context.Background(), "turn", id, all)
	if err != nil {
		w.t.Fatal(err)
	}
	return rec
}

func TestTheTextComesFromTheFileAndIsNotStored(t *testing.T) {
	w := newWorld(t)
	long := strings.Repeat("A line of the answer.\n", 20000)
	talk := faketalk.New(t, w.home, "s1")
	talk.Ask("p1", "yes", time.Now())
	talk.Answer("m1", "First yes.")
	talk.Ask("p2", "Please check\nthe numbers", time.Now())
	talk.Say("m2", "Checking.")
	talk.Answer("m3", long)
	turns := map[string]domain.Record{
		"named by the turn": w.turn("t1", map[string]any{"prompt": "3nPl", "promptId": "p2", "sessionId": "s1", "transcriptPath": talk.Path()}),
		"cut when it was stored": w.turn("t2", map[string]any{"prompt": "x", "promptId": "p2", "sessionId": "s1", "transcriptPath": talk.Path(),
			"promptSource": "hook", "captureSource": "hook", "response": Clip(long, 200)}),
		"found by its prompt": w.turn("t3", map[string]any{"prompt": "iPlease check the numbers"}),
	}
	writes := 0
	defer w.st.Subscribe(func(domain.Event) { writes++ })()
	for name, turn := range turns {
		stored := turn.StringProp("response")
		got := Whole(context.Background(), w.st, turn)
		if got.StringProp("prompt") != "Please check\nthe numbers" || got.StringProp("response") != strings.TrimSpace(long) || !domain.AnswerFromAgent(got) {
			t.Errorf("%s: %q, %d characters, %q", name, got.StringProp("prompt"), len(got.StringProp("response")), got.StringProp(NoteProp))
		}
		if turn.StringProp("response") != stored {
			t.Errorf("%s: the record itself changed", name)
		}
	}
	if writes != 0 {
		t.Errorf("%d writes", writes)
	}
	for _, props := range []map[string]any{
		{"harness": "claude", "status": "done", "promptSource": "hook", "captureSource": "hook"},
		{"harness": "shell", "status": "done"},
		{"harness": "claude", "status": "working"},
	} {
		if Missing(domain.Record{Props: props}) {
			t.Errorf("no file is needed for %v", props)
		}
	}
}

func TestWhatIsStoredStaysWhenNoFileFits(t *testing.T) {
	w := newWorld(t)
	for _, name := range []string{"a", "b"} {
		talk := faketalk.New(t, w.home, name)
		talk.Ask("p", "please go on with it", time.Now())
		talk.Answer("m", "Answer of "+name)
	}
	theirs := faketalk.New(t, w.home, "theirs")
	theirs.Ask("p1", "is it ready to be shown", time.Now())
	theirs.Answer("m1", "It is.")
	w.turn("other", map[string]any{"paneId": "q", "prompt": "something of another pane", "sessionId": "theirs"})
	gone := faketalk.New(t, w.home, "gone")
	gone.Ask("p", "x", time.Now())
	if err := os.Remove(gone.Path()); err != nil {
		t.Fatal(err)
	}
	for id, tc := range map[string]struct {
		props map[string]any
		note  string
	}{
		"two-files":    {map[string]any{"prompt": "please go on with it"}, "Two saved conversations"},
		"another-pane": {map[string]any{"prompt": "is it ready to be shown"}, "No saved conversation"},
		"cleared":      {map[string]any{"prompt": "x", "transcriptPath": gone.Path(), "promptId": "p"}, "file is gone"},
	} {
		got := Whole(context.Background(), w.st, w.turn(id, tc.props))
		if got.StringProp("response") != "junk ctx 60%" || !strings.Contains(got.StringProp(NoteProp), tc.note) {
			t.Errorf("%s: %q, note %q", id, got.StringProp("response"), got.StringProp(NoteProp))
		}
	}
	if _, err := w.st.Create(context.Background(), "setting", domain.TurnTextSetting, map[string]any{"value": domain.TurnTextScreen}); err != nil {
		t.Fatal(err)
	}
	if got := Whole(context.Background(), w.st, w.turn("off", map[string]any{"prompt": "nobody has this one"})); got.StringProp(NoteProp) != "" {
		t.Errorf("with the setting on screen: %v", got.Props)
	}
}

func TestASharedAnswerIsShownOnce(t *testing.T) {
	w := newWorld(t)
	talk := faketalk.New(t, w.home, "s1")
	talk.Ask("p1", "Please draw the map", time.Now())
	talk.Queue("q1", "And quickly please", time.Now())
	talk.Answer("m1", "It is drawn.")
	w.turn("first", map[string]any{"prompt": "Please draw the map", "transcriptPath": talk.Path(), "promptId": "p1"})
	second := w.turn("second", map[string]any{"prompt": "And quickly", "transcriptPath": talk.Path(), "promptId": "q1", "answeredWith": "first"})
	// Default (turns.show_shared_answer=true): shows the shared answer on both turns.
	got := Whole(context.Background(), w.st, second)
	if got.StringProp("prompt") != "And quickly please" || got.StringProp("response") != "It is drawn." || !strings.Contains(got.StringProp(NoteProp), "Please draw the map") {
		t.Errorf("answered with another (default show in both): %v", got.Props)
	}
	// Opt-out (turns.show_shared_answer=false): hides duplicate answer and points to primary turn.
	if _, err := w.st.Upsert(context.Background(), "setting", domain.ShowSharedAnswerSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	gotOff := Whole(context.Background(), w.st, second)
	if gotOff.StringProp("prompt") != "And quickly please" || gotOff.StringProp("response") != "" || !strings.Contains(gotOff.StringProp(NoteProp), "Please draw the map") {
		t.Errorf("answered with another (opt-out): %v", gotOff.Props)
	}
	// Without hooks only the file tells that the agent went on with the last message.
	talk.Answer("m2", "And coloured.")
	if got = Whole(context.Background(), w.st, second); got.StringProp("response") != "And coloured." {
		t.Errorf("went on: %v", got.Props)
	}
}

func TestPerHarnessAllRepliesKeepsIntermediateForAntigravity(t *testing.T) {
	w := newWorld(t)
	joined := domain.JoinAnswers("Quick progress update.", "Final answer.")
	agy := w.turn("t-agy", map[string]any{"harness": "antigravity", "response": joined, "captureSource": "hook"})
	claude := w.turn("t-claude", map[string]any{"harness": "claude", "response": joined, "captureSource": "hook"})

	out := Answered(context.Background(), w.st, []domain.Record{agy, claude})
	if !strings.Contains(out[0].StringProp("response"), "Quick progress update.") {
		t.Fatalf("antigravity turn lost intermediate reply by default: %q", out[0].StringProp("response"))
	}
	if strings.Contains(out[1].StringProp("response"), "Quick progress update.") {
		t.Fatalf("claude turn should collapse earlier reply by default: %q", out[1].StringProp("response"))
	}
	// Opt-out via turns.all_replies_harnesses="" collapses antigravity too.
	if _, err := w.st.Upsert(context.Background(), "setting", domain.AllRepliesHarnessesSetting, map[string]any{"value": ""}); err != nil {
		t.Fatal(err)
	}
	off := Answered(context.Background(), w.st, []domain.Record{agy})
	if strings.Contains(off[0].StringProp("response"), "Quick progress update.") {
		t.Fatalf("opt-out empty harness list should collapse antigravity: %q", off[0].StringProp("response"))
	}
}
