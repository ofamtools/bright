package signals

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return st
}

func TestExtractorCapturesPRLinkDocSnippetAndQuestion(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	_, _ = st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}, map[string]any{"value": true})

	ext := NewExtractor(st)
	sample := `
Opened PR https://github.com/acme/bright/pull/99 and checked https://go.dev/doc/effective_go
Wrote design doc to docs/design-principles-and-architecture.md
` + "```go\nfunc Hello() string { return \"hi\" }\n```" + `
Should I run the full migration now? [y/n]
`
	n := ext.Scan(ctx, "pane-1", "task-01", sample)
	if n != 5 {
		t.Fatalf("expected 5 captured signals (pr, link, doc, snippet, question), got %d", n)
	}
	// Idempotent on rescan
	if n2 := ext.Scan(ctx, "pane-1", "task-01", sample); n2 != 0 {
		t.Fatalf("expected 0 duplicate captures on rescan, got %d", n2)
	}

	for _, kind := range []string{"pr", "link", "document", "snippet", "question"} {
		recs, err := st.List(ctx, domain.Query{Kind: kind})
		if err != nil || len(recs) == 0 {
			t.Fatalf("expected captured %s record, got len=%d err=%v", kind, len(recs), err)
		}
		if recs[0].StringProp("taskId") != "task-01" || recs[0].StringProp("paneId") != "pane-1" {
			t.Fatalf("%s missing task/pane link: %+v", kind, recs[0].Props)
		}
	}
}

func TestExtractorInheritsProjectFromPaneAndTask(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-sig", map[string]any{"title": "Signal Project"})
	tk, _ := st.Create(ctx, "task", "task-sig", map[string]any{"title": "Signal Task", "projectId": proj.ID})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", proj.Ref(), nil)

	ext := NewExtractor(st)
	if n := ext.Scan(ctx, "pane-sig", tk.ID, "See https://example.com/spec and docs/spec.md"); n != 2 {
		t.Fatalf("expected 2 captured signals, got %d", n)
	}
	for _, kind := range []string{"link", "document"} {
		recs, _ := st.List(ctx, domain.Query{Kind: kind})
		if len(recs) == 0 {
			t.Fatalf("missing %s", kind)
		}
		rels, _ := st.Related(ctx, recs[0].Ref(), "in_project")
		if len(rels) != 1 || rels[0].To != proj.Ref() {
			t.Fatalf("expected %s to inherit project %s, got rels=%+v", recs[0].Ref(), proj.ID, rels)
		}
	}
}

func TestCoalescingRapidURLTypingAndBackspace(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	ext := NewExtractor(st)
	ext.SetNowFunc(func() time.Time { return now })

	// User types a URL incrementally across 400ms terminal polls, makes a typo, backspaces, and finishes.
	steps := []string{
		"open https://docs.ex",
		"open https://docs.example.com/apx",
		"open https://docs.example.com/api",
		"open https://docs.example.com/api/v2?tab=auth#tokens",
	}
	var firstID string
	for i, step := range steps {
		now = now.Add(400 * time.Millisecond)
		rep := ext.ScanDetailed(ctx, "pane-type", "task-type", step)
		if i == 0 {
			if rep.Created != 1 || rep.Updated != 0 || len(rep.Items) != 1 {
				t.Fatalf("step 0: want 1 created, got %+v", rep)
			}
			firstID = rep.Items[0].ID
		} else {
			if rep.Created != 0 || rep.Updated != 1 || len(rep.Items) != 1 {
				t.Fatalf("step %d (%q): want 0 created / 1 updated, got %+v", i, step, rep)
			}
			if !rep.Items[0].Coalesced || rep.Items[0].UpdateID != firstID || rep.Items[0].ID != firstID {
				t.Fatalf("step %d: expected coalesce onto %s, got %+v", i, firstID, rep.Items[0])
			}
		}
	}

	links, err := st.List(ctx, domain.Query{Kind: "link"})
	if err != nil || len(links) != 1 {
		t.Fatalf("expected exactly 1 coalesced link record, got %d (err=%v)", len(links), err)
	}
	wantURL := "https://docs.example.com/api/v2?tab=auth#tokens"
	if links[0].ID != firstID || links[0].StringProp("url") != wantURL {
		t.Fatalf("got id=%s url=%q, want id=%s url=%q", links[0].ID, links[0].StringProp("url"), firstID, wantURL)
	}
}

func TestCoalescingRapidFilePathPRAndQuestionTyping(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	_, _ = st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}, map[string]any{"value": true})

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	ext := NewExtractor(st)
	ext.SetNowFunc(func() time.Time { return now })

	// 1. Typing a file path incrementally: ~/proj/ex -> ~/proj/extractor.g -> ~/proj/extractor.go -> ~/proj/extractor.go:42
	ext.Scan(ctx, "pane-1", "task-1", "edit ~/proj/internal/ex")
	now = now.Add(500 * time.Millisecond)
	ext.Scan(ctx, "pane-1", "task-1", "edit ~/proj/internal/extractor.go")
	now = now.Add(500 * time.Millisecond)
	ext.Scan(ctx, "pane-1", "task-1", "edit ~/proj/internal/extractor.go:42:8")

	codeFiles, _ := st.List(ctx, domain.Query{Kind: domain.CodeFileKind})
	if len(codeFiles) != 1 {
		t.Fatalf("expected 1 coalesced code_file, got %d: %+v", len(codeFiles), codeFiles)
	}
	if codeFiles[0].StringProp("path") != "~/proj/internal/extractor.go" {
		t.Fatalf("code_file path = %q, want ~/proj/internal/extractor.go", codeFiles[0].StringProp("path"))
	}
	if leftoverDocs, _ := st.List(ctx, domain.Query{Kind: "document"}); len(leftoverDocs) != 0 {
		t.Fatalf("expected 0 leftover partial documents after code_file promotion, got %+v", leftoverDocs)
	}

	// 2. Typing a PR number incrementally: pull/1 -> pull/12 -> pull/123
	ext.Scan(ctx, "pane-1", "task-1", "https://github.com/acme/bright/pull/1")
	now = now.Add(300 * time.Millisecond)
	ext.Scan(ctx, "pane-1", "task-1", "https://github.com/acme/bright/pull/12")
	now = now.Add(300 * time.Millisecond)
	ext.Scan(ctx, "pane-1", "task-1", "https://github.com/acme/bright/pull/123")

	prs, _ := st.List(ctx, domain.Query{Kind: "pr"})
	if len(prs) != 1 || prs[0].ID != "pr-123" || prs[0].IntProp("number") != 123 {
		t.Fatalf("expected single coalesced pr-123, got %+v", prs)
	}

	// 3. Streaming an agent question line
	ext.Scan(ctx, "pane-1", "task-1", "Should I run the full")
	now = now.Add(300 * time.Millisecond)
	ext.Scan(ctx, "pane-1", "task-1", "Should I run the full test suite now?")

	qs, _ := st.List(ctx, domain.Query{Kind: "question"})
	if len(qs) != 1 || qs[0].Title() != "Should I run the full test suite now?" {
		t.Fatalf("expected 1 coalesced question, got %+v", qs)
	}
}

func TestCoalescingGuardsDistinctItemsPanesWindowAndOptOut(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	ext := NewExtractor(st)
	ext.SetNowFunc(func() time.Time { return now })

	// 1. Two URLs where the first stays present in the buffer MUST NOT coalesce!
	ext.Scan(ctx, "pane-a", "task-1", "See https://example.com/docs")
	now = now.Add(500 * time.Millisecond)
	ext.Scan(ctx, "pane-a", "task-1", "See https://example.com/docs\nAlso https://example.com/docs/advanced")
	links, _ := st.List(ctx, domain.Query{Kind: "link"})
	if len(links) != 2 {
		t.Fatalf("expected 2 distinct links when first remains in buffer, got %d", len(links))
	}

	// 2. Sibling files in the same directory MUST NOT falsely coalesce!
	ext.Scan(ctx, "pane-a", "task-1", "Updated docs/alpha.md")
	now = now.Add(500 * time.Millisecond)
	ext.Scan(ctx, "pane-a", "task-1", "Updated docs/beta.md")
	docs, _ := st.List(ctx, domain.Query{Kind: "document"})
	if len(docs) != 2 {
		t.Fatalf("expected 2 distinct sibling docs, got %d", len(docs))
	}

	// 3. Different panes typing similar prefixes MUST NOT coalesce across panes!
	ext.Scan(ctx, "pane-x", "task-1", "https://api.service.dev/v1")
	now = now.Add(200 * time.Millisecond)
	ext.Scan(ctx, "pane-y", "task-1", "https://api.service.dev/v1/users")
	links, _ = st.List(ctx, domain.Query{Kind: "link"})
	if len(links) != 4 {
		t.Fatalf("expected cross-pane URLs to stay separate (total 4), got %d", len(links))
	}

	// 4. After coalescing window expires (> 15s), prefix creates a new record.
	ext.Scan(ctx, "pane-win", "task-1", "https://window.example.com/a")
	now = now.Add(20 * time.Second)
	rep := ext.ScanDetailed(ctx, "pane-win", "task-1", "https://window.example.com/abc")
	if rep.Created != 1 || rep.Updated != 0 {
		t.Fatalf("expected new record after window expiry, got %+v", rep)
	}

	// 5. Opt-out setting `signals.coalesce_continuations = false` disables coalescing.
	_, err := st.Upsert(ctx, "setting", SettingCoalesceContinuations, map[string]any{
		"title": "Coalesce Rapid Signal Continuations",
		"value": false,
	})
	if err != nil {
		t.Fatalf("set opt-out setting: %v", err)
	}
	ext.Scan(ctx, "pane-off", "task-1", "https://optout.example.com/one")
	now = now.Add(200 * time.Millisecond)
	repOff := ext.ScanDetailed(ctx, "pane-off", "task-1", "https://optout.example.com/one/two")
	if repOff.Created != 1 || repOff.Updated != 0 {
		t.Fatalf("expected opt-out setting to disable coalescing, got %+v", repOff)
	}
}

func TestExpandedURLPathAndFilenameExtractionAndFalsePositiveGuards(t *testing.T) {
	sample := strings.Join([]string{
		"Check [API Guide](https://example.com/docs/search?q=go+signals&page=2#results) and https://en.wikipedia.org/wiki/Go_(programming_language).",
		"Local preview at http://localhost:8080/api/v1?debug=1 and also localhost:5173/dashboard.",
		"Open file:///Users/alice/My%20Spec.md#L10-L25 and /Users/alice/proj/app/main.go:42:8.",
		"Also check ~/notes/todo.yaml, internal/signals/extractor.go:108, ./scripts/run.sh, ../README.md.",
		"Bare files touched: seed.go, package.json, Makefile, Dockerfile, Button.tsx, train.py, deploy.yaml.",
		"Ignore noise: version v0.3.54, release 1.2.3, go1.22.5, domain foo.com, api.example.org, go.dev, email dev@company.com, ip 127.0.0.1, float 3.14, call foo.go(), fmt.Println(x).",
		"❯ How does continuation coalescing work?",
		"Should I deploy the updated binary?",
	}, "\n")

	// URLs
	links := ExtractLinks(sample)
	linkByURL := map[string]ExtractedLink{}
	for _, l := range links {
		linkByURL[l.URL] = l
	}
	wantLinks := map[string]string{
		"https://example.com/docs/search?q=go+signals&page=2#results": "API Guide",
		"https://en.wikipedia.org/wiki/Go_(programming_language)":     "https://en.wikipedia.org/wiki/Go_(programming_language)",
		"http://localhost:8080/api/v1?debug=1":                        "http://localhost:8080/api/v1?debug=1",
		"http://localhost:5173/dashboard":                             "http://localhost:5173/dashboard",
	}
	for u, wantTitle := range wantLinks {
		got, ok := linkByURL[u]
		if !ok {
			t.Errorf("missing extracted link %q (got %+v)", u, links)
			continue
		}
		if got.Title != wantTitle {
			t.Errorf("link %q title = %q, want %q", u, got.Title, wantTitle)
		}
	}

	// Documents / Paths / Bare Filenames
	docs := ExtractDocuments(sample)
	docByPath := map[string]ExtractedDoc{}
	for _, d := range docs {
		docByPath[d.Path] = d
	}
	wantPaths := []string{
		"/Users/alice/My Spec.md",
		"/Users/alice/proj/app/main.go",
		"~/notes/todo.yaml",
		"internal/signals/extractor.go",
		"./scripts/run.sh",
		"../README.md",
		"seed.go",
		"package.json",
		"Makefile",
		"Dockerfile",
		"Button.tsx",
		"train.py",
		"deploy.yaml",
	}
	for _, wp := range wantPaths {
		if _, ok := docByPath[wp]; !ok {
			t.Errorf("missing extracted document path %q (got %+v)", wp, docs)
		}
	}
	if docByPath["/Users/alice/proj/app/main.go"].Location != "42:8" {
		t.Errorf("main.go location = %q, want 42:8", docByPath["/Users/alice/proj/app/main.go"].Location)
	}
	if docByPath["/Users/alice/My Spec.md"].Location != "L10-L25" {
		t.Errorf("My Spec.md location = %q, want L10-L25", docByPath["/Users/alice/My Spec.md"].Location)
	}
	if docByPath["internal/signals/extractor.go"].Location != "108" {
		t.Errorf("extractor.go location = %q, want 108", docByPath["internal/signals/extractor.go"].Location)
	}

	// False positives MUST NOT appear as documents!
	forbidden := []string{
		"v0.3.54", "1.2.3", "go1.22.5", "foo.com", "api.example.org", "go.dev",
		"dev@company.com", "company.com", "127.0.0.1", "3.14", "foo.go", "fmt.Println",
		"docs/search", "wiki/Go_(programming_language)",
	}
	for _, bad := range forbidden {
		if _, exists := docByPath[bad]; exists {
			t.Errorf("false positive document extracted: %q", bad)
		}
	}

	// Questions classification: owner-asked vs agent-asked
	qs := ExtractQuestions(sample)
	dirByQ := map[string]string{}
	for _, q := range qs {
		dirByQ[q.Text] = q.Direction
	}
	if dirByQ["How does continuation coalescing work?"] != "from_user" {
		t.Errorf("expected owner question classified as from_user, got %+v", qs)
	}
	if dirByQ["Should I deploy the updated binary?"] != "from_agent" {
		t.Errorf("expected agent question classified as from_agent, got %+v", qs)
	}
}

func TestCleanTerminalCaptureStripsANSIAndChrome(t *testing.T) {
	raw := "\x1b[32mImplemented smart extraction in internal/signals/parse.go\x1b[0m\n" +
		"Downloading 10%\rDownloading 50%\rAll 14 unit tests passed.\n" +
		"\n" +
		"⠋ Thinking...\n" +
		"──────────────────────────────────────────────\n" +
		"❯ \n" +
		"──────────────────────────────────────────────\n" +
		"  ? for shortcuts · shift+tab to cycle · 74% context left\n" +
		"alice@macbook:~/proj/bright %\n"

	got := CleanTerminalCapture(raw, 12)
	want := "Implemented smart extraction in internal/signals/parse.go\nAll 14 unit tests passed."
	if got != want {
		t.Fatalf("CleanTerminalCapture:\ngot:  %q\nwant: %q", got, want)
	}

	// Pure chrome snapshot must return empty string so it never overwrites good responses.
	chromeOnly := "────────────\n❯ \n  ? for shortcuts\n⠋ Working...\n"
	if got := CleanTerminalCapture(chromeOnly, 12); got != "" {
		t.Fatalf("expected empty string for chrome-only capture, got %q", got)
	}
}

func TestHookPayloadParsingAndIngestion(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	proj, _ := st.Create(ctx, "project", "proj-h", map[string]any{"title": "Hook Project"})
	tk, _ := st.Create(ctx, "task", "task-h", map[string]any{"title": "Hook Task", "projectId": proj.ID})
	_, _ = st.Create(ctx, "pane", "pane-h", map[string]any{"title": "Claude Worker", "taskId": tk.ID, "projectId": proj.ID})
	_, _ = st.Create(ctx, "turn", "turn-h1", map[string]any{"paneId": "pane-h", "taskId": tk.ID, "status": "working"})

	ext := NewExtractor(st)

	// 1. Native rich structured hook payload
	nativeJSON := []byte(`{
		"paneId": "pane-h",
		"event": "turn_complete",
		"state": "done",
		"summary": "Implemented hook capture and updated internal/signals/hooks.go.",
		"touchedFiles": ["internal/signals/hooks.go", "internal/daemon/server.go:612"],
		"prs": [{"url": "https://github.com/acme/bright/pull/314", "branch": "feat/hooks", "checks": "passing"}],
		"links": [{"title": "Hooks Spec", "url": "https://docs.bright.dev/hooks?v=2"}],
		"questions": [{"title": "Should we enable hook mode by default?", "choices": ["Yes", "Opt-in"], "recommended": "Yes"}],
		"commandResults": [{"title": "Unit tests", "command": "go test -race ./internal/signals/...", "exitCode": 0, "output": "ok bright/internal/signals"}],
		"services": [{"url": "http://localhost:4100", "port": 4100, "pid": 9912}]
	}`)
	ev, err := ParseHookPayload(nativeJSON)
	if err != nil {
		t.Fatalf("ParseHookPayload native: %v", err)
	}
	res := ext.IngestHook(ctx, ev)
	if res.TurnID != "turn-h1" || res.TaskID != "task-h" || res.Created < 6 {
		t.Fatalf("unexpected ingest result: %+v", res)
	}

	// Verify turn got structured hook response & captureSource=hook
	tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "turn-h1"})
	if err != nil {
		t.Fatalf("get turn: %v", err)
	}
	if tr.StringProp("captureSource") != "hook" || tr.StringProp("status") != "done" {
		t.Fatalf("turn not updated by hook: %+v", tr.Props)
	}
	if !strings.Contains(tr.StringProp("response"), "Implemented hook capture") {
		t.Fatalf("turn response = %q", tr.StringProp("response"))
	}
	if !ext.HasRecentHook("pane-h", 5*time.Second) {
		t.Fatalf("expected HasRecentHook true")
	}

	// Verify pane preserved user title while receiving summary and captureSource=hook
	pn, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-h"})
	if pn.Title() != "Claude Worker" || pn.StringProp("captureSource") != "hook" {
		t.Fatalf("pane props unexpected: %+v", pn.Props)
	}

	// 2. Claude Code PostToolUse (Edit + Bash + AskUserQuestion) and Stop payloads
	claudeEdit := []byte(`{
		"pane_id": "pane-h",
		"hook_event_name": "PostToolUse",
		"tool_name": "Edit",
		"tool_input": {"file_path": "/Users/dev/bright/internal/signals/parse.go"}
	}`)
	evEdit, err := ParseHookPayload(claudeEdit)
	if err != nil || evEdit.State != "running" || len(evEdit.TouchedFiles) != 1 || evEdit.TouchedFiles[0] != "/Users/dev/bright/internal/signals/parse.go" {
		t.Fatalf("claude Edit parse failed: ev=%+v err=%v", evEdit, err)
	}
	ext.IngestHook(ctx, evEdit)

	claudeAsk := []byte(`{
		"pane_id": "pane-h",
		"hook_event_name": "PostToolUse",
		"tool_name": "AskUserQuestion",
		"tool_input": {
			"questions": [{"question": "Merge now or wait for CI?", "options": [{"label": "Wait for CI"}, {"label": "Merge now"}]}]
		}
	}`)
	evAsk, err := ParseHookPayload(claudeAsk)
	if err != nil || len(evAsk.Questions) != 1 || len(evAsk.Questions[0].Choices) != 2 {
		t.Fatalf("claude AskUserQuestion parse failed: ev=%+v err=%v", evAsk, err)
	}

	// 3. Codex agent-turn-complete payload
	codexJSON := []byte(`{
		"pane": "pane-h",
		"type": "agent-turn-complete",
		"last-assistant-message": "Completed review of internal/daemon/server.go.",
		"input-messages": ["Review server.go"]
	}`)
	evCodex, err := ParseHookPayload(codexJSON)
	if err != nil || evCodex.State != "done" || evCodex.Prompt != "Review server.go" {
		t.Fatalf("codex parse failed: ev=%+v err=%v", evCodex, err)
	}

	// Verify subsequent PTY Scan of the same hook summary does not create duplicate PR/link/doc records!
	prCountBefore, _ := st.List(ctx, domain.Query{Kind: "pr"})
	linkCountBefore, _ := st.List(ctx, domain.Query{Kind: "link"})
	if n := ext.Scan(ctx, "pane-h", "task-h", "See https://github.com/acme/bright/pull/314 and https://docs.bright.dev/hooks?v=2"); n != 0 {
		t.Fatalf("expected 0 duplicates when PTY rescans hook-captured items, got %d", n)
	}
	prCountAfter, _ := st.List(ctx, domain.Query{Kind: "pr"})
	linkCountAfter, _ := st.List(ctx, domain.Query{Kind: "link"})
	if len(prCountBefore) != len(prCountAfter) || len(linkCountBefore) != len(linkCountAfter) {
		t.Fatalf("duplicate records created after hook ingest")
	}
}

func TestExtractorConcurrentRaceSafety(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			pane := fmt.Sprintf("pane-race-%d", id)
			for i := 0; i < 8; i++ {
				ext.Scan(ctx, pane, "task-race", fmt.Sprintf("Opening https://race.example.com/%d/step/%d and internal/pkg/file_%d.go", id, i, id))
				ext.IngestHook(ctx, HookEvent{
					PaneID:       pane,
					TaskID:       "task-race",
					State:        "running",
					Summary:      fmt.Sprintf("Step %d complete", i),
					TouchedFiles: []string{fmt.Sprintf("internal/pkg/file_%d.go", id)},
				})
				_ = ext.HasRecentHook(pane, time.Second)
			}
		}(g)
	}
	wg.Wait()
}

func TestIngestHookDocumentArtifactCodeFileDoesNotCreateDuplicateDocument(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)

	const path = "internal/domain/schema.go"
	legacyID := shortID("doc", path)
	if _, err := st.Create(ctx, domain.CodeFileKind, legacyID, map[string]any{
		"title":    "schema.go",
		"path":     path,
		"format":   "go",
		"language": "go",
	}); err != nil {
		t.Fatal(err)
	}

	ext.IngestHook(ctx, HookEvent{
		PaneID: "pane-cf",
		TaskID: "task-cf",
		State:  "running",
		Artifacts: []HookArtifact{
			{Kind: "document", Title: "schema.go", Path: path, Format: "go"},
		},
	})

	docs, err := st.List(ctx, domain.Query{Kind: "document", IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("expected 0 document records for code file hook artifact, got %+v", docs)
	}

	codeFiles, err := st.List(ctx, domain.Query{Kind: domain.CodeFileKind, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(codeFiles) != 1 || codeFiles[0].ID != legacyID {
		t.Fatalf("expected single reused code_file:%s, got %+v", legacyID, codeFiles)
	}
}
