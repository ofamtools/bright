package signals

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestToolEventsAreRead(t *testing.T) {
	for _, tc := range []struct {
		name, payload, step, state, prompt, response string
		background, final, subagent                  bool
	}{
		{name: "claude prompt", payload: `{"harness":"claude","hook_event_name":"UserPromptSubmit","prompt_id":"p1","prompt":"fix it"}`, step: stepPrompt, state: "running", prompt: "fix it"},
		{name: "claude stop", payload: `{"harness":"claude","hook_event_name":"Stop","last_assistant_message":"Fixed.","background_tasks":[]}`, step: stepAnswer, state: "done", response: "Fixed.", final: true},
		{name: "claude stop that says nothing of tasks", payload: `{"harness":"claude","hook_event_name":"Stop","last_assistant_message":"Fixed."}`, step: stepAnswer, state: "done", response: "Fixed."},
		{name: "claude stop with work left", payload: `{"harness":"claude","hook_event_name":"Stop","last_assistant_message":"Wait.","background_tasks":[{"id":"b"}]}`, step: stepAnswer, state: "done", response: "Wait.", background: true},
		{name: "claude subagent", payload: `{"harness":"claude","hook_event_name":"SubagentStop","agent_id":"a1","last_assistant_message":"Sub."}`, subagent: true},
		{name: "claude permission", payload: `{"harness":"claude","hook_event_name":"Notification","notification_type":"permission_prompt","message":"Claude needs your permission"}`, state: "needs_input"},
		{name: "claude other notice", payload: `{"harness":"claude","hook_event_name":"Notification","notification_type":"auth_success","message":"ok"}`},
		{name: "claude failure", payload: `{"harness":"claude","hook_event_name":"StopFailure","last_assistant_message":"API error"}`, step: stepFailure, state: "failed", response: "API error"},
		{name: "codex prompt", payload: `{"harness":"codex","hook_event_name":"UserPromptSubmit","turn_id":"t1","prompt":"go"}`, step: stepPrompt, state: "running", prompt: "go"},
		{name: "codex stop", payload: `{"harness":"codex","hook_event_name":"Stop","turn_id":"t1","last_assistant_message":"Gone."}`, step: stepAnswer, state: "done", response: "Gone."},
		{name: "codex permission", payload: `{"harness":"codex","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"ls"}}`, state: "needs_input"},
		{name: "gemini prompt", payload: `{"harness":"gemini","hook_event_name":"BeforeAgent","prompt":"hi"}`, step: stepPrompt, state: "running", prompt: "hi"},
		{name: "gemini answer", payload: `{"harness":"gemini","hook_event_name":"AfterAgent","prompt":"hi","prompt_response":"Hello."}`, step: stepAnswer, state: "done", prompt: "hi", response: "Hello."},
		{name: "agy prompt", payload: `{"harness":"antigravity","hookEventName":"PreInvocation","conversationId":"c","lastUserInput":"hi"}`, step: stepPrompt, state: "running", prompt: "hi"},
		{name: "agy later call", payload: `{"harness":"antigravity","hookEventName":"PreInvocation","invocationNum":2,"lastUserInput":"hi"}`, state: "running"},
		{name: "agy stop with helpers at work", payload: `{"harness":"antigravity","hookEventName":"Stop"}`, step: stepAnswer, state: "done", background: true},
		{name: "agy stop", payload: `{"harness":"antigravity","hookEventName":"Stop","fullyIdle":true}`, step: stepAnswer, state: "done", final: true},
		{name: "agy cancelled", payload: `{"harness":"antigravity","hookEventName":"Stop","terminationReason":"USER_CANCELED","fullyIdle":true}`, step: stepInterrupt, state: "idle", final: true},
		{name: "omp session start idle", payload: `{"harness":"omp","hook_event_name":"session_start","session_id":"s-omp","busy":false}`, state: "idle"},
		{name: "omp session start busy", payload: `{"harness":"omp","hook_event_name":"session_start","session_id":"s-omp","busy":true}`, state: "running"},
		{name: "omp before agent start", payload: `{"harness":"omp","hook_event_name":"before_agent_start","session_id":"s-omp","prompt":"refactor hooks"}`, step: stepPrompt, state: "running", prompt: "refactor hooks"},
		{name: "omp agent start without prompt", payload: `{"harness":"omp","hook_event_name":"agent_start","session_id":"s-omp"}`, state: "running"},
		{name: "omp agent start with prompt", payload: `{"harness":"omp","hook_event_name":"agent_start","session_id":"s-omp","prompt":"check diff"}`, step: stepPrompt, state: "running", prompt: "check diff"},
		{name: "omp turn start", payload: `{"harness":"omp","hook_event_name":"turn_start","turn_id":"0"}`, state: "running"},
		{name: "omp turn end", payload: `{"harness":"omp","hook_event_name":"turn_end","turn_id":"0"}`, state: "running"},
		{name: "omp tool start", payload: `{"harness":"omp","hook_event_name":"tool_execution_start"}`, state: "running"},
		{name: "omp tool end", payload: `{"harness":"omp","hook_event_name":"tool_execution_end"}`, state: "running"},
		{name: "omp tool approval", payload: `{"harness":"omp","hook_event_name":"tool_approval_requested","tool_name":"Bash","tool_input":{"command":"rm -rf /tmp/x"}}`, state: "needs_input"},
		{name: "omp agent end final", payload: `{"harness":"omp","hook_event_name":"agent_end","last_assistant_message":"All done.","fullyIdle":true}`, step: stepAnswer, state: "done", response: "All done.", final: true},
		{name: "omp agent end continuing", payload: `{"harness":"omp","hook_event_name":"agent_end","response":"Step 1.","fullyIdle":false}`, step: stepAnswer, state: "done", response: "Step 1.", background: true},
		{name: "pi before agent start", payload: `{"harness":"pi","hook_event_name":"before_agent_start","sessionId":"s-pi","prompt":"add pi hooks"}`, step: stepPrompt, state: "running", prompt: "add pi hooks"},
		{name: "pi agent end aborted", payload: `{"harness":"pi","hook_event_name":"agent_end","terminationReason":"USER_CANCELED","fullyIdle":true}`, step: stepInterrupt, state: "idle", final: true},
		{name: "pi agent end error", payload: `{"harness":"pi","hook_event_name":"agent_end","last_assistant_message":"rate limit","terminationReason":"ERROR","fullyIdle":true}`, step: stepAnswer, state: "failed", response: "rate limit", final: true},
		{name: "pi session shutdown quit", payload: `{"harness":"pi","hook_event_name":"session_shutdown","reason":"quit"}`, step: stepEnd, state: "idle"},
	} {
		ev, err := ParseHookPayload(json.RawMessage(tc.payload))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if ev.step != tc.step || ev.State != tc.state || ev.Prompt != tc.prompt || ev.Response != tc.response ||
			ev.background != tc.background || ev.final != tc.final || ev.subagent != tc.subagent || ev.Summary != "" || len(ev.CommandResults) > 0 {
			t.Errorf("%s: got %+v", tc.name, ev)
		}
	}
}

func TestTypedPromptLeavesOutWhatToolsAdd(t *testing.T) {
	for in, want := range map[string]string{
		"plain <b>text</b>": "plain <b>text</b>",
		"<system-reminder>\nnote\n</system-reminder>\nfix it\n<system-reminder>more</system-reminder>":                     "fix it",
		"look:\n<pasted_content id=\"1\">\nline a\nline b\n</pasted_content id=\"1\">\nwhy?":                               "look:\nline a\nline b\nwhy?",
		"<command-message>review</command-message>\n<command-name>/review</command-name>\n<command-args>12</command-args>": "/review 12",
		"<task-notification>\n<task-id>x</task-id>\n</task-notification>":                                                  "",
		"Another Claude session sent a message:\n<agent-message from=\"x\">\nhello\n</agent-message>":                      "",
		"[SYSTEM NOTIFICATION - NOT USER INPUT]\n<task-notification>done</task-notification>":                              "",
		"<USER_REQUEST>\nship it\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\ntime\n</ADDITIONAL_METADATA>":                    "ship it",
		"what does <system-reminder> mean?": "what does <system-reminder> mean?",
	} {
		if got := typedPrompt(in); got != want {
			t.Errorf("typedPrompt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranscriptGivesTheFinalAnswer(t *testing.T) {
	for name, tc := range map[string]struct{ tool, lines, want string }{
		"claude": {"claude", `{"type":"user","message":{"content":"one"}}
{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"old"}]}}
{"type":"user","message":{"content":"two"}}
{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"looking"},{"type":"tool_use","name":"Bash"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"x"}]}}
{"type":"assistant","isSidechain":true,"message":{"id":"s","content":[{"type":"text","text":"subagent"}]}}
{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"## Done"}]}}
{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"All good."}]}}
{"cut`, "## Done\n\nAll good."},
		"antigravity": {"antigravity", `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"hi"}
{"type":"PLANNER_RESPONSE","source":"MODEL","content":"","tool_calls":[{}]}
{"type":"PLANNER_RESPONSE","source":"MODEL","content":"Hello."}`, "Hello."},
		"no answer yet": {"claude", `{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"old"}]}}
{"type":"user","message":{"content":"two"}}`, ""},
	} {
		path := filepath.Join(t.TempDir(), "transcript.jsonl")
		if err := os.WriteFile(path, []byte(tc.lines), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := lastTranscriptAnswer(tc.tool, path); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// hookPane is a pane with an agent whose hooks reach the extractor.
type hookPane struct {
	t  *testing.T
	st *store.Store
	ex *Extractor
}

func newHookPane(t *testing.T) hookPane {
	t.Helper()
	wait := typedTurnWait
	typedTurnWait = 0
	t.Cleanup(func() { typedTurnWait = wait })
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Create(context.Background(), "pane", "p", map[string]any{"harness": "claude", "taskId": "tk", "laneId": "ln"}); err != nil {
		t.Fatal(err)
	}
	return hookPane{t, st, NewExtractor(st)}
}

func (p hookPane) typed(id, prompt string) {
	p.t.Helper()
	if _, err := p.st.Create(context.Background(), "turn", id, map[string]any{"paneId": "p", "title": prompt, "prompt": prompt, "status": "working", "response": "screen junk"}); err != nil {
		p.t.Fatal(err)
	}
	time.Sleep(3 * time.Millisecond)
}

func (p hookPane) event(fields map[string]any) HookIngestResult {
	p.t.Helper()
	all := map[string]any{"harness": "claude", "paneId": "p", "session_id": "s1"}
	for k, v := range fields {
		all[k] = v
	}
	raw, _ := json.Marshal(all)
	ev, err := ParseHookPayload(raw)
	if err != nil {
		p.t.Fatal(err)
	}
	res := p.ex.IngestHook(context.Background(), ev)
	time.Sleep(3 * time.Millisecond)
	return res
}

func (p hookPane) prompt(id, text string) {
	p.event(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt_id": id, "prompt": text})
}

func (p hookPane) stop(id, text string) {
	p.event(map[string]any{"hook_event_name": "Stop", "prompt_id": id, "last_assistant_message": text})
}

func (p hookPane) turns(want int) []domain.Record {
	p.t.Helper()
	turns := p.ex.paneTurns(context.Background(), "p")
	if len(turns) != want {
		for _, tr := range turns {
			p.t.Logf("%s %v", tr.ID, tr.Props)
		}
		p.t.Fatalf("%d turns, want %d", len(turns), want)
	}
	return turns
}

func (p hookPane) check(tr domain.Record, prompt, response, status string) {
	p.t.Helper()
	if tr.StringProp("prompt") != prompt || tr.StringProp("response") != response || tr.StringProp("status") != status {
		p.t.Fatalf("turn %s = %q / %q / %q, want %q / %q / %q", tr.ID, tr.StringProp("prompt"), tr.StringProp("response"),
			tr.StringProp("status"), prompt, response, status)
	}
}

func TestHookPromptCorrectsTheTypedTurn(t *testing.T) {
	p := newHookPane(t)
	p.typed("t1", "ifix the parser tests")
	p.prompt("a", "fix the parser tests")
	p.check(p.turns(1)[0], "fix the parser tests", "", "working")

	// A subagent, a tool call and a notice say nothing about the answer.
	p.event(map[string]any{"hook_event_name": "SubagentStop", "agent_id": "x", "last_assistant_message": "sub"})
	p.event(map[string]any{"hook_event_name": "Notification", "notification_type": "permission_prompt", "message": "may I?"})
	p.check(p.turns(1)[0], "fix the parser tests", "", "needs_input")

	p.stop("a", "Fixed.\n\n```go\nx := 1\n```")
	p.stop("a", "Fixed.\n\n```go\nx := 1\n```")
	p.check(p.turns(1)[0], "fix the parser tests", "Fixed.\n\n```go\nx := 1\n```", "done")

	// Without a typed turn there is a new one, with the pane's task and lane.
	p.prompt("b", "and now ship")
	tr := p.turns(2)[1]
	p.check(tr, "and now ship", "", "working")
	if tr.StringProp("taskId") != "tk" || tr.StringProp("laneId") != "ln" || tr.Title() != "and now ship" {
		t.Fatalf("new turn is not linked: %v", tr.Props)
	}
}

func TestHookAnswersFindTheirTurn(t *testing.T) {
	p := newHookPane(t)
	p.typed("t1", "first")
	p.prompt("a", "first")
	p.typed("t2", "second") // queued: the tool has not started it
	p.stop("a", "One.")
	turns := p.turns(2)
	p.check(turns[0], "first", "One.", "done")
	p.prompt("b", "second")
	p.stop("b", "Two.")
	p.check(p.turns(2)[1], "second", "Two.", "done")

	// Background work ends: the tool wakes itself up, and a linked continuation sub-turn is created.
	p.prompt("c", "<task-notification>build done</task-notification>")
	p.check(p.turns(2)[1], "second", "Two.", "working")
	p.stop("c", "Build passed.")
	turns = p.turns(3)
	root, child := turns[1], turns[2]
	if root.StringProp("response") != "Two." || root.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseStart {
		t.Fatalf("root = %v", root.Props)
	}
	if child.StringProp(domain.TurnParentIDProp) != root.ID || child.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseEnd ||
		child.StringProp("response") != "Build passed." || !strings.HasPrefix(child.StringProp("prompt"), domain.TurnContinuedPrefix) {
		t.Fatalf("child = %v", child.Props)
	}
}

func TestHookIgnoresAnAgentRunByTheAgent(t *testing.T) {
	p := newHookPane(t)
	p.typed("t1", "outer")
	p.prompt("a", "outer")
	time.Sleep(5 * time.Millisecond)
	p.event(map[string]any{"session_id": "s2", "hook_event_name": "UserPromptSubmit", "prompt_id": "z", "prompt": "a completely unrelated inner job"})
	p.event(map[string]any{"session_id": "s2", "hook_event_name": "Stop", "prompt_id": "z", "last_assistant_message": "inner"})
	p.event(map[string]any{"harness": "codex", "session_id": "s3", "hook_event_name": "Stop", "last_assistant_message": "inner"})
	p.check(p.turns(1)[0], "outer", "", "working")
}

func TestFilesOfOneHookStayApart(t *testing.T) {
	p := newHookPane(t)
	ctx := context.Background()
	_, _ = p.st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
	if _, err := p.st.Upsert(ctx, "pane", "p", map[string]any{"title": "Pane"}); err != nil {
		t.Fatal(err)
	}
	p.ex.IngestHook(ctx, HookEvent{PaneID: "p", TouchedFiles: []string{"/tmp/server.md", "/tmp/server.go"}, PRs: []HookPR{
		{URL: "https://github.com/acme/shop/pull/1"}, {URL: "https://github.com/acme/shop/pull/12"},
	}})
	p.ex.Scan(ctx, "p", "", "see /tmp/server.rs") // on the screen right after it
	for _, kind := range []string{"document", domain.CodeFileKind, "pr"} {
		found, _ := p.st.List(ctx, domain.Query{Kind: kind})
		if want := map[string]int{"document": 1, domain.CodeFileKind: 2, "pr": 2}[kind]; len(found) != want {
			t.Errorf("%d of %s, want %d: %+v", len(found), kind, want, found)
		}
		for _, rec := range found {
			if rels, err := p.st.Related(ctx, rec.Ref(), ""); err != nil || len(rels) == 0 {
				t.Errorf("%s lost its links: %v", rec.Ref(), err)
			}
		}
	}
}

func TestTypingAPathFurtherKeepsWhatIsThere(t *testing.T) {
	p := newHookPane(t)
	ctx := context.Background()
	_, _ = p.st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
	note := domain.Ref{Kind: "note", ID: "n"}
	if _, err := p.st.Create(ctx, note.Kind, note.ID, map[string]any{"title": "Note"}); err != nil {
		t.Fatal(err)
	}
	only := func(kind string) domain.Record {
		t.Helper()
		found, _ := p.st.List(ctx, domain.Query{Kind: kind})
		if len(found) != 1 {
			t.Fatalf("%d of %s: %+v", len(found), kind, found)
		}
		return found[0]
	}
	p.ex.Scan(ctx, "p", "", "edit ~/proj/internal/ex")
	doc := only("document")
	if _, err := p.st.SetProperty(ctx, doc.Ref(), "remark", "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.Relate(ctx, note, "about", doc.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	p.ex.Scan(stopped, "p", "", "edit ~/proj/internal/extractor.go")
	only("document") // the write failed, and it is still there
	p.ex.Scan(ctx, "p", "", "edit ~/proj/internal/extractor.go")
	code := only(domain.CodeFileKind)
	rels, _ := p.st.Related(ctx, note, "about")
	if code.StringProp("remark") != "mine" || len(rels) != 1 || rels[0].To != code.Ref() {
		t.Fatalf("%v with %+v", code.Props, rels)
	}

	// A pull request that was there before is not the beginning of the one that is typed.
	if _, err := p.st.Create(ctx, "pr", "pr-1", map[string]any{"title": "Old", "url": "https://github.com/acme/shop/pull/1"}); err != nil {
		t.Fatal(err)
	}
	p.ex.Scan(ctx, "p", "", "https://github.com/acme/shop/pull/1")
	p.ex.Scan(ctx, "p", "", "https://github.com/acme/shop/pull/12")
	if found, _ := p.st.List(ctx, domain.Query{Kind: "pr"}); len(found) != 2 {
		t.Fatalf("pull requests: %+v", found)
	}
}

// After /clear the tool is still there. After an exit, a shell goes on with its next command.
func TestOnlyAnExitEndsTheSessionOfAPane(t *testing.T) {
	for reason, want := range map[string]bool{"clear": false, "resume": false, "prompt_input_exit": true, "": true} {
		p := newHookPane(t)
		p.typed("t1", "first")
		p.prompt("a", "first")
		res := p.event(map[string]any{"hook_event_name": "SessionEnd", "reason": reason})
		if !res.EndedTurn || res.EndedSession != want {
			t.Errorf("reason %q: turn over %v, session over %v, want true and %v", reason, res.EndedTurn, res.EndedSession, want)
		}
	}
}

func TestSessionClearCompletesTheTypedCommand(t *testing.T) {
	p := newHookPane(t)
	p.typed("t1", "first")
	p.prompt("a", "first")
	p.stop("a", "The answer.")
	p.typed("t2", "/clear")
	res := p.event(map[string]any{"hook_event_name": "SessionEnd", "reason": "clear"})
	turns := p.turns(2)
	p.check(turns[0], "first", "The answer.", "done")
	if res.TurnID != "t2" || res.EndedSession || !res.EndedTurn || domain.CompletedCommand(turns[1]) != "*screen cleared*" ||
		!domain.TurnIsOver(turns[1], time.Now(), time.Hour) {
		t.Fatalf("session clear: %+v, turn: %v", res, turns[1].Props)
	}
	if _, found := typedTurn(turns, "next", time.Now()); found {
		t.Fatal("the next hook can overwrite the completed command")
	}
}

func TestOmpAndPiSessionMetadataAndShutdownReasons(t *testing.T) {
	ev, err := ParseHookPayload(json.RawMessage(`{"harness":"pi","hook_event_name":"before_agent_start","sessionId":"sess-pi-1","turnId":"t-9","transcriptPath":"/tmp/pi.jsonl","prompt":"hello pi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if ev.SessionID != "sess-pi-1" || ev.PromptID != "t-9" || ev.TranscriptPath != "/tmp/pi.jsonl" || ev.Prompt != "hello pi" || ev.step != stepPrompt {
		t.Fatalf("unexpected parsed pi event: %+v", ev)
	}
	for reason, wantGoesOn := range map[string]bool{"quit": false, "": false, "new": true, "reload": true, "resume": true, "fork": true} {
		raw, _ := json.Marshal(map[string]any{"harness": "omp", "hook_event_name": "session_shutdown", "reason": reason})
		ev, err := ParseHookPayload(raw)
		if err != nil {
			t.Fatalf("reason %q: %v", reason, err)
		}
		if ev.step != stepEnd || ev.State != "idle" || ev.goesOn != wantGoesOn {
			t.Errorf("reason %q: got step=%q state=%q goesOn=%v, want end/idle/%v", reason, ev.step, ev.State, ev.goesOn, wantGoesOn)
		}
	}
}
