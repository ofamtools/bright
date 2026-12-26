package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/store"
)

func openSummaryTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st
}

func setSummarySetting(t *testing.T, st *store.Store, id string, val any) {
	t.Helper()
	if _, err := st.Upsert(context.Background(), "setting", id, map[string]any{
		"title": id, "value": val, "category": "summary",
	}); err != nil {
		t.Fatalf("upsert setting %s: %v", id, err)
	}
}

// agentTurn is a finished turn whose texts the agent itself gave.
func agentTurn(props map[string]any) map[string]any {
	for key, value := range map[string]any{"harness": "claude", "textState": "whole", "promptSource": "hook", "captureSource": "hook"} {
		if _, has := props[key]; !has {
			props[key] = value
		}
	}
	return props
}

func TestSummaryLoadConfigSettings(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)

	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "gemini")
	setSummarySetting(t, st, "summary.model", "flash")
	setSummarySetting(t, st, "summary.write_mode", "mcp")
	setSummarySetting(t, st, "summary.timeout_sec", 60)

	cfg := LoadSummaryConfig(ctx, st)
	if cfg.Mode != domain.SummaryModeAgent || cfg.Harness != "gemini" || cfg.Model != "flash" ||
		cfg.WriteMode != domain.SummaryWriteMCP || cfg.Timeout != 60*time.Second {
		t.Fatalf("unexpected SummaryConfig: %+v", cfg)
	}
}

func TestSummaryAgentJSONModeAndLifecycleTracking(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("BRIGHT_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")
	setSummarySetting(t, st, "summary.model", "haiku")
	setSummarySetting(t, st, "summary.write_mode", "json")

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Bright"})
	tk, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Ship Summarizer", "projectId": proj.ID, "status": "in_progress"})
	pane, _ := st.Create(ctx, "pane", "pane-1", map[string]any{"title": "Worker 1", "taskId": tk.ID, "projectId": proj.ID, "runStatus": "idle"})
	tr, _ := st.Create(ctx, "turn", "turn-1", agentTurn(map[string]any{
		"title": "Implement summarizer", "prompt": "Implement real agent summarizer", "response": "Done and tested",
		"paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))

	var sawRunningStatus string
	var capturedReq AgentSummaryRequest
	mockRunner := func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		capturedReq = req
		// Verify report is persisted in `running` state while the agent is executing!
		liveRep, err := st.Get(ctx, domain.Ref{Kind: "summary_report", ID: req.ReportID})
		if err != nil {
			t.Errorf("summary_report missing while running: %v", err)
		} else {
			sawRunningStatus = liveRep.StringProp("status")
		}
		return AgentSummaryResponse{
			Harness: "claude",
			Model:   req.Model,
			Stdout:  `{"type":"result","is_error":false,"result":"{\"title\":\"Summarizer Ready\",\"headline\":\"Agent summarizer implemented\",\"summary\":\"Replaced truncation stub with headless CLI invocation.\",\"bullets\":[\"Supports JSON and MCP write modes\",\"Persists lifecycle metadata\"],\"status\":\"done\",\"nextStep\":\"Run full race suite\",\"highlights\":[\"summary_service.go\"]}"}`,
		}, nil
	}

	res, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeTurn,
		TargetID: tr.ID,
		Runner:   mockRunner,
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if sawRunningStatus != domain.SummaryStatusRunning {
		t.Fatalf("expected running status during agent execution, got %q", sawRunningStatus)
	}
	if capturedReq.Harness != "claude" || capturedReq.Model != "haiku" || capturedReq.WriteMode != domain.SummaryWriteJSON {
		t.Fatalf("unexpected agent request: %+v", capturedReq)
	}
	if res.Status != domain.SummaryStatusDone || res.Fallback || res.Error != "" {
		t.Fatalf("unexpected run result: %+v", res)
	}

	rep := res.Report
	if rep.StringProp("status") != domain.SummaryStatusDone ||
		rep.StringProp("scope") != domain.SummaryScopeTurn ||
		rep.StringProp("targetRef") != "turn:turn-1" ||
		rep.StringProp("targetKind") != "turn" ||
		rep.StringProp("targetId") != "turn-1" ||
		rep.StringProp("harness") != "claude" ||
		rep.StringProp("model") != "haiku" ||
		rep.StringProp("writeMode") != "json" ||
		rep.StringProp("headline") != "Agent summarizer implemented" ||
		rep.StringProp("nextStep") != "Run full race suite" {
		t.Fatalf("summary_report lifecycle props mismatch: %+v", rep.Props)
	}
	if bullets := domain.RecordStringSlice(rep.Props["bullets"]); len(bullets) != 2 {
		t.Fatalf("expected 2 bullets persisted, got %+v", bullets)
	}

	// Verify turn.summary was updated with the agent summary!
	updatedTurn, _ := st.Get(ctx, tr.Ref())
	if !strings.Contains(updatedTurn.StringProp("summary"), "Agent summarizer implemented") {
		t.Fatalf("turn.summary not updated from agent output: %q", updatedTurn.StringProp("summary"))
	}
}

func TestSummaryMCPWriteModePreservesDirectWrites(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("BRIGHT_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "codex")
	setSummarySetting(t, st, "summary.write_mode", "mcp")

	pane, _ := st.Create(ctx, "pane", "pane-mcp", map[string]any{"title": "MCP Pane", "runStatus": "idle"})
	_, _ = st.Create(ctx, "turn", "turn-mcp", agentTurn(map[string]any{
		"prompt": "Update docs", "response": "Docs updated", "paneId": pane.ID, "status": "done", "unread": true,
	}))

	mockRunner := func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		if !strings.Contains(req.Prompt, "Write Mode (MCP)") || !strings.Contains(req.Prompt, "summary_report:"+req.ReportID) {
			t.Errorf("expected MCP write instructions with report ID in prompt:\n%s", req.Prompt)
		}
		// Simulate agent writing directly via bright MCP into summary_report!
		_, err := st.Patch(ctx, domain.Ref{Kind: "summary_report", ID: req.ReportID}, map[string]any{
			"title":      "MCP Authored Report",
			"headline":   "Direct MCP summary saved",
			"summary":    "Written straight to SQLite via bright MCP.",
			"bullets":    []string{"Zero stdout scraping needed"},
			"nextStep":   "Review PR",
			"highlights": []string{"README.md"},
			"outline":    "- Direct MCP summary saved",
			"body":       "## Outline\n- Direct MCP summary saved",
		})
		if err != nil {
			return AgentSummaryResponse{}, err
		}
		return AgentSummaryResponse{Harness: "codex", Stdout: `{"status":"done"}`}, nil
	}

	res, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopePane,
		TargetID: pane.ID,
		Runner:   mockRunner,
	})
	if err != nil {
		t.Fatalf("Summarize MCP: %v", err)
	}
	if res.Status != domain.SummaryStatusDone || res.WriteMode != domain.SummaryWriteMCP {
		t.Fatalf("unexpected MCP result: %+v", res)
	}
	if res.Report.StringProp("headline") != "Direct MCP summary saved" ||
		res.Report.StringProp("summary") != "Written straight to SQLite via bright MCP." ||
		res.Report.StringProp("nextStep") != "Review PR" {
		t.Fatalf("MCP-written fields were overwritten or missing: %+v", res.Report.Props)
	}
}

func TestSummarySavedPromptLookupAndModelOverride(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("BRIGHT_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")
	setSummarySetting(t, st, "summary.model", "haiku")

	proj, _ := st.Create(ctx, "project", "proj-p", map[string]any{"title": "Apollo"})
	tk, _ := st.Create(ctx, "task", "task-p", map[string]any{"title": "Launch Rocket", "projectId": proj.ID, "status": "in_progress"})
	savedPrompt, _ := st.Create(ctx, "prompt", "prompt-apollo-task", map[string]any{
		"title":   "Apollo Executive Task Prompt",
		"scope":   "task",
		"model":   "sonnet",
		"harness": "gemini",
		"body":    "EXECUTIVE BRIEF for {{targetTitle}} ({{scope}}):\n{{context}}",
	})
	_, _ = st.Relate(ctx, proj.Ref(), "summary_prompt", savedPrompt.Ref(), nil)

	var seenReq AgentSummaryRequest
	mockRunner := func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		seenReq = req
		return AgentSummaryResponse{
			Harness: req.Harness,
			Model:   req.Model,
			Stdout:  `{"title":"Apollo Launch","summary":"On track for T-0.","status":"in_progress","nextStep":"Fuel check"}`,
		}, nil
	}

	res, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeTask,
		TargetID: tk.ID,
		Runner:   mockRunner,
	})
	if err != nil {
		t.Fatalf("Summarize with saved prompt: %v", err)
	}
	if seenReq.Model != "sonnet" || seenReq.Harness != "gemini" {
		t.Fatalf("expected saved prompt model=sonnet harness=gemini override, got model=%q harness=%q", seenReq.Model, seenReq.Harness)
	}
	if !strings.Contains(seenReq.Prompt, "EXECUTIVE BRIEF for Launch Rocket (task):") {
		t.Fatalf("saved prompt template not applied:\n%s", seenReq.Prompt)
	}
	if res.PromptID != savedPrompt.ID || res.Report.StringProp("promptId") != savedPrompt.ID {
		t.Fatalf("expected promptId=%q recorded on report, got res=%q report=%q", savedPrompt.ID, res.PromptID, res.Report.StringProp("promptId"))
	}
	rels, _ := st.Related(ctx, res.Report.Ref(), "uses_prompt")
	if len(rels) == 0 {
		t.Fatalf("expected uses_prompt relation from report to %s", savedPrompt.ID)
	}

	// Explicit request model override must beat saved prompt model!
	res2, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeTask,
		TargetID: tk.ID,
		Model:    "opus",
		Runner:   mockRunner,
	})
	if err != nil {
		t.Fatalf("Summarize with explicit model override: %v", err)
	}
	if res2.Model != "opus" || seenReq.Model != "opus" {
		t.Fatalf("explicit model override failed: got %q", res2.Model)
	}
}

func TestSummaryFailureAndTimeoutFallbackNeverLoseData(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("BRIGHT_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")

	tk, _ := st.Create(ctx, "task", "task-fail", map[string]any{"title": "Resilient Task", "status": "in_progress"})
	pane, _ := st.Create(ctx, "pane", "pane-fail", map[string]any{"title": "Flaky Worker", "taskId": tk.ID, "runStatus": "idle"})
	tr, _ := st.Create(ctx, "turn", "turn-fail", agentTurn(map[string]any{
		"prompt": "Run checks", "response": "Checks completed cleanly", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))

	// 1. Runner error -> graceful heuristic fallback + status=failed + error recorded.
	res, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeTurn,
		TargetID: tr.ID,
		Runner: func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
			return AgentSummaryResponse{Harness: "claude", ExitCode: 1}, errors.New("binary crashed")
		},
	})
	if err != nil {
		t.Fatalf("failure fallback must not crash or return fatal error: %v", err)
	}
	if res.Status != domain.SummaryStatusFailed || !res.Fallback || !strings.Contains(res.Error, "binary crashed") {
		t.Fatalf("expected failed status with fallback & error, got %+v", res)
	}
	if res.Report.StringProp("status") != domain.SummaryStatusFailed || !strings.Contains(res.Report.StringProp("error"), "binary crashed") {
		t.Fatalf("report must record failed status and error: %+v", res.Report.Props)
	}
	// Heuristic summary MUST still be persisted on both report and turn!
	if strings.TrimSpace(res.Report.StringProp("body")) == "" {
		t.Fatalf("fallback report body must not be empty")
	}
	updatedTurn, _ := st.Get(ctx, tr.Ref())
	if !strings.Contains(updatedTurn.StringProp("summary"), "Checks completed cleanly") {
		t.Fatalf("fallback turn summary missing heuristic content: %q", updatedTurn.StringProp("summary"))
	}

	// 2. Invalid JSON stdout -> graceful heuristic fallback + parse error recorded.
	resBadJSON, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopePane,
		TargetID: pane.ID,
		Runner: func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
			return AgentSummaryResponse{Harness: "claude", Stdout: "not json at all"}, nil
		},
	})
	if err != nil {
		t.Fatalf("bad JSON fallback must not error: %v", err)
	}
	if resBadJSON.Status != domain.SummaryStatusFailed || !resBadJSON.Fallback || !strings.Contains(resBadJSON.Error, "parse agent summary JSON") {
		t.Fatalf("expected JSON parse failure fallback, got %+v", resBadJSON)
	}
	if !strings.Contains(resBadJSON.Report.StringProp("body"), "Flaky Worker") {
		t.Fatalf("expected heuristic pane report fallback body, got:\n%s", resBadJSON.Report.StringProp("body"))
	}
}

func TestSummaryExecAgentCLIHappyTimeoutAndMissingBinary(t *testing.T) {
	ctx := context.Background()
	t.Setenv("BRIGHT_NO_EXEC", "")

	binDir := t.TempDir()
	argsLog := filepath.Join(binDir, "args.log")

	// Fake `claude` binary returning Claude JSON envelope and recording argv + env.
	fakeClaude := filepath.Join(binDir, "claude")
	// `claude auth status` runs beside the call: it must not write over the call's arguments.
	script := "#!/bin/sh\n" +
		"[ \"$1\" = auth ] && exit 1\n" +
		"printf '%s\\n' \"$@\" > '" + argsLog + "'\n" +
		"printf 'ENV_REPORT=%s\\n' \"$BRIGHT_SUMMARY_REPORT_ID\" >> '" + argsLog + "'\n" +
		"cat <<'EOF'\n" +
		`{"type":"result","is_error":false,"result":"{\"title\":\"CLI OK\",\"summary\":\"Headless CLI succeeded.\",\"nextStep\":\"Done\"}"}` + "\n" +
		"EOF\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Fake slow `gemini` binary to test strict context timeout.
	fakeGemini := filepath.Join(binDir, "gemini")
	slowScript := "#!/bin/sh\nsleep 2\necho '{}'\n"
	if err := os.WriteFile(fakeGemini, []byte(slowScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	st := openSummaryTestStore(t)
	t.Setenv("BRIGHT_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")
	setSummarySetting(t, st, "summary.model", "haiku")

	proj, _ := st.Create(ctx, "project", "proj-cli", map[string]any{"title": "CLI Test Project"})
	_, _ = st.Create(ctx, "task", "task-cli", map[string]any{"title": "Verify CLI", "projectId": proj.ID, "status": "done"})

	// 1. Happy path through real ExecSummaryAgent against fake claude CLI.
	res, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeProject,
		TargetID: proj.ID,
	})
	if err != nil {
		t.Fatalf("Summarize via fake CLI: %v", err)
	}
	if res.Status != domain.SummaryStatusDone || res.Report.Title() != "CLI OK" {
		t.Fatalf("expected CLI OK done report, got status=%q title=%q err=%q", res.Status, res.Report.Title(), res.Error)
	}
	recorded, _ := os.ReadFile(argsLog)
	for _, want := range []string{"--output-format", "json", "--model", "haiku", "ENV_REPORT=" + res.Report.ID} {
		if !strings.Contains(string(recorded), want) {
			t.Fatalf("fake claude argv/env missing %q:\n%s", want, string(recorded))
		}
	}

	// 2. Strict timeout through real ExecSummaryAgent against fake slow gemini CLI.
	resTimeout, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeProject,
		TargetID: proj.ID,
		Harness:  "gemini",
		Timeout:  120 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("timeout should gracefully fall back, got err: %v", err)
	}
	if resTimeout.Status != domain.SummaryStatusFailed || !resTimeout.Fallback || !strings.Contains(resTimeout.Error, "timed out") {
		t.Fatalf("expected timeout failure fallback, got %+v", resTimeout)
	}

	// 3. Missing binary -> graceful failure + heuristic fallback.
	resMissing, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeProject,
		TargetID: proj.ID,
		Harness:  "nonexistent-summary-cli-xyz",
	})
	if err != nil {
		t.Fatalf("missing binary should gracefully fall back, got err: %v", err)
	}
	if resMissing.Status != domain.SummaryStatusFailed || !resMissing.Fallback || !strings.Contains(resMissing.Error, "not found") {
		t.Fatalf("expected missing binary failure fallback, got %+v", resMissing)
	}

	// 4. BRIGHT_NO_EXEC=1 disables subprocess execution cleanly.
	t.Setenv("BRIGHT_NO_EXEC", "1")
	resNoExec, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeProject,
		TargetID: proj.ID,
		Harness:  "claude",
	})
	if err != nil {
		t.Fatalf("BRIGHT_NO_EXEC fallback failed: %v", err)
	}
	if resNoExec.Status != domain.SummaryStatusFailed || !resNoExec.Fallback || !strings.Contains(resNoExec.Error, "BRIGHT_NO_EXEC") {
		t.Fatalf("expected BRIGHT_NO_EXEC fallback, got %+v", resNoExec)
	}
}

func TestSummaryMultiLevelScopesAndHeuristicOptOut(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)

	proj, _ := st.Create(ctx, "project", "p-all", map[string]any{"title": "MultiScope"})
	tk, _ := st.Create(ctx, "task", "t-all", map[string]any{"title": "Parent Task", "projectId": proj.ID, "status": "in_progress"})
	pane, _ := st.Create(ctx, "pane", "pane-all", map[string]any{"title": "Pane All", "taskId": tk.ID, "projectId": proj.ID, "runStatus": "idle"})
	tr, _ := st.Create(ctx, "turn", "tr-all", agentTurn(map[string]any{"prompt": "Do work", "response": "Work done", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true}))

	// Heuristic mode must NEVER call AgentRunner.
	setSummarySetting(t, st, "summary.mode", "heuristic")
	called := false
	neverRunner := func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		called = true
		return AgentSummaryResponse{}, errors.New("should not be called")
	}

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)
	restore := SetSummaryAgentRunner(neverRunner)
	defer restore()

	for _, tc := range []struct {
		scope, id string
	}{
		{domain.SummaryScopeTurn, tr.ID},
		{domain.SummaryScopePane, pane.ID},
		{domain.SummaryScopeTask, tk.ID},
		{domain.SummaryScopeProject, proj.ID},
	} {
		res, err := Summarize(ctx, st, SummaryRequest{Scope: tc.scope, TargetID: tc.id})
		if err != nil {
			t.Fatalf("scope %s failed: %v", tc.scope, err)
		}
		if res.Status != domain.SummaryStatusDone || res.Report.StringProp("scope") != tc.scope || res.Report.StringProp("targetRef") != tc.scope+":"+tc.id {
			t.Fatalf("scope %s unexpected report: %+v", tc.scope, res.Report.Props)
		}
	}
	if called {
		t.Fatal("heuristic mode must not invoke AgentRunner")
	}

	// Verify summary.refresh action supports multi-scope via dispatcher.
	actionRes, err := disp.Execute(ctx, "summary.refresh", map[string]any{"paneId": pane.ID})
	if err != nil || actionRes.Data == nil {
		t.Fatalf("summary.refresh paneId failed: res=%+v err=%v", actionRes, err)
	}

	// Off mode skips cleanly without creating new reports.
	setSummarySetting(t, st, "summary.mode", "off")
	offRes, err := Summarize(ctx, st, SummaryRequest{Scope: domain.SummaryScopeTask, TargetID: tk.ID})
	if err != nil || !offRes.Skipped {
		t.Fatalf("expected skipped result in off mode, got res=%+v err=%v", offRes, err)
	}
}

func TestSummaryAgentAutoTagsPropagationAndOptOut(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("BRIGHT_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")
	setSummarySetting(t, st, "summary.auto_tag", true)

	_, _ = st.Upsert(ctx, "tag", "tag-billing", map[string]any{"name": "billing", "color": "amber"})
	tk, _ := st.Create(ctx, "task", "task-tag-1", map[string]any{
		"title": "Fix Billing Modal", "status": "in_progress", "tags": []string{"keep-me"},
	})
	lane, _ := st.Create(ctx, "lane", "lane-tag-1", map[string]any{
		"title": "Billing UI Lane", "laneStatus": "running", "taskId": tk.ID, "tags": []string{"lane-custom"},
	})
	pane, _ := st.Create(ctx, "pane", "pane-tag-1", map[string]any{
		"title": "Worker Tag", "taskId": tk.ID, "runStatus": "idle",
	})
	tr, _ := st.Create(ctx, "turn", "turn-tag-1", agentTurn(map[string]any{
		"prompt": "Fix billing modal focus bug", "response": "Fixed modal focus", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))

	var sawPrompt string
	res, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeTurn,
		TargetID: tr.ID,
		Runner: func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
			sawPrompt = req.Prompt
			return AgentSummaryResponse{
				Harness: "claude",
				Stdout:  `{"title":"Billing Modal Fixed","headline":"Fixed modal focus bug","summary":"Resolved billing modal focus bleed.","status":"done","tags":["billing","#UI","bug","turn","pane"]}`,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if !strings.Contains(sawPrompt, "billing") || !strings.Contains(sawPrompt, `"tags"`) {
		t.Fatalf("agent prompt missing existing tag hint or tags contract:\n%s", sawPrompt)
	}
	// Structural tags ("turn", "pane") must be filtered out of semantic tags.
	for _, want := range []string{"billing", "ui", "bug"} {
		if !res.Report.HasTag(want) {
			t.Fatalf("summary_report missing auto-tag %q (got %v)", want, res.Report.Tags())
		}
	}
	// Turn preserves existing auto-tags ("ai", "turn") AND gains semantic tags.
	gotTurn, _ := st.Get(ctx, tr.Ref())
	for _, want := range []string{"ai", "turn", "billing", "ui", "bug"} {
		if !gotTurn.HasTag(want) {
			t.Fatalf("turn missing tag %q (got %v)", want, gotTurn.Tags())
		}
	}
	// Linked task preserves "keep-me", gains semantic tags, and does NOT gain "turn"/"pane".
	gotTask, _ := st.Get(ctx, tk.Ref())
	for _, want := range []string{"keep-me", "billing", "ui", "bug"} {
		if !gotTask.HasTag(want) {
			t.Fatalf("linked task missing tag %q (got %v)", want, gotTask.Tags())
		}
	}
	for _, noisy := range []string{"turn", "pane"} {
		if gotTask.HasTag(noisy) {
			t.Fatalf("linked task must not receive structural tag %q (got %v)", noisy, gotTask.Tags())
		}
	}
	// Linked active lane preserves "lane-custom" and gains semantic tags.
	gotLane, _ := st.Get(ctx, lane.Ref())
	for _, want := range []string{"lane-custom", "billing", "ui", "bug"} {
		if !gotLane.HasTag(want) {
			t.Fatalf("linked lane missing tag %q (got %v)", want, gotLane.Tags())
		}
	}
	// Newly created semantic tag "ui" must have a tag record in the store.
	tags := listKind(ctx, st, "tag")
	foundUI := false
	for _, tg := range tags {
		if strings.EqualFold(tg.StringProp("name"), "ui") {
			foundUI = true
			break
		}
	}
	if !foundUI {
		t.Fatal("expected canonical tag record created for new semantic tag 'ui'")
	}

	// Opt-out: summary.auto_tag=false must NOT apply tags.
	setSummarySetting(t, st, "summary.auto_tag", false)
	tr2, _ := st.Create(ctx, "turn", "turn-tag-off", agentTurn(map[string]any{
		"prompt": "Optimize perf cache", "response": "Cached", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))
	res2, err := Summarize(ctx, st, SummaryRequest{
		Scope: domain.SummaryScopeTurn, TargetID: tr2.ID, Mode: domain.SummaryModeHeuristic,
	})
	if err != nil {
		t.Fatalf("Summarize auto_tag=false: %v", err)
	}
	if res2.Report.HasTag("perf") {
		t.Fatalf("expected no auto-tags when summary.auto_tag=false, got %v", res2.Report.Tags())
	}
}

func TestSummaryLaneScopeAndRefreshAction(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	setSummarySetting(t, st, "summary.mode", "heuristic")
	setSummarySetting(t, st, "summary.auto_tag", true)

	proj, _ := st.Create(ctx, "project", "proj-lane", map[string]any{"title": "Bright"})
	tk, _ := st.Create(ctx, "task", "task-lane", map[string]any{"title": "Lane Summarizer", "projectId": proj.ID, "status": "in_progress"})
	lane, _ := st.Create(ctx, "lane", "lane-1", map[string]any{
		"title": "Wave 5 Auto-Tagger", "laneStatus": "running", "wave": "5", "branch": "feat/lane-sum", "projectId": proj.ID,
	})
	_, _ = st.Create(ctx, "lane", "lane-1a", map[string]any{
		"title": "Sub-lane Tests", "laneStatus": "done", "parentId": lane.ID,
	})
	pane, _ := st.Create(ctx, "pane", "pane-lane", map[string]any{"title": "Lane Worker", "taskId": tk.ID, "runStatus": "running"})
	_, _ = st.Create(ctx, "turn", "turn-lane", agentTurn(map[string]any{
		"prompt": "Fix navigation keymap bug in lane", "response": "Fixed navigation bug", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))
	_, _ = st.Relate(ctx, lane.Ref(), "track", tk.Ref(), nil)
	_, _ = st.Relate(ctx, lane.Ref(), "claim", pane.Ref(), nil)

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)

	actionRes, err := disp.Execute(ctx, "summary.refresh", map[string]any{"laneId": lane.ID})
	if err != nil {
		t.Fatalf("summary.refresh laneId failed: %v", err)
	}
	rep, ok := actionRes.Data.(domain.Record)
	if !ok || rep.StringProp("scope") != domain.SummaryScopeLane || rep.StringProp("targetRef") != "lane:lane-1" {
		t.Fatalf("unexpected lane summary report: %+v", actionRes.Data)
	}
	body := rep.StringProp("body")
	for _, want := range []string{"Wave 5 Auto-Tagger", "(wave 5)", "1/1 done", "Lane Summarizer", "Lane Worker", "Fix navigation keymap bug in lane"} {
		if !strings.Contains(body, want) {
			t.Fatalf("lane summary report body missing %q:\n%s", want, body)
		}
	}
	// Heuristic auto-tagger should have tagged the lane with semantic feature tags!
	gotLane, _ := st.Get(ctx, lane.Ref())
	if !gotLane.HasTag("navigation") && !gotLane.HasTag("bug") && !gotLane.HasTag("summary") {
		t.Fatalf("expected heuristic semantic tags on lane, got %v", gotLane.Tags())
	}
	if strings.TrimSpace(gotLane.StringProp("summary")) == "" {
		t.Fatalf("expected empty lane.summary to be populated on lane refresh")
	}
}

func TestSummaryOutgoingAutoTagAndSummarize(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.auto_tag", true)
	setSummarySetting(t, st, "summary.auto_summarize", true)

	tk, _ := st.Create(ctx, "task", "task-out", map[string]any{"title": "Improve SQLite query perf", "tags": []string{"existing"}})
	lane, _ := st.Create(ctx, "lane", "lane-out", map[string]any{"title": "Perf Lane", "laneStatus": "running", "taskId": tk.ID})
	pane, _ := st.Create(ctx, "pane", "pane-out", map[string]any{"title": "Worker Out", "taskId": tk.ID, "runStatus": "running"})
	tr, _ := st.Create(ctx, "turn", "turn-out", map[string]any{
		"role": "user", "status": "working", "prompt": "Optimize sqlite query latency and fix slow data index",
		"paneId": pane.ID, "taskId": tk.ID, "unread": false,
	})

	res := AutoTagAndSummarizeOutgoing(ctx, st, tr.ID, tk.ID, pane.ID)
	if res.Skipped {
		t.Fatal("expected outgoing auto-tag not skipped")
	}
	if !strings.Contains(res.PromptSummary, "Optimize sqlite query latency") {
		t.Fatalf("unexpected PromptSummary: %q", res.PromptSummary)
	}
	if len(res.Tags) == 0 {
		t.Fatal("expected inferred outgoing semantic tags")
	}

	// Turn must get promptSummary + tags, while leaving turn.summary empty for incoming write-once summary!
	gotTurn, _ := st.Get(ctx, tr.Ref())
	if gotTurn.StringProp("summary") != "" {
		t.Fatalf("outgoing pass must NOT populate turn.summary (blocks incoming write-once), got %q", gotTurn.StringProp("summary"))
	}
	if gotTurn.StringProp("promptSummary") == "" {
		t.Fatal("expected promptSummary set on outgoing turn")
	}
	if !gotTurn.HasTag("perf") && !gotTurn.HasTag("data") {
		t.Fatalf("expected perf/data tag on outgoing turn, got %v", gotTurn.Tags())
	}
	gotTask, _ := st.Get(ctx, tk.Ref())
	if !gotTask.HasTag("existing") || (!gotTask.HasTag("perf") && !gotTask.HasTag("data")) {
		t.Fatalf("expected non-destructive tags on linked task, got %v", gotTask.Tags())
	}
	gotLane, _ := st.Get(ctx, lane.Ref())
	if !gotLane.HasTag("perf") && !gotLane.HasTag("data") {
		t.Fatalf("expected semantic tags propagated to active lane, got %v", gotLane.Tags())
	}

	// Respects summary.mode=off.
	setSummarySetting(t, st, "summary.mode", "off")
	offRes := AutoTagAndSummarizeOutgoing(ctx, st, tr.ID, tk.ID, pane.ID)
	if !offRes.Skipped {
		t.Fatalf("expected skipped when summary.mode=off, got %+v", offRes)
	}
}
