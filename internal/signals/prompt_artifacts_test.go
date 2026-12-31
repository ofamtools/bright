package signals

import (
	"context"
	"encoding/json"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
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
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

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

	for _, kind := range []string{"pr", "link", domain.CodeFileKind} {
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
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

	ext := NewExtractor(st)

	// 1. Fresh user prompt scan still captures & wires artifacts, but does NOT star or pin them.
	rep := ext.ScanUserPrompt(ctx, "pane-opt", tk.ID,
		"Check https://optout.example.com/docs and internal/signals/hooks.go and https://github.com/acme/bright/pull/404")
	if rep.Created != 3 {
		t.Fatalf("expected 3 captured artifacts with opt-out disabled, got %+v", rep)
	}
	for _, kind := range []string{"link", "code_file", "pr"} {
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

	// 3. Re-mentioning an already-seen artifact on a NEW task/project while opted out MUST still
	// wire it to the new task & project without starring/pinning, and stay idempotent on repeat.
	proj2, _ := st.Create(ctx, "project", "proj-opt-2", map[string]any{"title": "Opt-Out Project 2"})
	tk2, _ := st.Create(ctx, "task", "task-opt-2", map[string]any{"title": "Opt-Out Task 2"})
	_, _ = st.Relate(ctx, tk2.Ref(), "in_project", proj2.Ref(), nil)

	repNewTask := ext.ScanUserPrompt(ctx, "pane-opt-2", tk2.ID, "Reusing https://prior.example.com/item on task 2")
	if repNewTask.Created != 0 || repNewTask.Updated != 1 {
		t.Fatalf("expected opt-out seen artifact to wire onto new task/project (Updated=1), got %+v", repNewTask)
	}
	gotPrior, _ := st.Get(ctx, priorRecs[0].Ref())
	if gotPrior.BoolProp("starred") || gotPrior.BoolProp("pinned") {
		t.Errorf("opt-out re-wire must NOT star or pin: %+v", gotPrior.Props)
	}
	if !hasTaskArtifactEdge(t, ctx, ext, tk2.ID, gotPrior.Ref()) {
		t.Errorf("opt-out re-wire missing has_artifact edge to %s", tk2.ID)
	}
	if !hasProjectEdge(t, ctx, ext, gotPrior.Ref(), proj2.ID) {
		t.Errorf("opt-out re-wire missing in_project edge to %s", proj2.ID)
	}
	repRepeat := ext.ScanUserPrompt(ctx, "pane-opt-2", tk2.ID, "Reusing https://prior.example.com/item on task 2")
	if repRepeat.Created != 0 || repRepeat.Updated != 0 {
		t.Errorf("expected idempotent opt-out repeat scan, got %+v", repRepeat)
	}
}

func TestProjectIDWrittenOnCapturedArtifactRecords(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-prop", map[string]any{"title": "Prop Project"})
	tk, _ := st.Create(ctx, "task", "task-prop", map[string]any{"title": "Prop Task", "projectId": proj.ID})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)

	ext := NewExtractor(st)
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
	prompt := "Check https://github.com/acme/bright/pull/512, https://docs.example.com/spec, internal/signals/parse.go, listening on http://localhost:4321\n```go\nfunc WireProj() int { return 1 }\n```"
	rep := ext.ScanUserPrompt(ctx, "pane-prop", tk.ID, prompt)
	if rep.Created != 5 {
		t.Fatalf("expected 5 created artifacts (pr, link, doc, snippet, service), got %+v", rep)
	}

	for _, kind := range []string{"code_file", "link", "pr", "snippet", "service"} {
		recs, err := st.List(ctx, domain.Query{Kind: kind})
		if err != nil || len(recs) != 1 {
			t.Fatalf("expected 1 %s record, got len=%d err=%v", kind, len(recs), err)
		}
		if got := recs[0].StringProp("projectId"); got != proj.ID {
			t.Errorf("%s projectId = %q, want %q (props=%+v)", recs[0].Ref(), got, proj.ID, recs[0].Props)
		}
		if !hasProjectEdge(t, ctx, ext, recs[0].Ref(), proj.ID) {
			t.Errorf("%s missing in_project edge to %s", recs[0].Ref(), proj.ID)
		}
	}
}

func TestExtractDocumentsAtMentionsQuotedSpacesAndEmailSafety(t *testing.T) {
	text := `Please inspect @internal/foo.go, @README.md, @/abs/path/img.png, and (@docs/purpose.md:18).
Also read "/Users/me/My Notes/spec.md", '~/My Docs/plan.md', and "./My Folder/design doc.md:10:2".
Quote with prose: "please check docs/inline.md" should extract only docs/inline.md.
Ignore emails user@example.com, jearsh+github@gmail.com, foo@README.md, and alice@Makefile.`

	docs := ExtractDocuments(text)
	byPath := map[string]ExtractedDoc{}
	for _, d := range docs {
		byPath[d.Path] = d
	}

	want := []string{
		"internal/foo.go",
		"README.md",
		"/abs/path/img.png",
		"docs/purpose.md",
		"/Users/me/My Notes/spec.md",
		"~/My Docs/plan.md",
		"./My Folder/design doc.md",
		"docs/inline.md",
	}
	for _, p := range want {
		if _, ok := byPath[p]; !ok {
			t.Errorf("missing expected path %q (got %+v)", p, docs)
		}
	}
	if byPath["docs/purpose.md"].Location != "18" {
		t.Errorf("docs/purpose.md location = %q, want 18", byPath["docs/purpose.md"].Location)
	}
	if byPath["./My Folder/design doc.md"].Location != "10:2" {
		t.Errorf("design doc location = %q, want 10:2", byPath["./My Folder/design doc.md"].Location)
	}

	forbidden := []string{
		"user@example.com",
		"example.com",
		"jearsh+github@gmail.com",
		"gmail.com",
		"foo@README.md",
		"Makefile",
		"Notes/spec.md",
		"Docs/plan.md",
		"Folder/design",
		"please check docs/inline.md",
	}
	for _, bad := range forbidden {
		if _, exists := byPath[bad]; exists {
			t.Errorf("unexpected false positive extracted: %q (all=%+v)", bad, docs)
		}
	}
}

func TestUserPromptNeverCreatesDecisionQuestions(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

	proj, _ := st.Create(ctx, "project", "proj-q", map[string]any{"title": "Q Project"})
	tk, _ := st.Create(ctx, "task", "task-q", map[string]any{"title": "Q Task", "projectId": proj.ID})
	ext := NewExtractor(st)

	rep := ext.ScanUserPrompt(ctx, "pane-q", tk.ID,
		"Which approach should I use for docs/foo.md? Should I refactor internal/signals/parse.go?")
	if rep.Created != 2 {
		t.Fatalf("expected only the 2 documents captured, got %+v", rep)
	}
	qs, err := st.List(ctx, domain.Query{Kind: "question"})
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 0 {
		t.Fatalf("user prompt must NOT create decision questions, got %+v", qs)
	}
}

func TestAfterAgentAndStopHookEchoDoNotReStarOrRePin(t *testing.T) {
	wait := typedTurnWait
	typedTurnWait = 0
	t.Cleanup(func() { typedTurnWait = wait })

	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-hook-step", map[string]any{"title": "Step Project"})
	tk, _ := st.Create(ctx, "task", "task-hook-step", map[string]any{"title": "Step Task", "projectId": proj.ID})
	_, _ = st.Create(ctx, "pane", "pane-gem", map[string]any{
		"title":   "Gemini",
		"harness": "gemini",
		"taskId":  tk.ID,
	})

	ext := NewExtractor(st)

	// 1. BeforeAgent captures, stars, and pins docs/spec.md.
	beforePayload := json.RawMessage(`{
		"harness": "gemini",
		"pane_id": "pane-gem",
		"session_id": "sess-gem",
		"hook_event_name": "BeforeAgent",
		"prompt": "Review docs/spec.md carefully"
	}`)
	evBefore, err := ParseHookPayload(beforePayload)
	if err != nil {
		t.Fatalf("parse BeforeAgent: %v", err)
	}
	ext.IngestHook(ctx, evBefore)

	docs, _ := st.List(ctx, domain.Query{Kind: "document", Filters: map[string]string{"path": "docs/spec.md"}})
	if len(docs) != 1 || !docs[0].BoolProp("starred") || !docs[0].BoolProp("pinned") {
		t.Fatalf("expected starred+pinned doc after BeforeAgent, got %+v", docs)
	}

	// 2. User manually unstars and unpins docs/spec.md mid-turn.
	_, err = st.Patch(ctx, docs[0].Ref(), map[string]any{"starred": false, "pinned": false})
	if err != nil {
		t.Fatalf("unstar/unpin doc: %v", err)
	}

	// 3. Gemini AfterAgent echoes `prompt` — MUST NOT re-star or re-pin!
	afterPayload := json.RawMessage(`{
		"harness": "gemini",
		"pane_id": "pane-gem",
		"session_id": "sess-gem",
		"hook_event_name": "AfterAgent",
		"prompt": "Review docs/spec.md carefully",
		"prompt_response": "Finished reviewing docs/spec.md."
	}`)
	evAfter, err := ParseHookPayload(afterPayload)
	if err != nil {
		t.Fatalf("parse AfterAgent: %v", err)
	}
	ext.IngestHook(ctx, evAfter)

	afterDoc, err := st.Get(ctx, docs[0].Ref())
	if err != nil {
		t.Fatal(err)
	}
	if afterDoc.BoolProp("starred") || afterDoc.BoolProp("pinned") {
		t.Fatalf("AfterAgent echo of prompt re-starred/re-pinned doc: %+v", afterDoc.Props)
	}
}

func TestProjectResolutionByCwdAndLaneID(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	// Projects with overlapping prefix dirs + a separate fallback active project.
	projParent, _ := st.Create(ctx, "project", "proj-parent", map[string]any{
		"title": "Workspace Root",
		"cwd":   "/tmp/ws",
	})
	projChild, _ := st.Create(ctx, "project", "proj-child", map[string]any{
		"title": "Mabuchii Repo",
		"dirs":  []string{"/tmp/ws/bright"},
	})
	projDirRec, _ := st.Create(ctx, "project", "proj-dirrec", map[string]any{
		"title": "Dir Record Project",
	})
	dirRec, _ := st.Create(ctx, "dir", "dir-linked", map[string]any{
		"title": "Linked Dir",
		"path":  "/tmp/other/linked-repo",
	})
	_, _ = st.Relate(ctx, dirRec.Ref(), "in_project", projDirRec.Ref(), nil)

	projActive, _ := st.Create(ctx, "project", "proj-active", map[string]any{
		"title": "Active Fallback",
	})
	_, _ = st.Upsert(ctx, "setting", "project.active", map[string]any{"value": projActive.ID})

	ext := NewExtractor(st)
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

	// 1. Longest prefix wins: /tmp/ws/bright/internal matches proj-child, NOT proj-parent or proj-active.
	_, _ = st.Create(ctx, "pane", "pane-sub", map[string]any{
		"title": "Subdir Pane",
		"cwd":   "/tmp/ws/bright/internal/signals",
	})
	ext.ScanUserPrompt(ctx, "pane-sub", "", "Inspect internal/signals/prompt_artifacts.go")
	doc1, _ := st.List(ctx, domain.Query{Kind: domain.CodeFileKind, Filters: map[string]string{"path": "internal/signals/prompt_artifacts.go"}})
	if len(doc1) != 1 || doc1[0].StringProp("projectId") != projChild.ID {
		t.Fatalf("expected longest prefix match %s, got %+v", projChild.ID, doc1)
	}
	if hasProjectEdge(t, ctx, ext, doc1[0].Ref(), projParent.ID) || hasProjectEdge(t, ctx, ext, doc1[0].Ref(), projActive.ID) {
		t.Errorf("expected only longest prefix match %s, not parent/active", projChild.ID)
	}

	// 2. Path-boundary safety: /tmp/ws/bright-other MUST NOT match /tmp/ws/bright (matches /tmp/ws instead).
	_, _ = st.Create(ctx, "pane", "pane-sibling", map[string]any{
		"title": "Sibling Dir Pane",
		"cwd":   "/tmp/ws/bright-other",
	})
	ext.ScanUserPrompt(ctx, "pane-sibling", "", "Check https://boundary.example.com/test")
	lnk1, _ := st.List(ctx, domain.Query{Kind: "link", Filters: map[string]string{"url": "https://boundary.example.com/test"}})
	if len(lnk1) != 1 || lnk1[0].StringProp("projectId") != projParent.ID {
		t.Fatalf("boundary check failed: want %s, got %+v", projParent.ID, lnk1)
	}
	if hasProjectEdge(t, ctx, ext, lnk1[0].Ref(), projChild.ID) {
		t.Errorf("/tmp/ws/bright-other falsely matched /tmp/ws/bright")
	}

	// 3. Linked `dir` record on project matches task.cwd when pane has no cwd.
	tkDir, _ := st.Create(ctx, "task", "task-dir", map[string]any{
		"title": "Task In Linked Dir",
		"cwd":   "/tmp/other/linked-repo/sub",
	})
	ext.ScanUserPrompt(ctx, "", tkDir.ID, "See https://linked-dir.example.com/guide")
	lnk2, _ := st.List(ctx, domain.Query{Kind: "link", Filters: map[string]string{"url": "https://linked-dir.example.com/guide"}})
	if len(lnk2) != 1 || lnk2[0].StringProp("projectId") != projDirRec.ID {
		t.Fatalf("linked dir match failed: want %s, got %+v", projDirRec.ID, lnk2)
	}

	// 4. pane.laneId -> lane.taskId and lane.projectId resolves both task and project.
	projLane, _ := st.Create(ctx, "project", "proj-lane", map[string]any{"title": "Lane Project"})
	tkLane, _ := st.Create(ctx, "task", "task-lane", map[string]any{"title": "Lane Task"})
	_, _ = st.Relate(ctx, tkLane.Ref(), "in_project", projLane.Ref(), nil)
	laneRec, _ := st.Create(ctx, "lane", "lane-1", map[string]any{
		"title":  "Backend Lane",
		"taskId": tkLane.ID,
	})
	_, _ = st.Create(ctx, "pane", "pane-lane", map[string]any{
		"title":  "Worker On Lane",
		"laneId": laneRec.ID,
	})
	ext.ScanUserPrompt(ctx, "pane-lane", "", "Review https://github.com/acme/bright/pull/909")
	prRecs, _ := st.List(ctx, domain.Query{Kind: "pr"})
	if len(prRecs) != 1 {
		t.Fatalf("expected 1 PR from lane pane, got %+v", prRecs)
	}
	if prRecs[0].StringProp("taskId") != tkLane.ID {
		t.Errorf("lane pane PR taskId = %q, want %q", prRecs[0].StringProp("taskId"), tkLane.ID)
	}
	if prRecs[0].StringProp("projectId") != projLane.ID {
		t.Errorf("lane pane PR projectId = %q, want %q", prRecs[0].StringProp("projectId"), projLane.ID)
	}
	if !hasTaskArtifactEdge(t, ctx, ext, tkLane.ID, prRecs[0].Ref()) {
		t.Errorf("lane pane PR missing has_artifact edge to %s", tkLane.ID)
	}
	if !hasProjectEdge(t, ctx, ext, prRecs[0].Ref(), projLane.ID) {
		t.Errorf("lane pane PR missing in_project edge to %s", projLane.ID)
	}
}

// Text that stays on the screen is captured once. A prompt that names it again says so, and
// without the setting for stars it only links it.
func TestKnownCapturesAreSkippedUnlessAPromptNamesThem(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)
	const text = "See https://example.com/a-rather-long-address/that-is-seen-again-and-again/in-the-scrollback"
	if n := ext.Scan(ctx, "pane-1", "", text); n != 1 {
		t.Fatalf("captured %d, want 1", n)
	}
	_, _ = st.Create(ctx, "task", "task-1", map[string]any{"title": "Task"})
	if rep := ext.ScanDetailed(ctx, "pane-1", "task-1", text); rep.Created+rep.Updated != 0 {
		t.Fatalf("a second look at the screen changes nothing: %+v", rep)
	}
	links, _ := st.List(ctx, domain.Query{Kind: "link"})
	if len(links) != 1 || hasTaskArtifactEdge(t, ctx, ext, "task-1", links[0].Ref()) {
		t.Fatalf("a second look links nothing: %+v", links)
	}

	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "signals.pin_prompt_artifacts"}, "value", false)
	rep := ext.ScanUserPrompt(ctx, "pane-1", "task-1", text)
	if len(rep.Items) != 1 || rep.Items[0].Source != "user_prompt" {
		t.Fatalf("a prompt links it: %+v", rep)
	}
}
