package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestNounCommonActionsCoverage(t *testing.T) {
	ctx := context.Background()
	st, disp, sm := newExtractTestEnv(t)

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Proj"})
	task, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Main task", "projectId": proj.ID})
	pane, _ := st.Create(ctx, "pane", "pane-1", map[string]any{
		"title": "Agent 1", "harness": "claude", "runStatus": "running",
		"taskId": task.ID, "projectId": proj.ID, "transcriptPath": "/tmp/pane-1.jsonl",
	})
	sm.panes = append(sm.panes, mux.PaneInfo{ID: pane.ID, Title: pane.Title(), Harness: "claude", Alive: true})
	sm.snapshots[pane.ID] = "line one\n? for shortcuts\nline two\n"

	turn, _ := st.Create(ctx, "turn", "turn-1", map[string]any{
		"title": "Turn 1", "paneId": pane.ID, "taskId": task.ID, "projectId": proj.ID,
		"prompt": "do it", "response": "all done!", "transcriptPath": "/tmp/turn-1.jsonl",
	})

	// context.open (Show fallback) & context.goto_source
	ctxRec, _ := st.Create(ctx, "context", "ctx-1", map[string]any{
		"title": "Design note", "contextKind": "note", "body": "Important details",
		"sourceRef": turn.Ref().String(), "projectId": proj.ID,
	})
	if res, err := disp.Execute(ctx, "context.open", map[string]any{"id": ctxRec.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("context.open fallback: res=%+v err=%v", res, err)
	}
	if res, err := disp.Execute(ctx, "context.goto_source", map[string]any{"id": ctxRec.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("context.goto_source: res=%+v err=%v", res, err)
	}

	// theme.apply
	theme, _ := st.Create(ctx, "theme", "solarized-test", map[string]any{"title": "Solarized Test"})
	if _, err := disp.Execute(ctx, "theme.apply", map[string]any{"id": theme.ID}); err != nil {
		t.Fatalf("theme.apply: %v", err)
	}
	if s, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}); err != nil || s.StringProp("value") != theme.ID {
		t.Fatalf("expected ui.theme=%s, got %q err=%v", theme.ID, s.StringProp("value"), err)
	}

	// decision.accept_recommended, decision.goto_source, decision.to_task
	decRes, err := disp.Execute(ctx, "decision.ask", map[string]any{
		"title": "Ship now?", "choices": []any{"Ship", "Wait"}, "recommended": "Ship",
		"paneId": pane.ID, "taskId": task.ID, "projectId": proj.ID,
	})
	if err != nil {
		t.Fatalf("decision.ask: %v", err)
	}
	dec := decRes.Data.(domain.Record)
	if res, err := disp.Execute(ctx, "decision.goto_source", map[string]any{"id": dec.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("decision.goto_source: res=%+v err=%v", res, err)
	}
	if _, err := disp.Execute(ctx, "decision.accept_recommended", map[string]any{"id": dec.ID}); err != nil {
		t.Fatalf("decision.accept_recommended: %v", err)
	}
	if updated, _ := st.Get(ctx, dec.Ref()); updated.StringProp("answer") != "Ship" {
		t.Fatalf("expected accepted answer Ship, got %q", updated.StringProp("answer"))
	}
	if _, err := disp.Execute(ctx, "decision.to_task", map[string]any{"id": dec.ID}); err != nil {
		t.Fatalf("decision.to_task: %v", err)
	}

	// question.reopen & question.save_context
	q, _ := st.Create(ctx, "question", "q-1", map[string]any{
		"title": "How does auth work?", "answer": "Bearer token", "status": "answered",
		"taskId": task.ID, "paneId": pane.ID, "projectId": proj.ID,
	})
	if _, err := disp.Execute(ctx, "question.reopen", map[string]any{"id": q.ID}); err != nil {
		t.Fatalf("question.reopen: %v", err)
	}
	if updated, _ := st.Get(ctx, q.Ref()); updated.StringProp("status") != "open" {
		t.Fatalf("expected question status=open, got %q", updated.StringProp("status"))
	}
	if _, err := disp.Execute(ctx, "question.save_context", map[string]any{"id": q.ID}); err != nil {
		t.Fatalf("question.save_context: %v", err)
	}

	// snippet.send_to_pane, snippet.ask_agent, code_file.ask_agent
	sn, _ := st.Create(ctx, "snippet", "sn-1", map[string]any{
		"title": "Helper", "language": "go", "code": "func x() int { return 1 }", "paneId": pane.ID,
	})
	if _, err := disp.Execute(ctx, "snippet.send_to_pane", map[string]any{"id": sn.ID}); err != nil {
		t.Fatalf("snippet.send_to_pane: %v", err)
	}
	if _, err := disp.Execute(ctx, "snippet.ask_agent", map[string]any{"id": sn.ID, "question": "Explain this", "paneId": pane.ID}); err != nil {
		t.Fatalf("snippet.ask_agent: %v", err)
	}
	cf, _ := st.Create(ctx, "code_file", "cf-1", map[string]any{"title": "main.go", "path": "/tmp/main.go"})
	if _, err := disp.Execute(ctx, "code_file.ask_agent", map[string]any{"id": cf.ID, "question": "Review", "paneId": pane.ID}); err != nil {
		t.Fatalf("code_file.ask_agent: %v", err)
	}

	// agent_task.open_turn & agent_task.promote_to_task
	at, _ := st.Create(ctx, "agent_task", "at-1", map[string]any{
		"title": "Investigate flake", "request": "Find root cause", "lastTurnId": turn.ID, "projectId": proj.ID,
	})
	if res, err := disp.Execute(ctx, "agent_task.open_turn", map[string]any{"id": at.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("agent_task.open_turn: res=%+v err=%v", res, err)
	}
	if _, err := disp.Execute(ctx, "agent_task.promote_to_task", map[string]any{"id": at.ID}); err != nil {
		t.Fatalf("agent_task.promote_to_task: %v", err)
	}

	// stage_log.resolve & stage_log.to_task
	sl, _ := st.Create(ctx, "stage_log", "sl-1", map[string]any{
		"title": "Flaky vet", "logKind": "issue", "state": "open", "severity": "error", "stage": "testing",
	})
	if _, err := disp.Execute(ctx, "stage_log.resolve", map[string]any{"id": sl.ID, "note": "fixed"}); err != nil {
		t.Fatalf("stage_log.resolve: %v", err)
	}
	if updated, _ := st.Get(ctx, sl.Ref()); updated.StringProp("state") != "resolved" {
		t.Fatalf("expected stage_log state=resolved, got %q", updated.StringProp("state"))
	}
	if _, err := disp.Execute(ctx, "stage_log.to_task", map[string]any{"id": sl.ID}); err != nil {
		t.Fatalf("stage_log.to_task: %v", err)
	}

	// qa_review.approve & qa_review.reject
	qa, _ := st.Create(ctx, "qa_review", "qa-1", map[string]any{"title": "Check modal", "status": "pending"})
	if _, err := disp.Execute(ctx, "qa_review.approve", map[string]any{"id": qa.ID, "notes": "LGTM"}); err != nil {
		t.Fatalf("qa_review.approve: %v", err)
	}
	if updated, _ := st.Get(ctx, qa.Ref()); updated.StringProp("status") != "approved" || updated.StringProp("reviewedAt") == "" {
		t.Fatalf("expected approved with reviewedAt, got %+v", updated.Props)
	}
	if _, err := disp.Execute(ctx, "qa_review.reject", map[string]any{"id": qa.ID, "notes": "regression"}); err != nil {
		t.Fatalf("qa_review.reject: %v", err)
	}
	if updated, _ := st.Get(ctx, qa.Ref()); updated.StringProp("status") != "rejected" {
		t.Fatalf("expected rejected, got %q", updated.StringProp("status"))
	}

	// run.cancel & run.open_manifest
	runRec, _ := st.Create(ctx, "run", "run-1", map[string]any{
		"title": "Release run", "status": "running", "manifestPath": "/tmp/run-manifest.json",
	})
	if _, err := disp.Execute(ctx, "run.open_manifest", map[string]any{"id": runRec.ID}); err != nil {
		t.Fatalf("run.open_manifest: %v", err)
	}
	if _, err := disp.Execute(ctx, "run.cancel", map[string]any{"id": runRec.ID}); err != nil {
		t.Fatalf("run.cancel: %v", err)
	}
	if updated, _ := st.Get(ctx, runRec.Ref()); updated.StringProp("status") != "cancelled" {
		t.Fatalf("expected run status=cancelled, got %q", updated.StringProp("status"))
	}

	// queue_entry.open_run
	qe, _ := st.Create(ctx, "queue_entry", "qe-1", map[string]any{"title": "Branch A", "runId": runRec.ID, "state": "taken"})
	if res, err := disp.Execute(ctx, "queue_entry.open_run", map[string]any{"id": qe.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("queue_entry.open_run: res=%+v err=%v", res, err)
	}

	// turn.copy_response, turn.open_transcript, pane.open_transcript, pane.copy_snapshot
	if res, err := disp.Execute(ctx, "turn.copy_response", map[string]any{"id": turn.ID}); err != nil || res.Data.(map[string]any)["response"] != "all done!" {
		t.Fatalf("turn.copy_response: res=%+v err=%v", res, err)
	}
	if _, err := disp.Execute(ctx, "turn.open_transcript", map[string]any{"id": turn.ID}); err != nil {
		t.Fatalf("turn.open_transcript: %v", err)
	}
	if _, err := disp.Execute(ctx, "pane.open_transcript", map[string]any{"id": pane.ID}); err != nil {
		t.Fatalf("pane.open_transcript: %v", err)
	}
	if res, err := disp.Execute(ctx, "pane.copy_snapshot", map[string]any{"id": pane.ID}); err != nil || strings.Contains(res.Data.(map[string]any)["text"].(string), "? for shortcuts") {
		t.Fatalf("pane.copy_snapshot: res=%+v err=%v", res, err)
	}

	// comment.goto_target, comment.to_task
	cm, _ := st.Create(ctx, "comment", "cm-1", map[string]any{
		"title": "Fix typo", "body": "Line 10 typo", "targetKind": "task", "targetId": task.ID, "projectId": proj.ID,
	})
	if res, err := disp.Execute(ctx, "comment.goto_target", map[string]any{"id": cm.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("comment.goto_target: res=%+v err=%v", res, err)
	}
	if _, err := disp.Execute(ctx, "comment.to_task", map[string]any{"id": cm.ID}); err != nil {
		t.Fatalf("comment.to_task: %v", err)
	}

	// summary_report.goto_source
	sr, _ := st.Create(ctx, "summary_report", "sr-1", map[string]any{"title": "Pane summary", "targetRef": pane.Ref().String()})
	if res, err := disp.Execute(ctx, "summary_report.goto_source", map[string]any{"id": sr.ID}); err != nil || res.UIEffect != "record.show" {
		t.Fatalf("summary_report.goto_source: res=%+v err=%v", res, err)
	}

	// profile.set_default
	prof, _ := st.Create(ctx, "profile", "prof-fast", map[string]any{"title": "Fast Claude", "harness": "claude"})
	if _, err := disp.Execute(ctx, "profile.set_default", map[string]any{"id": prof.ID}); err != nil {
		t.Fatalf("profile.set_default: %v", err)
	}
	if s, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "agent.default_profile"}); err != nil || s.StringProp("value") != prof.ID {
		t.Fatalf("expected agent.default_profile=%s, got %q err=%v", prof.ID, s.StringProp("value"), err)
	}

	// pr.copy_number & link.copy_markdown
	pr, _ := st.Create(ctx, "pr", "pr-1", map[string]any{"title": "Add actions", "number": 128})
	if res, err := disp.Execute(ctx, "pr.copy_number", map[string]any{"id": pr.ID}); err != nil || res.Data.(map[string]any)["text"] != "#128" {
		t.Fatalf("pr.copy_number: res=%+v err=%v", res, err)
	}
	lk, _ := st.Create(ctx, "link", "lk-1", map[string]any{"title": "Docs [v2]", "url": "https://example.com/v2"})
	if res, err := disp.Execute(ctx, "link.copy_markdown", map[string]any{"id": lk.ID}); err != nil || res.Data.(map[string]any)["markdown"] != `[Docs [v2\]](https://example.com/v2)` {
		t.Fatalf("link.copy_markdown: res=%+v err=%v", res, err)
	}
}
