package workers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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
	setSummarySetting(t, st, "helpers.stagger_sec", 0)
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
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")
	setSummarySetting(t, st, "summary.model", "haiku")
	setSummarySetting(t, st, "summary.write_mode", "json")

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Mabuchii"})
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

	updatedTurn, _ := st.Get(ctx, tr.Ref())
	if !strings.Contains(updatedTurn.StringProp("summary"), "Agent summarizer implemented") {
		t.Fatalf("turn.summary not updated from agent output: %q", updatedTurn.StringProp("summary"))
	}
}

func TestSummaryMCPWriteModePreservesDirectWrites(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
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
		_, err := st.Patch(ctx, domain.Ref{Kind: "summary_report", ID: req.ReportID}, map[string]any{
			"title":      "MCP Authored Report",
			"headline":   "Direct MCP summary saved",
			"summary":    "Written straight to SQLite via Mabuchii MCP.",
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
		res.Report.StringProp("summary") != "Written straight to SQLite via Mabuchii MCP." ||
		res.Report.StringProp("nextStep") != "Review PR" {
		t.Fatalf("MCP-written fields were overwritten or missing: %+v", res.Report.Props)
	}
}

func TestSummarySavedPromptLookupAndModelOverride(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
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
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")

	tk, _ := st.Create(ctx, "task", "task-fail", map[string]any{"title": "Resilient Task", "status": "in_progress"})
	pane, _ := st.Create(ctx, "pane", "pane-fail", map[string]any{"title": "Flaky Worker", "taskId": tk.ID, "runStatus": "idle"})
	tr, _ := st.Create(ctx, "turn", "turn-fail", agentTurn(map[string]any{
		"prompt": "Run checks", "response": "Checks completed cleanly", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))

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
	if strings.TrimSpace(res.Report.StringProp("body")) == "" {
		t.Fatalf("fallback report body must not be empty")
	}
	updatedTurn, _ := st.Get(ctx, tr.Ref())
	if !strings.Contains(updatedTurn.StringProp("summary"), "Checks completed cleanly") {
		t.Fatalf("fallback turn summary missing heuristic content: %q", updatedTurn.StringProp("summary"))
	}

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
	t.Setenv("MABUCHII_NO_EXEC", "")

	binDir := t.TempDir()
	argsLog := filepath.Join(binDir, "args.log")

	fakeClaude := filepath.Join(binDir, "claude")
	script := "#!/bin/sh\n" +
		"[ \"$1\" = auth ] && exit 1\n" +
		"printf '%s\\n' \"$@\" > '" + argsLog + "'\n" +
		"printf 'ENV_REPORT=%s\\n' \"$MABUCHII_SUMMARY_REPORT_ID\" >> '" + argsLog + "'\n" +
		"cat <<'EOF'\n" +
		`{"type":"result","is_error":false,"result":"{\"title\":\"CLI OK\",\"summary\":\"Headless CLI succeeded.\",\"nextStep\":\"Done\"}"}` + "\n" +
		"EOF\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeGemini := filepath.Join(binDir, "gemini")
	slowScript := "#!/bin/sh\nsleep 2\necho '{}'\n"
	if err := os.WriteFile(fakeGemini, []byte(slowScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	st := openSummaryTestStore(t)
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
	setSummarySetting(t, st, "summary.mode", "agent")
	setSummarySetting(t, st, "summary.harness", "claude")
	setSummarySetting(t, st, "summary.model", "haiku")

	proj, _ := st.Create(ctx, "project", "proj-cli", map[string]any{"title": "CLI Test Project"})
	_, _ = st.Create(ctx, "task", "task-cli", map[string]any{"title": "Verify CLI", "projectId": proj.ID, "status": "done"})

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

	t.Setenv("MABUCHII_NO_EXEC", "1")
	resNoExec, err := Summarize(ctx, st, SummaryRequest{
		Scope:    domain.SummaryScopeProject,
		TargetID: proj.ID,
		Harness:  "claude",
	})
	if err != nil {
		t.Fatalf("MABUCHII_NO_EXEC fallback failed: %v", err)
	}
	if resNoExec.Status != domain.SummaryStatusFailed || !resNoExec.Fallback || !strings.Contains(resNoExec.Error, "MABUCHII_NO_EXEC") {
		t.Fatalf("expected MABUCHII_NO_EXEC fallback, got %+v", resNoExec)
	}
}

func TestSummaryMultiLevelScopesAndHeuristicOptOut(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)

	proj, _ := st.Create(ctx, "project", "p-all", map[string]any{"title": "MultiScope"})
	tk, _ := st.Create(ctx, "task", "t-all", map[string]any{"title": "Parent Task", "projectId": proj.ID, "status": "in_progress"})
	pane, _ := st.Create(ctx, "pane", "pane-all", map[string]any{"title": "Pane All", "taskId": tk.ID, "projectId": proj.ID, "runStatus": "idle"})
	tr, _ := st.Create(ctx, "turn", "tr-all", agentTurn(map[string]any{"prompt": "Do work", "response": "Work done", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true}))

	setSummarySetting(t, st, "summary.mode", "heuristic")
	called := false
	neverRunner := func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		called = true
		return AgentSummaryResponse{}, errors.New("should not be called")
	}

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

	setSummarySetting(t, st, "summary.mode", "off")
	offRes, err := Summarize(ctx, st, SummaryRequest{Scope: domain.SummaryScopeTask, TargetID: tk.ID})
	if err != nil || !offRes.Skipped {
		t.Fatalf("expected skipped result in off mode, got res=%+v err=%v", offRes, err)
	}
}

func TestSummaryAgentAutoTagsPropagationAndOptOut(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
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
	for _, want := range []string{"billing", "ui", "bug"} {
		if !res.Report.HasTag(want) {
			t.Fatalf("summary_report missing auto-tag %q (got %v)", want, res.Report.Tags())
		}
	}
	gotTurn, _ := st.Get(ctx, tr.Ref())
	for _, want := range []string{"ai", "turn", "billing", "ui", "bug"} {
		if !gotTurn.HasTag(want) {
			t.Fatalf("turn missing tag %q (got %v)", want, gotTurn.Tags())
		}
	}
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
	gotLane, _ := st.Get(ctx, lane.Ref())
	for _, want := range []string{"lane-custom", "billing", "ui", "bug"} {
		if !gotLane.HasTag(want) {
			t.Fatalf("linked lane missing tag %q (got %v)", want, gotLane.Tags())
		}
	}
	tags := ListKind(ctx, st, "tag")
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

	setSummarySetting(t, st, "summary.mode", "off")
	offRes := AutoTagAndSummarizeOutgoing(ctx, st, tr.ID, tk.ID, pane.ID)
	if !offRes.Skipped {
		t.Fatalf("expected skipped when summary.mode=off, got %+v", offRes)
	}
}

func TestMergeTagsIntoRecordSkipsTagPrograms(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)

	tr, err := st.Create(ctx, "turn", "turn-topic-agent", agentTurn(map[string]any{
		"title":    "Explain how agents work",
		"prompt":   "How do agents coordinate?",
		"response": "Agents coordinate via the store.",
		"status":   "done",
	}))
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}

	merged, changed := mergeTagsIntoRecord(ctx, st, tr.Ref(), []string{"agent", "ai", "tooling"})
	if !changed {
		t.Fatalf("expected tags changed, got merged=%v", merged)
	}
	gotTurn, err := st.Get(ctx, tr.Ref())
	if err != nil {
		t.Fatalf("get turn: %v", err)
	}
	for _, want := range []string{"agent", "ai", "tooling"} {
		if !gotTurn.HasTag(want) {
			t.Fatalf("turn missing topic tag %q (got %v)", want, gotTurn.Tags())
		}
	}
	if agentTasks := ListKind(ctx, st, "agent_task"); len(agentTasks) != 0 {
		t.Fatalf("mergeTagsIntoRecord must not fire tag-agent makes: agent_task; got %+v", agentTasks)
	}

	// applySummaryAutoTags propagating "agent" onto turn/task/lane must also create zero agent_tasks.
	tk, _ := st.Create(ctx, "task", "task-topic-agent", map[string]any{"title": "Review agent logs"})
	applySummaryAutoTags(ctx, st, domain.Ref{}, scopeData{targetRef: tr.Ref(), taskID: tk.ID}, []string{"agent", "tooling"})
	if agentTasks := ListKind(ctx, st, "agent_task"); len(agentTasks) != 0 {
		t.Fatalf("applySummaryAutoTags must not create spurious agent_tasks; got %+v", agentTasks)
	}
}

func TestPaneSummaryKeepsTheReportOfTheModelAndTriesAgainAfterAFailure(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	setSummarySetting(t, st, "summary.mode", "agent")
	calls, fail := 0, true
	defer SetSummaryAgentRunner(func(context.Context, AgentSummaryRequest) (AgentSummaryResponse, error) {
		calls++
		if fail {
			return AgentSummaryResponse{}, errors.New("no model")
		}
		return AgentSummaryResponse{Stdout: `{"title":"From the model","headline":"From the model","summary":"The model wrote this","outline":"The model wrote this","status":"done"}`}, nil
	})()
	pane, _ := st.Create(ctx, "pane", "pane-keep", map[string]any{"title": "Keep", "harness": "claude", "runStatus": "idle"})
	addTurn := func(id string) {
		_, _ = st.Create(ctx, "turn", id, agentTurn(map[string]any{"prompt": "Do " + id, "response": "Done", "summary": "Did " + id, "paneId": pane.ID, "status": "done", "unread": true}))
	}
	upsert := func() domain.Record {
		t.Helper()
		rep, ok, err := UpsertPaneSummaryReport(ctx, st, pane.ID)
		if err != nil || !ok {
			t.Fatalf("upsert: ok=%v err=%v", ok, err)
		}
		return rep
	}
	addTurn("one")

	if _, err := Summarize(ctx, st, SummaryRequest{Scope: domain.SummaryScopePane, TargetID: pane.ID}); err != nil {
		t.Fatal(err)
	}
	if now, _ := st.Get(ctx, pane.Ref()); now.StringProp("summary") != "" || now.StringProp("summarizedAt") != "" {
		t.Fatalf("a failed run wrote onto the pane: %+v", now.Props)
	}

	fail = false
	first := upsert()
	if calls != 2 || !strings.Contains(first.StringProp("summary"), "The model wrote this") {
		t.Fatalf("after a failure the model must be asked again: calls=%d report=%+v", calls, first.Props)
	}
	if again := upsert(); calls != 2 || again.ID != first.ID || again.StringProp("summary") != first.StringProp("summary") || again.StringProp("mode") != "agent" {
		t.Fatalf("a report that covers all turns must stay as it is: calls=%d report=%+v", calls, again.Props)
	}
	if _, _, err := MarkSummaryRead(ctx, st, first.ID, true); err != nil {
		t.Fatal(err)
	}
	if again := upsert(); again.ID != first.ID || calls != 2 {
		t.Fatalf("a read report got a second one without a new turn: %s, calls=%d", again.ID, calls)
	}

	time.Sleep(1100 * time.Millisecond) // times in a report have whole seconds
	addTurn("two")
	if next := upsert(); next.ID == first.ID || next.IntProp("turnCount") != 1 {
		t.Fatalf("a new turn needs a new report: %+v", next.Props)
	}

	setSummarySetting(t, st, "summary.mode", "off")
	if _, ok, _ := UpsertPaneSummaryReport(ctx, st, pane.ID); ok {
		t.Fatal("with summaries off no report is made")
	}
}
