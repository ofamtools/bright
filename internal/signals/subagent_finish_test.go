package signals

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The lines of Claude Code for a subagent that starts, ends and is resumed. Made up, in the shape
// of a saved conversation.
func TestClaudeSubagentFinishAndResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	notice := func(id, use, result string) string {
		return `<task-notification>\n<task-id>` + id + `</task-id>\n<tool-use-id>` + use + `</tool-use-id>\n<status>completed</status>\n<result>` + result + `</result>\n</task-notification>`
	}
	const ts = `"timestamp":"2027-01-01T12:00:00Z"`
	use := func(id, name, input string) string {
		return `{"type":"assistant",` + ts + `,"message":{"content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}]}}`
	}
	result := func(id, text, fields string) string {
		return `{"type":"user",` + ts + `,"message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","content":[{"type":"text","text":"` + text + `"}]}]},"toolUseResult":` + fields + `}`
	}
	queued := func(text string) string {
		return `{"type":"attachment",` + ts + `,"attachment":{"type":"queued_command","prompt":"` + text + `"}}`
	}
	const launched = `Async agent launched successfully. (Never quote the agentId below.)\nagentId: aaa111`
	first := notice("aaa111", "t1", "one")

	ex := NewExtractor(nil)
	for _, step := range []struct {
		name  string
		lines []string
		want  string // names of the active ones
	}{
		{name: "launch", lines: []string{
			use("t1", "Agent", `{"description":"Builder"}`), result("t1", launched, `{"isAsync":true,"status":"async_launched","agentId":"aaa111"}`),
			use("t2", "Agent", `{"description":"Reader"}`), result("t2", `Async agent launched successfully. (the agentId below)\nagentId: bbb222`, `"text only"`),
		}, want: "Builder Reader"},
		{name: "a long line and a command's notice", lines: []string{
			`{"type":"user","message":{"content":"` + strings.Repeat("x", 3<<20) + `"}}`,
			queued(notice("bash9", "t9", "ok")),
		}, want: "Builder Reader"},
		{name: "finish by attachment", lines: []string{queued(first)}, want: "Reader"},
		{name: "resume, then the first notice again", lines: []string{
			use("t3", "SendMessage", `{"to":"aaa111"}`), result("t3", `Resuming agent`, `{"success":true,"resumedAgentId":"aaa111"}`),
			queued(first),
		}, want: "Builder Reader"},
		{name: "second finish", lines: []string{
			`{"type":"queue-operation","operation":"enqueue",` + ts + `,"content":"` + notice("aaa111", "t3", "two") + `"}`,
		}, want: "Reader"},
		{name: "status after a compaction", lines: []string{
			`{"type":"attachment",` + ts + `,"attachment":{"type":"task_status","taskId":"bbb222","status":"completed"}}`,
		}, want: ""},
	} {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString(strings.Join(step.lines, "\n") + "\n")
		if cerr := f.Close(); err != nil || cerr != nil {
			t.Fatal(err, cerr)
		}
		ex.ScanTranscriptSubagents("p", "claude", path)
		var got []string
		for _, s := range ex.SubagentsForPane("p") {
			got = append(got, s.Name)
		}
		if strings.Join(got, " ") != step.want {
			t.Errorf("%s: active %v, want %q", step.name, got, step.want)
		}
	}
	// A daemon that starts now reads it all, and shows nothing that ended long ago.
	fresh := NewExtractor(nil)
	fresh.ScanTranscriptSubagents("p", "claude", path)
	now := time.Date(2027, 1, 1, 13, 0, 0, 0, time.UTC)
	if got := fresh.ListedSubagents(now, 8*time.Second); len(got) != 0 {
		t.Errorf("after a start: %+v", got)
	}
}
