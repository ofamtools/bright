package signals

import (
	"context"
	"encoding/json"
	"testing"

	"bright/internal/domain"
)

func hasProjectEdge(t *testing.T, ctx context.Context, ext *Extractor, ref domain.Ref, projectID string) bool {
	t.Helper()
	rels, err := ext.store.Related(ctx, ref, "in_project")
	if err != nil {
		t.Fatalf("related in_project for %s: %v", ref, err)
	}
	for _, rel := range rels {
		other := rel.To
		if other == ref {
			other = rel.From
		}
		if other.Kind == "project" && other.ID == projectID {
			return true
		}
	}
	return false
}

func hasTaskArtifactEdge(t *testing.T, ctx context.Context, ext *Extractor, taskID string, ref domain.Ref) bool {
	t.Helper()
	rels, err := ext.store.Related(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_artifact")
	if err != nil {
		t.Fatalf("related has_artifact for task:%s: %v", taskID, err)
	}
	for _, rel := range rels {
		if rel.To == ref || rel.From == ref {
			return true
		}
	}
	return false
}

func assertPromotedPromptArtifact(t *testing.T, rec domain.Record) {
	t.Helper()
	if !rec.BoolProp("starred") {
		t.Errorf("%s expected starred=true, got props=%+v", rec.Ref(), rec.Props)
	}
	if !rec.BoolProp("pinned") {
		t.Errorf("%s expected pinned=true, got props=%+v", rec.Ref(), rec.Props)
	}
	if !rec.BoolProp("fromUserPrompt") {
		t.Errorf("%s expected fromUserPrompt=true, got props=%+v", rec.Ref(), rec.Props)
	}
	if got := rec.StringProp("captureSource"); got != "user_prompt" {
		t.Errorf("%s expected captureSource=user_prompt, got %q", rec.Ref(), got)
	}
}

func TestUserPromptHooksStarPinAndAttachToProjectAndAncestorTasks(t *testing.T) {
	wait := typedTurnWait
	typedTurnWait = 0
	t.Cleanup(func() { typedTurnWait = wait })

	ctx := context.Background()
	st := openTestStore(t)

	projRoot, _ := st.Create(ctx, "project", "proj-root", map[string]any{"title": "Root Project"})
	projPane, _ := st.Create(ctx, "project", "proj-pane", map[string]any{"title": "Pane Project"})

	// Root task owns proj-root via in_project; grandchild subtask inherits it via parentId chain.
	rootTask, _ := st.Create(ctx, "task", "task-root", map[string]any{"title": "Root Epic"})
	_, _ = st.Relate(ctx, rootTask.Ref(), "in_project", projRoot.Ref(), nil)
	midTask, _ := st.Create(ctx, "task", "task-mid", map[string]any{"title": "Mid Story", "parentId": rootTask.ID})
	leafTask, _ := st.Create(ctx, "task", "task-leaf", map[string]any{"title": "Leaf Subtask", "parentId": midTask.ID})

	// Pane 1: Claude Code UserPromptSubmit on leafTask (inherits proj-root via ancestor tasks + proj-pane via pane.projectId).
	_, _ = st.Create(ctx, "pane", "pane-claude", map[string]any{
		"title":     "Claude Session",
		"harness":   "claude",
		"taskId":    leafTask.ID,
		"projectId": projPane.ID,
	})

	// Pane 2: Gemini CLI BeforeAgent on leafTask (inherits proj-root via ancestor tasks only).
	_, _ = st.Create(ctx, "pane", "pane-gemini", map[string]any{
		"title":   "Gemini Session",
		"harness": "gemini",
		"taskId":  leafTask.ID,
	})

	ext := NewExtractor(st)

	// 1. Claude Code UserPromptSubmit carrying URL, file path, and PR URL.
	claudePayload := json.RawMessage(`{
		"harness": "claude",
		"pane_id": "pane-claude",
		"session_id": "sess-1",
		"hook_event_name": "UserPromptSubmit",
		"prompt_id": "p-1",
		"prompt": "Please review https://github.com/acme/bright/pull/777, read https://docs.example.com/architecture and update internal/signals/extractor.go"
	}`)
	evClaude, err := ParseHookPayload(claudePayload)
	if err != nil {
		t.Fatalf("ParseHookPayload claude: %v", err)
	}
	resClaude := ext.IngestHook(ctx, evClaude)
	if resClaude.Created != 3 {
		t.Fatalf("expected 3 created prompt artifacts from UserPromptSubmit, got %+v", resClaude)
	}

	for _, kind := range []string{"pr", "link", "document"} {
		recs, err := st.List(ctx, domain.Query{Kind: kind})
		if err != nil || len(recs) != 1 {
			t.Fatalf("expected 1 %s record, got len=%d err=%v", kind, len(recs), err)
		}
		rec := recs[0]
		assertPromotedPromptArtifact(t, rec)
		if rec.StringProp("taskId") != leafTask.ID {
			t.Errorf("%s taskId = %q, want %q", rec.Ref(), rec.StringProp("taskId"), leafTask.ID)
		}
		if !hasTaskArtifactEdge(t, ctx, ext, leafTask.ID, rec.Ref()) {
			t.Errorf("%s missing has_artifact edge to %s", rec.Ref(), leafTask.ID)
		}
		if !hasProjectEdge(t, ctx, ext, rec.Ref(), projRoot.ID) {
			t.Errorf("%s missing inherited ancestor-task in_project edge to %s", rec.Ref(), projRoot.ID)
		}
		if !hasProjectEdge(t, ctx, ext, rec.Ref(), projPane.ID) {
			t.Errorf("%s missing pane in_project edge to %s", rec.Ref(), projPane.ID)
		}
	}

	// 2. Gemini CLI BeforeAgent carrying a fenced snippet and a doc path.
	geminiPayload, err := json.Marshal(map[string]any{
		"harness":         "gemini",
		"pane_id":         "pane-gemini",
		"session_id":      "sess-2",
		"hook_event_name": "BeforeAgent",
		"prompt":          "Keep docs/purpose.md in mind:\n```go\nfunc PinMe() bool { return true }\n```",
	})
	if err != nil {
		t.Fatalf("marshal gemini payload: %v", err)
	}
	evGemini, err := ParseHookPayload(geminiPayload)
	if err != nil {
		t.Fatalf("ParseHookPayload gemini: %v", err)
	}
	resGemini := ext.IngestHook(ctx, evGemini)
	if resGemini.Created != 2 {
		t.Fatalf("expected 2 created prompt artifacts from BeforeAgent, got %+v", resGemini)
	}

	docs, _ := st.List(ctx, domain.Query{Kind: "document", Filters: map[string]string{"path": "docs/purpose.md"}})
	if len(docs) != 1 {
		t.Fatalf("expected docs/purpose.md record, got %+v", docs)
	}
	assertPromotedPromptArtifact(t, docs[0])
	if !hasProjectEdge(t, ctx, ext, docs[0].Ref(), projRoot.ID) {
		t.Errorf("docs/purpose.md missing ancestor-task in_project edge to %s", projRoot.ID)
	}
	if !hasTaskArtifactEdge(t, ctx, ext, leafTask.ID, docs[0].Ref()) {
		t.Errorf("docs/purpose.md missing has_artifact edge to %s", leafTask.ID)
	}

	snips, _ := st.List(ctx, domain.Query{Kind: "snippet"})
	if len(snips) != 1 {
		t.Fatalf("expected 1 snippet record, got %+v", snips)
	}
	assertPromotedPromptArtifact(t, snips[0])
	if !hasProjectEdge(t, ctx, ext, snips[0].Ref(), projRoot.ID) {
		t.Errorf("snippet missing ancestor-task in_project edge to %s", projRoot.ID)
	}

	// 3. System-injected tool notification in prompt MUST NOT create/star artifacts.
	sysPayload := json.RawMessage(`{
		"harness": "claude",
		"pane_id": "pane-claude",
		"session_id": "sess-1",
		"hook_event_name": "UserPromptSubmit",
		"prompt_id": "p-sys",
		"prompt": "<task-notification>See https://noise.example.com/ignored</task-notification>"
	}`)
	evSys, err := ParseHookPayload(sysPayload)
	if err != nil {
		t.Fatalf("ParseHookPayload system: %v", err)
	}
	resSys := ext.IngestHook(ctx, evSys)
	if resSys.Created != 0 || resSys.Updated != 0 {
		t.Fatalf("system-injected prompt should capture nothing, got %+v", resSys)
	}
}

func TestRemetioningExistingArtifactInUserPromptPromotesAndAttachesToProject(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-promo", map[string]any{"title": "Promo Project"})
	tk, _ := st.Create(ctx, "task", "task-promo", map[string]any{"title": "Promo Task"})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)

	ext := NewExtractor(st)

	// 1. Artifact first captured via ordinary agent output (Scan) with no project, unstarred, unpinned.
	if n := ext.Scan(ctx, "pane-other", "", "Agent saw https://example.com/existing-spec and docs/existing.md"); n != 2 {
		t.Fatalf("expected 2 initial scan artifacts, got %d", n)
	}
	lnkBefore, _ := st.List(ctx, domain.Query{Kind: "link"})
	if len(lnkBefore) != 1 || lnkBefore[0].BoolProp("starred") || lnkBefore[0].BoolProp("pinned") {
		t.Fatalf("initial scan link should be unstarred/unpinned, got %+v", lnkBefore)
	}
	if hasProjectEdge(t, ctx, ext, lnkBefore[0].Ref(), proj.ID) {
		t.Fatalf("initial scan link should not be attached to %s yet", proj.ID)
	}

	// 2. Also pre-create a manual custom-ID document in the store (unseen by this Extractor).
	manualDoc, err := st.Create(ctx, "document", "doc-manual-id", map[string]any{
		"title":  "Custom Architecture Guide",
		"path":   "docs/custom-guide.md",
		"format": "md",
	})
	if err != nil {
		t.Fatalf("create manual doc: %v", err)
	}

	// 3. User mentions both the previously scanned artifacts AND the manual doc in a prompt!
	rep := ext.ScanUserPrompt(ctx, "pane-user", tk.ID,
		"Please use https://example.com/existing-spec, docs/existing.md, and docs/custom-guide.md as reference.")
	if rep.Created != 0 || rep.Updated != 3 {
		t.Fatalf("expected 0 created and 3 promoted/updated artifacts, got %+v", rep)
	}

	// Verify previously scanned link is now promoted and attached to both task and project (no duplicates).
	linksAfter, _ := st.List(ctx, domain.Query{Kind: "link"})
	if len(linksAfter) != 1 {
		t.Fatalf("expected 1 deduplicated link, got %d", len(linksAfter))
	}
	assertPromotedPromptArtifact(t, linksAfter[0])
	if !hasProjectEdge(t, ctx, ext, linksAfter[0].Ref(), proj.ID) {
		t.Errorf("promoted link missing in_project edge to %s", proj.ID)
	}
	if !hasTaskArtifactEdge(t, ctx, ext, tk.ID, linksAfter[0].Ref()) {
		t.Errorf("promoted link missing has_artifact edge to %s", tk.ID)
	}

	// Verify previously scanned doc is promoted and attached.
	docsAfter, _ := st.List(ctx, domain.Query{Kind: "document"})
	if len(docsAfter) != 2 {
		t.Fatalf("expected exactly 2 documents (existing + manual, no duplicates), got %d: %+v", len(docsAfter), docsAfter)
	}
	// Verify manual custom-ID doc preserved its custom title while being promoted & attached!
	gotManual, err := st.Get(ctx, manualDoc.Ref())
	if err != nil {
		t.Fatalf("get manual doc: %v", err)
	}
	if gotManual.Title() != "Custom Architecture Guide" {
		t.Errorf("manual doc custom title clobbered: got %q", gotManual.Title())
	}
	assertPromotedPromptArtifact(t, gotManual)
	if !hasProjectEdge(t, ctx, ext, gotManual.Ref(), proj.ID) {
		t.Errorf("promoted manual doc missing in_project edge to %s", proj.ID)
	}
	if !hasTaskArtifactEdge(t, ctx, ext, tk.ID, gotManual.Ref()) {
		t.Errorf("promoted manual doc missing has_artifact edge to %s", tk.ID)
	}

	// 4. Re-scanning the exact same user prompt on the same pane/task/project is idempotent.
	repAgain := ext.ScanUserPrompt(ctx, "pane-user", tk.ID,
		"Please use https://example.com/existing-spec, docs/existing.md, and docs/custom-guide.md as reference.")
	if repAgain.Created != 0 || repAgain.Updated != 0 {
		t.Fatalf("expected idempotent rescan of already-promoted prompt artifacts, got %+v", repAgain)
	}
}

func TestAgentResponseScanDoesNotAutoStarOrPin(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-resp", map[string]any{"title": "Resp Project"})
	tk, _ := st.Create(ctx, "task", "task-resp", map[string]any{"title": "Resp Task", "projectId": proj.ID})
	_, _ = st.Create(ctx, "pane", "pane-resp", map[string]any{"title": "Worker", "taskId": tk.ID, "projectId": proj.ID})

	ext := NewExtractor(st)

	// 1. Direct Scan (agent/PTY output)
	if n := ext.Scan(ctx, "pane-resp", tk.ID, "Agent checked https://agent-only.example.com and docs/agent-out.md"); n != 2 {
		t.Fatalf("expected 2 scanned artifacts, got %d", n)
	}

	// 2. Hook event with Response/Summary only (no Prompt)
	res := ext.IngestHook(ctx, HookEvent{
		PaneID:   "pane-resp",
		TaskID:   tk.ID,
		Event:    "turn_complete",
		State:    "done",
		Response: "Opened https://github.com/acme/bright/pull/888 and https://resp-only.example.com/guide",
	})
	if res.Created != 2 {
		t.Fatalf("expected 2 response artifacts, got %+v", res)
	}

	for _, kind := range []string{"link", "document", "pr"} {
		recs, _ := st.List(ctx, domain.Query{Kind: kind})
		if len(recs) == 0 {
			t.Fatalf("missing %s records", kind)
		}
		for _, rec := range recs {
			if rec.BoolProp("starred") {
				t.Errorf("agent-response %s should NOT be starred: %+v", rec.Ref(), rec.Props)
			}
			if rec.BoolProp("pinned") {
				t.Errorf("agent-response %s should NOT be pinned: %+v", rec.Ref(), rec.Props)
			}
			if rec.BoolProp("fromUserPrompt") {
				t.Errorf("agent-response %s should NOT have fromUserPrompt=true: %+v", rec.Ref(), rec.Props)
			}
		}
	}
}

func TestOptOutSettingDisablesAutoStarAndPinWhileStillScanning(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-opt", map[string]any{"title": "Opt-Out Project"})
	tk, _ := st.Create(ctx, "task", "task-opt", map[string]any{"title": "Opt-Out Task"})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)

	_, err := st.Upsert(ctx, "setting", SettingPinPromptArtifacts, map[string]any{
		"title": "Auto-Pin User Prompt Artifacts",
		"value": false,
	})
	if err != nil {
		t.Fatalf("set opt-out setting: %v", err)
	}

	ext := NewExtractor(st)

	// 1. Fresh user prompt scan still captures & wires artifacts, but does NOT star or pin them.
	rep := ext.ScanUserPrompt(ctx, "pane-opt", tk.ID,
		"Check https://optout.example.com/docs and internal/signals/hooks.go and https://github.com/acme/bright/pull/404")
	if rep.Created != 3 {
		t.Fatalf("expected 3 captured artifacts with opt-out disabled, got %+v", rep)
	}
	for _, kind := range []string{"link", "document", "pr"} {
		recs, _ := st.List(ctx, domain.Query{Kind: kind})
		if len(recs) != 1 {
			t.Fatalf("expected 1 %s, got %d", kind, len(recs))
		}
		rec := recs[0]
		if rec.BoolProp("starred") || rec.BoolProp("pinned") {
			t.Errorf("opt-out %s must NOT be starred or pinned: %+v", rec.Ref(), rec.Props)
		}
		if !hasProjectEdge(t, ctx, ext, rec.Ref(), proj.ID) {
			t.Errorf("opt-out %s should still inherit project %s", rec.Ref(), proj.ID)
		}
		if !hasTaskArtifactEdge(t, ctx, ext, tk.ID, rec.Ref()) {
			t.Errorf("opt-out %s should still link has_artifact to %s", rec.Ref(), tk.ID)
		}
	}

	// 2. Re-mentioning an existing unstarred artifact while opted out must NOT star/pin it either.
	ext.Scan(ctx, "pane-opt", tk.ID, "Previously seen https://prior.example.com/item")
	ext.ScanUserPrompt(ctx, "pane-opt", tk.ID, "Re-mentioning https://prior.example.com/item")
	priorRecs, _ := st.List(ctx, domain.Query{Kind: "link", Filters: map[string]string{"url": "https://prior.example.com/item"}})
	if len(priorRecs) != 1 {
		t.Fatalf("expected 1 prior link, got %d", len(priorRecs))
	}
	if priorRecs[0].BoolProp("starred") || priorRecs[0].BoolProp("pinned") {
		t.Errorf("opt-out re-mention must NOT star/pin existing artifact: %+v", priorRecs[0].Props)
	}
}
