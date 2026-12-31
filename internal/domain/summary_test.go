package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestParseAgentSummaryJSONVariants(t *testing.T) {
	t.Run("direct JSON with next_step alias", func(t *testing.T) {
		raw := `{"title":"Auth Fix","summary":"Fixed JWT refresh race.","bullets":["Added mutex","Added race test"],"status":"done","next_step":"Open PR","highlights":["auth.go"]}`
		got, err := ParseAgentSummaryJSON(raw)
		if err != nil {
			t.Fatalf("ParseAgentSummaryJSON: %v", err)
		}
		if got.Title != "Auth Fix" || got.Headline != "Auth Fix" || got.NextStep != "Open PR" || len(got.Bullets) != 2 || len(got.Highlights) != 1 {
			t.Fatalf("unexpected parsed output: %+v", got)
		}
	})

	t.Run("claude CLI JSON envelope with fenced JSON", func(t *testing.T) {
		raw := `{"type":"result","subtype":"success","is_error":false,"result":"Here is the summary:\n` + "```json\\n" + `{\"headline\":\"Tests green\",\"summary\":\"All 12 tests pass.\",\"bullets\":[\"Zero races\"],\"nextStep\":\"Ship v1\"}\n` + "```" + `"}`
		got, err := ParseAgentSummaryJSON(raw)
		if err != nil {
			t.Fatalf("ParseAgentSummaryJSON: %v", err)
		}
		if got.Headline != "Tests green" || got.Title != "Tests green" || got.NextStep != "Ship v1" {
			t.Fatalf("unexpected claude envelope output: %+v", got)
		}
	})

	t.Run("claude CLI error envelope", func(t *testing.T) {
		raw := `{"type":"result","is_error":true,"result":"API rate limit exceeded"}`
		if _, err := ParseAgentSummaryJSON(raw); err == nil || !strings.Contains(err.Error(), "rate limit") {
			t.Fatalf("expected rate limit error, got %v", err)
		}
	})

	t.Run("gemini CLI JSON envelope", func(t *testing.T) {
		raw := `{"response":"{\"title\":\"Gemini Summary\",\"summary\":\"Refactored router.\",\"status\":\"in_progress\",\"nextStep\":\"Run vet\"}"}`
		got, err := ParseAgentSummaryJSON(raw)
		if err != nil {
			t.Fatalf("ParseAgentSummaryJSON: %v", err)
		}
		if got.Title != "Gemini Summary" || got.Status != "in_progress" {
			t.Fatalf("unexpected gemini envelope output: %+v", got)
		}
	})

	t.Run("codex exec NDJSON stream", func(t *testing.T) {
		raw := strings.Join([]string{
			`{"type":"thread.started","thread_id":"th-1"}`,
			`{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"{\"title\":\"Codex Build\",\"summary\":\"Compiled cleanly.\",\"bullets\":[\"go vet ok\"],\"nextStep\":\"Merge\"}"}}`,
			`{"type":"turn.completed"}`,
		}, "\n")
		got, err := ParseAgentSummaryJSON(raw)
		if err != nil {
			t.Fatalf("ParseAgentSummaryJSON: %v", err)
		}
		if got.Title != "Codex Build" || got.NextStep != "Merge" {
			t.Fatalf("unexpected codex NDJSON output: %+v", got)
		}
	})

	t.Run("invalid non-JSON output errors", func(t *testing.T) {
		if _, err := ParseAgentSummaryJSON("plain text without json"); err == nil {
			t.Fatal("expected error for plain non-JSON text")
		}
		if _, err := ParseAgentSummaryJSON("   "); err == nil {
			t.Fatal("expected error for empty output")
		}
	})
}

func TestBuildHeadlessSummaryCommand(t *testing.T) {
	bin, args := BuildHeadlessSummaryCommand("claude", "", "haiku", SummaryWriteJSON, "sum this")
	if bin != "claude" || !slices.Equal(args, []string{"-p", "sum this", "--output-format", "json", "--model", "haiku"}) {
		t.Fatalf("claude cmd = %s %v", bin, args)
	}

	bin, args = BuildHeadlessSummaryCommand("codex", "", "o3-mini", SummaryWriteJSON, "sum this")
	if bin != "codex" || !slices.Equal(args, []string{"exec", "--json", "-m", "o3-mini", "sum this"}) {
		t.Fatalf("codex cmd = %s %v", bin, args)
	}

	bin, args = BuildHeadlessSummaryCommand("gemini", "", "flash", SummaryWriteJSON, "sum this")
	if bin != "gemini" || !slices.Equal(args, []string{"-m", "flash", "--output-format", "json", "-p", "sum this"}) {
		t.Fatalf("gemini cmd = %s %v", bin, args)
	}

	// "default" model must be omitted.
	_, args = BuildHeadlessSummaryCommand("claude", "", "default", SummaryWriteJSON, "hi")
	if slices.Contains(args, "--model") {
		t.Fatalf("default model should not pass --model flag: %v", args)
	}
}

func TestBuildSummaryPromptAndFormatting(t *testing.T) {
	p := BuildSummaryPrompt(SummaryPromptInput{
		Scope:          SummaryScopeTask,
		TargetRef:      Ref{Kind: "task", ID: "t-1"},
		TargetTitle:    "Ship Summarizer",
		WriteMode:      SummaryWriteJSON,
		CustomTemplate: "Custom {{scope}} prompt for {{targetTitle}} ({{targetRef}}):\n{{context}}",
		ContextBlock:   "Subtasks: 2/3 done",
	})
	for _, want := range []string{"Custom task prompt for Ship Summarizer (task:t-1):", "Subtasks: 2/3 done", "Output Mode (JSON)"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}

	mcpPrompt := BuildSummaryPrompt(SummaryPromptInput{
		Scope:       SummaryScopePane,
		TargetRef:   Ref{Kind: "pane", ID: "p-1"},
		TargetTitle: "Worker",
		WriteMode:   SummaryWriteMCP,
		ReportID:    "rep-99",
	})
	if !strings.Contains(mcpPrompt, "Write Mode (MCP)") || !strings.Contains(mcpPrompt, "summary_report:rep-99") {
		t.Fatalf("MCP prompt missing write instructions:\n%s", mcpPrompt)
	}

	turnText := FormatAgentTurnSummary(AgentSummaryOutput{
		Headline: "Implemented summarizer",
		Bullets:  []string{"Added JSON parser", "Added race tests"},
		NextStep: "Run archtest",
	})
	if lines := strings.Split(turnText, "\n"); len(lines) != 3 {
		t.Fatalf("expected 3 formatted turn summary lines, got %d: %q", len(lines), turnText)
	}
}

func TestMultiLevelSummaryReportBuilders(t *testing.T) {
	proj := Record{ID: "proj-1", Kind: "project", Props: map[string]any{"title": "Mabuchii", "status": "active"}}
	tk := Record{ID: "t-1", Kind: "task", Props: map[string]any{"title": "Real Summarizer", "status": "in_progress", "projectId": "proj-1"}}
	sub := Record{ID: "t-2", Kind: "task", Props: map[string]any{"title": "Subtask Done", "status": "done", "parentId": "t-1", "projectId": "proj-1"}}
	tr := Record{ID: "tr-1", Kind: "turn", Props: map[string]any{"prompt": "Build it", "response": "Done", "textState": "whole", "promptSource": "hook", "captureSource": "hook", "status": "done", "taskId": "t-1"}}

	turnRep := BuildTurnSummaryReport(TurnSummaryInput{Turn: tr, TaskTitle: tk.Title(), ProjectTitle: proj.Title()})
	if !strings.Contains(turnRep.Body, "turn:tr-1") || len(turnRep.TurnIDs) != 1 {
		t.Fatalf("unexpected turn report: %+v", turnRep)
	}

	taskRep := BuildTaskSummaryReport(TaskSummaryInput{Task: tk, Subtasks: []Record{sub}, Turns: []Record{tr}, ProjectTitle: proj.Title()})
	if !strings.Contains(taskRep.Body, "1/1 subtasks done") {
		t.Fatalf("unexpected task report:\n%s", taskRep.Body)
	}

	projRep := BuildProjectSummaryReport(ProjectSummaryInput{Project: proj, Tasks: []Record{tk, sub}, Turns: []Record{tr}})
	if !strings.Contains(projRep.Body, "1 done") || !strings.Contains(projRep.Body, "2 total") {
		t.Fatalf("unexpected project report:\n%s", projRep.Body)
	}

	// Verify SummarySubject models Heading/Progress/Evidence/Open once and projects both Report & Context.
	subj := SummarySubjectForTask(TaskSummaryInput{
		Task:     Record{ID: "t-1", Kind: "task", Props: map[string]any{"title": "Real Summarizer", "status": "blocked", "notes": "Waiting on schema approval"}},
		Subtasks: []Record{sub}, Turns: []Record{tr}, ProjectTitle: proj.Title(),
	})
	if subj.Heading().Ref != (Ref{Kind: "task", ID: "t-1"}) || len(subj.Progress().TurnIDs) != 1 || len(subj.Open().NextSteps) == 0 {
		t.Fatalf("unexpected SummarySubject facets: heading=%+v progress=%+v open=%+v", subj.Heading(), subj.Progress(), subj.Open())
	}
	if ctxTxt := subj.Context(); !strings.Contains(ctxTxt, "Waiting on schema approval") || !strings.Contains(ctxTxt, "Recent Turns") {
		t.Fatalf("SummarySubject.Context missing task notes or recent turns:\n%s", ctxTxt)
	}
}
