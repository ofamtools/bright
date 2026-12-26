package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// show is a conversation in short: prompt > texts on the way > answer, with marks.
func show(all []Exchange) string {
	var out []string
	for _, x := range all {
		s := x.Prompt() + " > " + strings.Join(append(x.Said(), strings.ReplaceAll(x.Answer(), "\n", "/")), " > ")
		for mark, on := range map[string]bool{" (open)": !x.Done(), " (stopped)": x.Stopped(), " (local)": x.Local()} {
			if on {
				s += mark
			}
		}
		if x.With() != "" {
			s += " (with " + x.With() + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func TestToolsAreRead(t *testing.T) {
	for name, tc := range map[string]struct{ tool, lines, want string }{
		"claude": {"claude", `{"type":"user","promptId":"p1","uuid":"u1","timestamp":"2026-01-02T03:04:05Z","origin":{"kind":"human"},"message":{"content":"look:\n<pasted_content id=\"1\">\nline a\nline b\n</pasted_content id=\"1\">\nwhy?"}}
{"type":"assistant","message":{"id":"m1","stop_reason":"tool_use","content":[{"type":"text","text":"Reading."}]}}
{"type":"assistant","message":{"id":"m1","stop_reason":"tool_use","content":[{"type":"tool_use","name":"Bash"}]}}
{"type":"user","promptId":"p1","message":{"content":[{"type":"tool_result","content":"secret output"}]}}
{"type":"attachment","uuid":"u2","attachment":{"type":"queued_command","commandMode":"prompt","source_uuid":"q1","origin":{"kind":"human"},"prompt":"and quickly"}}
{"type":"attachment","uuid":"u3","attachment":{"type":"queued_command","commandMode":"task-notification","prompt":"<task-notification>x</task-notification>"}}
{"type":"assistant","isSidechain":true,"message":{"id":"s","stop_reason":"end_turn","content":[{"type":"text","text":"subagent"}]}}
{"type":"assistant","message":{"id":"m2","stop_reason":"end_turn","content":[{"type":"text","text":"Because."}]}}
{"type":"assistant","message":{"id":"m2","stop_reason":"end_turn","content":[{"type":"text","text":"Really."}]}}
{"type":"user","isCompactSummary":true,"message":{"content":"This session is being continued"}}
{"type":"user","isMeta":true,"origin":{"kind":"peer"},"message":{"content":"Another Claude session sent a message:\nhi"}}
{"type":"user","promptId":"p2","message":{"content":"<command-name>/copy</command-name>\n<command-args></command-args>"}}
{"type":"user","message":{"content":"<local-command-stdout>Copied</local-command-stdout>"}}
{"type":"user","promptId":"p3","message":{"content":"next"}}
{"type":"assistant","message":{"id":"m3","stop_reason":"tool_use","content":[{"type":"text","text":"Half"}]}}
{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}
`, `look:
line a
line b
why? > Reading. > Because.//Really.
and quickly > Because.//Really. (with p1)
/copy >  (local)
next > Half (stopped)`},
		"claude goes on after background work": {"claude", `{"type":"user","promptId":"p1","message":{"content":"build"}}
{"type":"assistant","message":{"id":"m1","stop_reason":"end_turn","content":[{"type":"text","text":"Started."}]}}
{"type":"user","origin":{"kind":"task-notification"},"message":{"content":"<task-notification>x</task-notification>"}}
{"type":"assistant","message":{"id":"m2","stop_reason":"tool_use","content":[{"type":"text","text":"Checking."}]}}
{"type":"assistant","message":{"id":"m3","stop_reason":"end_turn","content":[{"type":"text","text":"Built."}]}}
`, "build > Checking. > Started.//---/*Continued*//Built."},
		"codex": {"codex", `{"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions\nrules"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","phase":"commentary","id":"a","content":[{"type":"output_text","text":"Going."}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","phase":"final_answer","id":"b","content":[{"type":"output_text","text":"Gone."}]}}
{"type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}
{"type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"more"}]}}
`, "go > Going. > Gone.\nmore >  (open)"},
		"antigravity": {"antigravity", `{"type":"USER_INPUT","step_index":0,"content":"<USER_REQUEST>\nhi\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\ntime\n</ADDITIONAL_METADATA>"}
{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{}]}
{"type":"USER_INPUT","step_index":2,"content":"<USER_REQUEST>\nalso this\n</USER_REQUEST>"}
{"type":"PLANNER_RESPONSE","step_index":3,"content":"Both done."}
{"type":"SYSTEM_MESSAGE","step_index":4,"content":"The following is a <SYSTEM_MESSAGE>"}
`, "hi > Both done.\nalso this > Both done. (with step-0)"},
		"antigravity stopped by the person": {"antigravity", `{"type":"USER_INPUT","step_index":0,"content":"hi"}
{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{}]}
{"type":"PLANNER_RESPONSE","step_index":2,"status":"CANCELED"}
{"type":"USER_INPUT","step_index":3,"content":"this instead"}
{"type":"PLANNER_RESPONSE","step_index":4,"content":"Done."}
`, "hi >  (stopped)\nthis instead > Done."},
		"omp after an error": {"omp", `{"type":"message","id":"e1","message":{"role":"user","content":"ping"}}
{"type":"message","id":"e2","message":{"role":"assistant","stopReason":"error","content":[]}}
{"type":"message","id":"e3","message":{"role":"user","content":"again"}}
{"type":"message","id":"e4","message":{"role":"assistant","stopReason":"stop","content":"Pong."}}
`, "ping > \nagain > Pong."},
		"omp": {"omp", `{"type":"session","id":"s"}
{"type":"message","id":"e1","message":{"role":"user","attribution":"user","content":[{"type":"text","text":"ping"}]}}
{"type":"message","id":"e2","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"Wait."},{"type":"toolCall"}]}}
{"type":"message","id":"e3","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Pong."}]}}
{"type":"message","id":"e4","message":{"role":"user","attribution":"agent","content":[{"type":"text","text":"from a subagent"}]}}
`, "ping > Wait. > Pong."},
	} {
		path := filepath.Join(t.TempDir(), "talk.jsonl")
		// In two parts, cut inside a line, as the tool writes while Bright reads.
		half := len(tc.lines) / 2
		if err := os.WriteFile(path, []byte(tc.lines[:half]), 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := Open(tc.tool, path)
		if err != nil || r.Read(0) != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(tc.lines), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := r.Read(0); err != nil {
			t.Fatal(err)
		}
		if got := show(r.Exchanges()); got != tc.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}

func TestOnlyTheEndOfALongConversationIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "talk.jsonl")
	line := func(id, text string) string {
		return `{"type":"user","promptId":"` + id + `","message":{"content":"` + text + `"}}` + "\n"
	}
	last := line("b", "new")
	if err := os.WriteFile(path, []byte(line("a", strings.Repeat("old ", 2000))+last), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ := Open("claude", path)
	if err := r.Read(int64(len(last) + 10)); err != nil {
		t.Fatal(err)
	}
	if got := show(r.Exchanges()); got != "new >  (open)" {
		t.Fatalf("got %q", got)
	}
	// A file that was written anew is read from its start.
	if err := os.WriteFile(path, []byte(line("c", "other")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Read(0); err != nil || show(r.Exchanges()) != "other >  (open)" {
		t.Fatalf("got %q (%v)", show(r.Exchanges()), err)
	}
}

func TestFindSeesOnlyRecentConversationsOfTheTool(t *testing.T) {
	home := t.TempDir()
	put := func(path string, age time.Duration) string {
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	put(".claude/projects/x/old.jsonl", 48*time.Hour)
	put(".claude/projects/x/s1/subagents/agent.jsonl", 0)
	want := put(".claude/projects/x/s1.jsonl", time.Minute)
	agy := put(".gemini/antigravity-cli/brain/c1/.system_generated/logs/transcript_full.jsonl", 0)
	if got := Find(home, "claude", time.Now().Add(-time.Hour)); len(got) != 1 || got[0] != want {
		t.Errorf("claude: %v", got)
	}
	if got := SessionOf("antigravity", agy); got != "c1" {
		t.Errorf("session %q", got)
	}
	if Find("", "claude", time.Time{}) != nil || Saves("shell") || !Saves("agy") {
		t.Error("a shell saves nothing, and no home has no conversations")
	}
}
