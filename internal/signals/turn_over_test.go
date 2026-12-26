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

	// The answer grows when the agent goes on, and holds no part twice.
	a.hook("PreInvocation", map[string]any{"lastUserInput": "Not the whole thing at once"})
	a.line("PLANNER_RESPONSE", "All parts are in.", 0)
	a.hook("Stop", map[string]any{"fullyIdle": true})
	if got := domain.Replies(a.get("t2").StringProp("response")); strings.Join(got, "|") != "Told them.|All parts are in." {
		t.Errorf("replies: %q", got)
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
	p.ex.Settle(context.Background(), "p")
	if last := p.turns(3)[2]; last.StringProp("overBy") != "pane" || last.BoolProp("hookOpen") {
		t.Errorf("after the end of the pane: %v", last.Props)
	}
}
