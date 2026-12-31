package dispatch_test

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
)

func assertPromptArtifactCaptured(t *testing.T, f *promptFixture, kind, prop, val, wantTask, wantProj string) domain.Record {
	t.Helper()
	ctx := context.Background()
	recs, err := f.st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{prop: val}})
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 %s (%s=%q), got len=%d err=%v", kind, prop, val, len(recs), err)
	}
	rec := recs[0]
	if !rec.BoolProp("starred") || !rec.BoolProp("pinned") || !rec.BoolProp("fromUserPrompt") {
		t.Errorf("%s expected starred+pinned+fromUserPrompt, got %+v", rec.Ref(), rec.Props)
	}
	if wantProj != "" && rec.StringProp("projectId") != wantProj {
		t.Errorf("%s projectId = %q, want %q", rec.Ref(), rec.StringProp("projectId"), wantProj)
	}
	if wantTask != "" {
		rels, _ := f.st.Related(ctx, domain.Ref{Kind: "task", ID: wantTask}, "has_artifact")
		found := false
		for _, r := range rels {
			if r.To == rec.Ref() || r.From == rec.Ref() {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s missing has_artifact edge to task:%s", rec.Ref(), wantTask)
		}
	}
	if wantProj != "" {
		rels, _ := f.st.Related(ctx, rec.Ref(), "in_project")
		found := false
		for _, r := range rels {
			if r.To.ID == wantProj || r.From.ID == wantProj {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s missing in_project edge to project:%s", rec.Ref(), wantProj)
		}
	}
	return rec
}

func TestDispatchPromptScanningAcrossAllPromptEntrypoints(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)
	_, _ = f.st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

	proj, err := f.st.Create(ctx, "project", "proj-disp", map[string]any{"title": "Dispatch Project"})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := f.st.Create(ctx, "task", "task-disp", map[string]any{
		"title":     "Dispatch Task",
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)

	// Live pane wired to task & project.
	paneRec, err := f.st.Create(ctx, "pane", "pane-live", map[string]any{
		"title":     "Live Worker",
		"harness":   "claude",
		"taskId":    tk.ID,
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{
		ID: paneRec.ID, Title: "Live Worker", Harness: "claude", TaskID: tk.ID, Status: "idle", Alive: true,
	})

	// 1. pane.send
	if _, err := f.disp.Execute(ctx, "pane.send", map[string]any{
		"id":   paneRec.ID,
		"text": "Please review https://pane-send.example.com/spec and @docs/pane-send.md",
	}); err != nil {
		t.Fatalf("pane.send: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://pane-send.example.com/spec", tk.ID, proj.ID)
	doc := assertPromptArtifactCaptured(t, f, "document", "path", "docs/pane-send.md", tk.ID, proj.ID)
	links, err := f.st.Related(ctx, doc.Ref(), "")
	if err != nil {
		t.Fatal(err)
	}
	for target, edge := range map[domain.Ref]string{paneRec.Ref(): "captured", tk.Ref(): "has_artifact", proj.Ref(): "in_project"} {
		count := 0
		for _, link := range links {
			if link.From == target || link.To == target {
				count++
				if link.Edge != edge {
					t.Errorf("extra link to %s: %+v", target, link)
				}
			}
		}
		if count != 1 {
			t.Errorf("got %d links to %s", count, target)
		}
	}
	if seen, err := f.st.EverLinked(ctx, paneRec.Ref(), "captured"); err != nil || !seen {
		// The URL above is a link record and keeps its own history.
		t.Fatalf("link history: %v %v", seen, err)
	}
	if seen, err := f.st.EverLinked(ctx, doc.Ref(), "in_project"); err != nil || seen {
		t.Fatalf("automatic document history: %v %v", seen, err)
	}

	// 2. task.send_prompt (existing live pane)
	if _, err := f.disp.Execute(ctx, "task.send_prompt", map[string]any{
		"id":     tk.ID,
		"paneId": paneRec.ID,
		"text":   "Check https://task-send-live.example.com/api",
	}); err != nil {
		t.Fatalf("task.send_prompt live: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://task-send-live.example.com/api", tk.ID, proj.ID)

	// 3. task.send_prompt (spawnNew -> delegates to pane.spawn)
	if _, err := f.disp.Execute(ctx, "task.send_prompt", map[string]any{
		"id":       tk.ID,
		"spawnNew": true,
		"text":     "Check https://task-send-spawn.example.com/guide",
	}); err != nil {
		t.Fatalf("task.send_prompt spawnNew: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://task-send-spawn.example.com/guide", tk.ID, proj.ID)

	// 4. turn.reply (existing live pane)
	origTurn, err := f.st.Create(ctx, "turn", "turn-orig", map[string]any{
		"paneId":  paneRec.ID,
		"taskId":  tk.ID,
		"harness": "claude",
		"status":  "done",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.disp.Execute(ctx, "turn.reply", map[string]any{
		"id":   origTurn.ID,
		"text": "Follow https://turn-reply.example.com/notes and internal/dispatch/dispatcher.go",
	}); err != nil {
		t.Fatalf("turn.reply: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://turn-reply.example.com/notes", tk.ID, proj.ID)
	assertPromptArtifactCaptured(t, f, domain.CodeFileKind, "path", "internal/dispatch/dispatcher.go", tk.ID, proj.ID)

	// 5. pane.spawn directly with prompt
	if _, err := f.disp.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "claude",
		"title":   "Direct Spawn",
		"taskId":  tk.ID,
		"prompt":  "Review https://github.com/acme/bright/pull/606",
	}); err != nil {
		t.Fatalf("pane.spawn: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "pr", "url", "https://github.com/acme/bright/pull/606", tk.ID, proj.ID)

	// 6. task.dispatch_agent
	if _, err := f.disp.Execute(ctx, "task.dispatch_agent", map[string]any{
		"id":     tk.ID,
		"prompt": "Use https://dispatch-agent.example.com/design as reference",
	}); err != nil {
		t.Fatalf("task.dispatch_agent: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://dispatch-agent.example.com/design", tk.ID, proj.ID)

	// 7. question.answer
	q1, err := f.st.Create(ctx, "question", "q-ans-1", map[string]any{
		"title":  "Which spec should I follow?",
		"status": "open",
		"paneId": paneRec.ID,
		"taskId": tk.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.disp.Execute(ctx, "question.answer", map[string]any{
		"id":     q1.ID,
		"answer": "Follow https://answer-spec.example.com/v2 and @docs/answer.md",
	}); err != nil {
		t.Fatalf("question.answer: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://answer-spec.example.com/v2", tk.ID, proj.ID)
	assertPromptArtifactCaptured(t, f, "document", "path", "docs/answer.md", tk.ID, proj.ID)

	// 8. question.answer_batch
	q2, err := f.st.Create(ctx, "question", "q-ans-2", map[string]any{
		"title":  "Which PR?",
		"status": "open",
		"paneId": paneRec.ID,
		"taskId": tk.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.disp.Execute(ctx, "question.answer_batch", map[string]any{
		"answers": []any{
			map[string]any{
				"id":     q2.ID,
				"answer": "Base on https://github.com/acme/bright/pull/707",
			},
		},
	}); err != nil {
		t.Fatalf("question.answer_batch: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "pr", "url", "https://github.com/acme/bright/pull/707", tk.ID, proj.ID)
}

func TestDispatcherSetSignalsSharesExtractorState(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)

	proj, _ := f.st.Create(ctx, "project", "proj-shared", map[string]any{"title": "Shared Project"})
	tk, _ := f.st.Create(ctx, "task", "task-shared", map[string]any{"title": "Shared Task", "projectId": proj.ID})
	pane, _ := f.st.Create(ctx, "pane", "pane-shared", map[string]any{"title": "Shared Pane", "taskId": tk.ID, "projectId": proj.ID})
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: pane.ID, TaskID: tk.ID, Alive: true})

	sharedExt := signals.NewExtractor(f.st)
	f.disp.SetSignals(sharedExt)

	// First seen via ordinary agent output on shared extractor (unstarred, unpinned).
	sharedExt.Scan(ctx, "pane-other", "", "Agent noticed https://shared.example.com/item")
	before, _ := f.st.List(ctx, domain.Query{Kind: "link", Filters: map[string]string{"url": "https://shared.example.com/item"}})
	if len(before) != 1 || before[0].BoolProp("starred") {
		t.Fatalf("expected unstarred initial link, got %+v", before)
	}

	// Mentioning it in pane.send promotes the SAME record cleanly via the shared extractor!
	if _, err := f.disp.Execute(ctx, "pane.send", map[string]any{
		"id":   pane.ID,
		"text": "Please focus on https://shared.example.com/item",
	}); err != nil {
		t.Fatalf("pane.send: %v", err)
	}
	assertPromptArtifactCaptured(t, f, "link", "url", "https://shared.example.com/item", tk.ID, proj.ID)
}

func TestRecordCopyTextForService(t *testing.T) {
	withURL := domain.Record{
		Kind: "service",
		ID:   "svc-1",
		Props: map[string]any{
			"title": "Service :3000",
			"url":   "http://localhost:3000",
		},
	}
	if got := dispatch.RecordCopyText(withURL); got != "http://localhost:3000" {
		t.Errorf("RecordCopyText(service with url) = %q, want http://localhost:3000", got)
	}

	withoutURL := domain.Record{
		Kind: "service",
		ID:   "svc-2",
		Props: map[string]any{
			"title": "Service :4000",
		},
	}
	if got := dispatch.RecordCopyText(withoutURL); got != "Service :4000" {
		t.Errorf("RecordCopyText(service without url) = %q, want Service :4000", got)
	}
}
