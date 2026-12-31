package signals

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
	"ofam.dev/mabuchii/internal/turntext"
)

// agyTalk is a pane with Antigravity: its hooks, and the file that it writes.
type agyTalk struct {
	hookPane
	path string
	step int
}

func newAgyTalk(t *testing.T) *agyTalk {
	p, home := atHome(t)
	p.set("pane", "p", map[string]any{"harness": "antigravity"})
	path := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "s1", ".system_generated", "logs", "transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return &agyTalk{hookPane: p, path: path}
}

func (a *agyTalk) line(kind, text string, calls int) {
	a.t.Helper()
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		a.t.Fatal(err)
	}
	defer f.Close()
	line := map[string]any{"type": kind, "step_index": a.step, "created_at": time.Now().UTC().Format(time.RFC3339Nano), "content": text}
	if calls > 0 {
		line["tool_calls"] = make([]map[string]any, calls)
	}
	a.step++
	if err := json.NewEncoder(f).Encode(line); err != nil {
		a.t.Fatal(err)
	}
}

func (a *agyTalk) hook(event string, fields map[string]any) {
	fields["harness"], fields["hookEventName"], fields["conversationId"], fields["transcriptPath"] = "antigravity", event, "s1", a.path
	a.event(fields)
}

// ask is a message to an agent that is free, and send one to an agent at work: no hook tells it.
func (a *agyTalk) ask(id, text string) {
	a.send(id, text)
	a.hook("PreInvocation", map[string]any{"lastUserInput": text})
}

func (a *agyTalk) send(id, text string) {
	a.typed(id, text)
	a.set("turn", id, map[string]any{"harness": "antigravity", "textState": "open"})
	a.line("USER_INPUT", "<USER_REQUEST>\n"+text+"\n</USER_REQUEST>", 0)
}

func (a *agyTalk) is(id string, want map[string]any) domain.Record {
	a.t.Helper()
	tr := a.get(id)
	for key, value := range want {
		if got := tr.Props[key]; got != value && !(got == nil && (value == "" || value == false)) {
			a.t.Errorf("%s: %s is %v, want %v", id, key, got, value)
		}
	}
	return tr
}

func TestOneAnswerToTwoMessagesBelongsToTheFirst(t *testing.T) {
	a := newAgyTalk(t)
	a.ask("t1", "Please draw the new map")
	a.line("PLANNER_RESPONSE", "", 2)
	a.send("t2", "And show it before and after")
	a.line("PLANNER_RESPONSE", "Two helpers draw it.", 0)
	a.hook("Stop", map[string]any{}) // helpers still run
	a.is("t1", map[string]any{"response": "Two helpers draw it.", "promptId": "step-0", "textState": "whole", "hookOpen": false, "overBy": "next"})
	a.is("t2", map[string]any{"response": "", "answeredWith": "t1", "textState": "whole", "hookOpen": true, "prompt": "And show it before and after"})

	// The helpers are done, and the agent goes on with the last message.
	a.hook("PreInvocation", map[string]any{"lastUserInput": "And show it before and after"})
	a.is("t2", map[string]any{"answeredWith": "", "textState": "open"})
	a.ex.Settle(context.Background(), "p") // the file does not have the new text yet
	a.is("t2", map[string]any{"textState": "open", "hookOpen": true})
	a.line("PLANNER_RESPONSE", "Both maps are there.", 0)
	a.hook("Stop", map[string]any{"fullyIdle": true})
	a.is("t2", map[string]any{"response": "Both maps are there.", "hookOpen": false, "overBy": "agent"})
	a.is("t1", map[string]any{"response": "Two helpers draw it."})
}

func TestEachOfTwoMessagesKeepsItsOwnAnswer(t *testing.T) {
	a := newAgyTalk(t)
	a.ask("t1", "Please commit the parts one by one")
	a.line("PLANNER_RESPONSE", "They commit each part.", 0)
	a.send("t2", "Not the whole thing at once")
	a.line("PLANNER_RESPONSE", "Told them.", 0)
	a.hook("Stop", map[string]any{"fullyIdle": true}) // one Stop for both
	a.is("t1", map[string]any{"response": "They commit each part.", "overBy": "next", "answeredWith": ""})
	a.is("t2", map[string]any{"promptId": "step-2", "textState": "whole", "overBy": "agent", "answeredWith": ""})

	// When the agent goes on, the follow-up becomes a linked continuation sub-turn without duplicating earlier parts.
	a.hook("PreInvocation", map[string]any{"lastUserInput": "Not the whole thing at once"})
	a.line("PLANNER_RESPONSE", "All parts are in.", 0)
	a.hook("Stop", map[string]any{"fullyIdle": true})
	chain := domain.TurnChain(a.ex.paneTurns(context.Background(), "p"), a.get("t2"))
	if len(chain) != 2 || chain[0].StringProp("response") != "Told them." || chain[1].StringProp("response") != "All parts are in." ||
		chain[0].StringProp(domain.TurnPhaseProp) != domain.TurnPhaseStart || chain[1].StringProp(domain.TurnPhaseProp) != domain.TurnPhaseEnd {
		t.Errorf("chain: %+v", chain)
	}
}

func TestTurnThatWaitsForHelpersIsOverWithTheNextMessageOrThePane(t *testing.T) {
	p := newHookPane(t)
	p.prompt("a", "start the server please")
	p.prompt("a", "and tell me its port") // sent while it worked: Claude gives both one ID
	p.event(map[string]any{"hook_event_name": "Stop", "prompt_id": "a", "last_assistant_message": "It is 8080.", "background_tasks": []any{map[string]any{"id": "server"}}})
	turns := p.turns(2)
	if turns[0].StringProp("answeredWith") != turns[1].ID || !domain.TurnIsOver(turns[0], time.Now(), time.Hour) {
		t.Errorf("the first message: %v", turns[0].Props)
	}
	if later := time.Now().Add(100 * time.Hour); domain.TurnIsOver(turns[1], later, 0) {
		t.Error("the server runs, so more may follow")
	}
	p.prompt("b", "now something else")
	if turns = p.turns(3); turns[1].StringProp("overBy") != "next" || !domain.TurnIsOver(turns[1], time.Now(), time.Hour) {
		t.Errorf("after the next message: %v", turns[1].Props)
	}
	p.event(map[string]any{"hook_event_name": "Stop", "prompt_id": "b", "last_assistant_message": "Fine.", "background_tasks": []any{map[string]any{"id": "server"}}})
	p.set("pane", "p", map[string]any{"runStatus": "exited"})
	before := p.turns(3)[2]
	p.ex.Settle(context.Background(), "p")
	if last := p.turns(3)[2]; !last.UpdatedAt.Equal(before.UpdatedAt) || last.StringProp("overBy") != "pane" || last.BoolProp("hookOpen") {
		t.Errorf("after the end of the pane: %v", last.Props)
	}
}

// The person stops the agent after a tool call, or it fails there. The file has no last text for
// that turn, so it looks as if the agent were still at work.
func TestMessageAfterAStoppedTurnHasItsOwnAnswer(t *testing.T) {
	for name, stop := range map[string]map[string]any{
		"cancelled": {"terminationReason": "USER_CANCELED", "fullyIdle": true},
		"failed":    {"terminationReason": "ERROR", "fullyIdle": true},
		"no event":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			a := newAgyTalk(t)
			a.ask("t1", "Please draw the new map")
			a.line("PLANNER_RESPONSE", "I look for the old one.", 1)
			if stop != nil {
				a.hook("Stop", stop)
			}
			a.ask("t2", "Leave the map, count the towns")
			a.line("PLANNER_RESPONSE", "There are nine towns.", 0)
			a.hook("Stop", map[string]any{"fullyIdle": true})
			a.is("t2", map[string]any{"response": "There are nine towns.", "answeredWith": "", "overBy": "agent"})
			first := a.is("t1", map[string]any{"response": "I look for the old one.", "answeredWith": "", "textState": "whole"})
			a.is("t1", map[string]any{"response": turntext.Whole(context.Background(), a.st, first).StringProp("response")})
			if name == "cancelled" && !domain.TurnIsOver(first, time.Now(), time.Hour) {
				t.Errorf("not over: %v", first.Props)
			}
		})
	}
}

func TestWaitForHelpersEndsWhenNothingNewComes(t *testing.T) {
	p, home := atHome(t)
	talk := faketalk.New(t, home, "s1")
	ctx, start := context.Background(), time.Now()
	prompt := func(id, text string) {
		talk.Ask(id, text, time.Now())
		p.event(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt_id": id, "prompt": text, "transcript_path": talk.Path()})
	}
	stop := func(id, text string) {
		talk.Answer("m"+id, text)
		time.Sleep(2 * time.Millisecond)
		p.event(map[string]any{"hook_event_name": "Stop", "prompt_id": id, "last_assistant_message": text, "background_tasks": []any{map[string]any{"id": "server"}}})
	}
	after := func(wait time.Duration) domain.Record {
		p.ex.SetNowFunc(func() time.Time { return start.Add(wait) })
		p.ex.Settle(ctx, "p")
		p.ex.SetNowFunc(time.Now)
		turns := p.ex.paneTurns(ctx, "p")
		return turns[len(turns)-1]
	}
	prompt("a", "start the server please")
	stop("a", "It runs.")
	before := after(59 * time.Minute)
	if before.StringProp("overBy") != "" || !before.BoolProp("hookOpen") {
		t.Errorf("after 59 minutes: %v", before.Props)
	}
	if tr := after(61 * time.Minute); tr.StringProp("overBy") != "quiet" || tr.BoolProp("hookOpen") || !tr.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("after 61 minutes: %v", tr.Props)
	}

	// Mabuchii was away when the agent went on: the new text is in the file only and splits into a child sub-turn.
	prompt("b", "and now the second one")
	stop("b", "Started.")
	time.Sleep(2 * time.Millisecond)
	talk.Answer("m3", "It is up.")
	tr := after(time.Second)
	chain := domain.TurnChain(p.ex.paneTurns(ctx, "p"), tr)
	if len(chain) != 2 || chain[0].StringProp("response") != "Started." || chain[1].StringProp("response") != "It is up." ||
		chain[0].BoolProp("hookOpen") || chain[1].BoolProp("hookOpen") {
		t.Errorf("newer text chain: %+v", chain)
	}

	// The setting is off. Then the person stops the agent that woke up, before it says anything.
	if _, err := p.st.Create(ctx, "setting", domain.TurnQuietSetting, map[string]any{"value": 0}); err != nil {
		t.Fatal(err)
	}
	prompt("c", "and the third")
	stop("c", "Started too.")
	if tr := after(1000 * time.Hour); tr.StringProp("overBy") != "" || !tr.BoolProp("hookOpen") {
		t.Errorf("without the setting: %v", tr.Props)
	}
	p.prompt("d", "<task-notification>server ended</task-notification>")
	if tr := after(time.Second); tr.StringProp("textState") != "open" {
		t.Errorf("it woke up: %v", tr.Props)
	}
	talk.Ask("x", "[Request interrupted by user]", time.Now())
	if tr := after(time.Second); tr.StringProp("textState") != "whole" || tr.BoolProp("hookOpen") || tr.StringProp("response") != "Started too." {
		t.Errorf("after the interruption: %v", tr.Props)
	}
}

// The last words before a stop can stand next to a tool call. A later reader of the file does not
// take them as the answer.
func TestAnswerThatTheFileDoesNotMarkIsStored(t *testing.T) {
	a := newAgyTalk(t)
	a.ask("t1", "Please draw the new map")
	a.line("PLANNER_RESPONSE", "Here it is.", 0)
	a.send("t2", "And count the towns on it")
	a.line("PLANNER_RESPONSE", "Nine so far.", 1)
	a.hook("Stop", map[string]any{"fullyIdle": true})
	a.is("t1", map[string]any{"response": "Here it is."})
	tr := a.is("t2", map[string]any{"response": "Nine so far.", "textState": "whole"})
	if got := turntext.Whole(context.Background(), a.st, tr).StringProp("response"); got != "Nine so far." {
		t.Errorf("a reader gets %q", got)
	}
}
