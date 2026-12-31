package dispatch_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mdweb "github.com/ofamtools/o-mdweb"

	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
)

func newHygieneDisp(t *testing.T) (*store.Store, *dispatch.Dispatcher) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st, dispatch.New(st, catalog.NewDefault(), nil, nil)
}

func TestRewriteMarkdownLinksOnDispatchWriteAndOptOut(t *testing.T) {
	ctx := context.Background()
	st, disp := newHygieneDisp(t)
	const base = "http://127.0.0.1:7420"
	disp.SetWebInfo(func() (string, string) { return base, "tok" })

	dir := t.TempDir()
	docFile := filepath.Join(dir, "spec.md")
	goFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(docFile, []byte("# Spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	wantDocURL := base + mdweb.PathURL("/md", docFile, false)
	wantGoURL := base + mdweb.PathURL("/md", goFile, false)

	// 1. page.create rewrites file:// and backticked paths, skipping fenced blocks.
	pgRes, err := disp.Execute(ctx, "page.create", map[string]any{
		"title": "Link Rewrite Page",
		"body":  "Spec: [spec](file://" + docFile + ") and `" + goFile + "`\n```\n`" + goFile + "`\n```",
	})
	if err != nil {
		t.Fatalf("page.create: %v", err)
	}
	pg := pgRes.Done.(domain.Record)
	gotBody := pg.StringProp("body")
	if !strings.Contains(gotBody, "[spec]("+wantDocURL+")") || !strings.Contains(gotBody, "[main.go]("+wantGoURL+")") {
		t.Fatalf("page.create body not rewritten: %q", gotBody)
	}
	if !strings.Contains(gotBody, "```\n`"+goFile+"`\n```") {
		t.Fatalf("fenced code block was altered: %q", gotBody)
	}

	// 2. page.update rewrites body links.
	updRes, err := disp.Execute(ctx, "page.update", map[string]any{
		"id":   pg.ID,
		"body": "Updated [code](" + goFile + ")",
	})
	if err != nil {
		t.Fatalf("page.update: %v", err)
	}
	if got := updRes.Done.(domain.Record).StringProp("body"); got != "Updated [code]("+wantGoURL+")" {
		t.Fatalf("page.update body = %q", got)
	}

	// 3. question.ask rewrites details and answer.
	qRes, err := disp.Execute(ctx, "question.ask", map[string]any{
		"title":   "Where is spec?",
		"details": "See [spec](file://" + docFile + ")",
		"answer":  "Look at `" + goFile + "`",
	})
	if err != nil {
		t.Fatalf("question.ask: %v", err)
	}
	q := qRes.Done.(domain.Record)
	if q.StringProp("details") != "See [spec]("+wantDocURL+")" || q.StringProp("answer") != "Look at [main.go]("+wantGoURL+")" {
		t.Fatalf("question.ask props = %+v", q.Props)
	}

	// 4. comment.add rewrites body.
	tk, err := st.Create(ctx, "task", "task-c1", map[string]any{"title": "Comment Target"})
	if err != nil {
		t.Fatal(err)
	}
	cRes, err := disp.Execute(ctx, "comment.add", map[string]any{
		"taskId": tk.ID,
		"body":   "Check `" + docFile + "`",
	})
	if err != nil {
		t.Fatalf("comment.add: %v", err)
	}
	if got := cRes.Done.(domain.Record).StringProp("body"); got != "Check [spec.md]("+wantDocURL+")" {
		t.Fatalf("comment.add body = %q", got)
	}

	// 5. record.create and record.set rewrite Markdown props.
	recRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind":  "document",
		"title": "Notes Doc",
		"props": map[string]any{"body": "See [main](" + goFile + ")"},
	})
	if err != nil {
		t.Fatalf("record.create: %v", err)
	}
	docRec := recRes.Done.(domain.Record)
	if got := docRec.StringProp("body"); got != "See [main]("+wantGoURL+")" {
		t.Fatalf("record.create body = %q", got)
	}
	setRes, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "document", "id": docRec.ID, "key": "notes", "value": "Note `" + docFile + "`",
	})
	if err != nil {
		t.Fatalf("record.set: %v", err)
	}
	if got := setRes.Done.(domain.Record).StringProp("notes"); got != "Note [spec.md]("+wantDocURL+")" {
		t.Fatalf("record.set notes = %q", got)
	}

	// 6. Opt-out setting web.auto_rewrite_markdown_links=false disables rewriting.
	if _, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "setting", "id": "web.auto_rewrite_markdown_links", "key": "value", "value": false,
	}); err != nil {
		t.Fatalf("disable rewrite setting: %v", err)
	}
	raw := "Raw [spec](file://" + docFile + ") and `" + goFile + "`"
	optOutRes, err := disp.Execute(ctx, "page.create", map[string]any{
		"title": "Opt Out Page",
		"body":  raw,
	})
	if err != nil {
		t.Fatalf("page.create opt-out: %v", err)
	}
	if got := optOutRes.Done.(domain.Record).StringProp("body"); got != raw {
		t.Fatalf("expected opt-out body %q, got %q", raw, got)
	}
}

func TestPageHygieneAutoSlugUpsertAndPreserveCheckedBoxes(t *testing.T) {
	ctx := context.Background()
	st, disp := newHygieneDisp(t)

	// 1. Create page WITHOUT --slug: derives deterministic slug.
	r1, err := disp.Execute(ctx, "page.create", map[string]any{
		"title": "Wave B Checklist!",
		"body":  "- [x] Owner checked step\n- [ ] Pending step",
	})
	if err != nil {
		t.Fatalf("first page.create: %v", err)
	}
	p1 := r1.Done.(domain.Record)
	if p1.ID != "wave-b-checklist" {
		t.Fatalf("derived page ID = %q, want wave-b-checklist", p1.ID)
	}

	// 2. Call page.create again WITHOUT --slug and with unchecked [ ] -> updates same page and preserves [x]!
	r2, err := disp.Execute(ctx, "page.create", map[string]any{
		"title": "Wave B Checklist!",
		"body":  "- [ ] Owner checked step\n- [ ] Pending step\n- [ ] New step",
	})
	if err != nil {
		t.Fatalf("second page.create: %v", err)
	}
	p2 := r2.Done.(domain.Record)
	if p2.ID != p1.ID {
		t.Fatalf("expected upsert to reuse %q, created duplicate %q", p1.ID, p2.ID)
	}
	wantBody := "- [x] Owner checked step\n- [ ] Pending step\n- [ ] New step"
	if got := p2.StringProp("body"); got != wantBody {
		t.Fatalf("page.create did not preserve [x]:\ngot:\n%s\nwant:\n%s", got, wantBody)
	}

	// Verify only 1 non-archived page exists for this title.
	pages, err := st.List(ctx, domain.Query{Kind: "page", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, p := range pages {
		if p.ID == p1.ID || p.Title() == "Wave B Checklist!" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 page after duplicate page.create, got %d", count)
	}

	// 3. page.update also preserves [x] by default.
	r3, err := disp.Execute(ctx, "page.update", map[string]any{
		"id":   p1.ID,
		"body": "- [ ] Owner checked step\n- [x] Pending step",
	})
	if err != nil {
		t.Fatalf("page.update: %v", err)
	}
	wantUpd := "- [x] Owner checked step\n- [x] Pending step"
	if got := r3.Done.(domain.Record).StringProp("body"); got != wantUpd {
		t.Fatalf("page.update did not preserve [x]: got %q, want %q", got, wantUpd)
	}

	// 4. resetChecks=true opts out on page.update.
	r4, err := disp.Execute(ctx, "page.update", map[string]any{
		"id":          p1.ID,
		"body":        "- [ ] Owner checked step\n- [ ] Pending step",
		"resetChecks": true,
	})
	if err != nil {
		t.Fatalf("page.update resetChecks: %v", err)
	}
	wantReset := "- [ ] Owner checked step\n- [ ] Pending step"
	if got := r4.Done.(domain.Record).StringProp("body"); got != wantReset {
		t.Fatalf("resetChecks=true body = %q, want %q", got, wantReset)
	}

	// 5. Setting pages.preserve_checked_boxes=false disables preservation globally.
	if _, err := disp.Execute(ctx, "page.update", map[string]any{
		"id": p1.ID, "body": "- [x] Owner checked step",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "setting", "id": "pages.preserve_checked_boxes", "key": "value", "value": false,
	}); err != nil {
		t.Fatal(err)
	}
	r5, err := disp.Execute(ctx, "page.update", map[string]any{
		"id": p1.ID, "body": "- [ ] Owner checked step",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := r5.Done.(domain.Record).StringProp("body"); got != "- [ ] Owner checked step" {
		t.Fatalf("setting opt-out body = %q, want unchecked", got)
	}
}

func TestTaskBodyPreservedOnLongCreateAndShortenedTitle(t *testing.T) {
	ctx := context.Background()
	_, disp := newHygieneDisp(t)

	// 1. Long multi-line title on task.create preserves full original text in body.
	longText := "Investigate intermittent daemon reconnect race\nHappens after macOS sleep when Web UI stays open for >2 hours."
	cRes, err := disp.Execute(ctx, "task.create", map[string]any{"title": longText})
	if err != nil {
		t.Fatalf("task.create: %v", err)
	}
	longTask := cRes.Done.(domain.Record)
	if longTask.StringProp("body") != longText {
		t.Fatalf("long task body = %q, want %q", longTask.StringProp("body"), longText)
	}
	if longTask.StringProp("title") != domain.CompactTaskTitle(longText) {
		t.Fatalf("long task title = %q, want %q", longTask.StringProp("title"), domain.CompactTaskTitle(longText))
	}

	// 2. Shortening a medium title via record.set preserves the original wording in body when body is empty.
	origTitle := "Refactor websocket reconnect loop when macOS wakes from sleep"
	mRes, err := disp.Execute(ctx, "record.create", map[string]any{
		"kind": "task", "title": origTitle,
	})
	if err != nil {
		t.Fatalf("record.create task: %v", err)
	}
	medTask := mRes.Done.(domain.Record)
	if medTask.StringProp("body") != "" {
		t.Fatalf("expected empty initial body, got %q", medTask.StringProp("body"))
	}

	sRes, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "task", "id": medTask.ID, "key": "title", "value": "Fix wake reconnect",
	})
	if err != nil {
		t.Fatalf("record.set title: %v", err)
	}
	updated := sRes.Done.(domain.Record)
	if updated.StringProp("title") != "Fix wake reconnect" {
		t.Fatalf("updated title = %q, want Fix wake reconnect", updated.StringProp("title"))
	}
	if updated.StringProp("body") != origTitle {
		t.Fatalf("updated body = %q, want original title %q", updated.StringProp("body"), origTitle)
	}

	// 3. Subsequent rename when body is already populated does NOT overwrite body.
	sRes2, err := disp.Execute(ctx, "record.set", map[string]any{
		"kind": "task", "id": medTask.ID, "key": "title", "value": "Wake fix",
	})
	if err != nil {
		t.Fatalf("second record.set title: %v", err)
	}
	updated2 := sRes2.Done.(domain.Record)
	if updated2.StringProp("body") != origTitle {
		t.Fatalf("existing body was overwritten: got %q, want %q", updated2.StringProp("body"), origTitle)
	}
}

func TestLaneAutoWiringOrchestratorPaneSpawnAndHookIngest(t *testing.T) {
	ctx := context.Background()
	st, disp := newHygieneDisp(t)

	orchPane, err := st.Create(ctx, "pane", "pane-orch-b", map[string]any{"title": "Orch B"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. record.create(kind="lane") auto-defaults orchestratorPaneId from callerpane context.
	inCtx, _ := callerpane.In(ctx, orchPane.ID)
	lRes, err := disp.Execute(inCtx, "record.create", map[string]any{
		"kind": "lane", "id": "lane-auto-b", "title": "Wave B Lane",
	})
	if err != nil {
		t.Fatalf("record.create lane: %v", err)
	}
	lane := lRes.Done.(domain.Record)
	if lane.StringProp("orchestratorPaneId") != orchPane.ID {
		t.Fatalf("lane.orchestratorPaneId = %q, want %q", lane.StringProp("orchestratorPaneId"), orchPane.ID)
	}

	// 2. pane.spawn without explicit laneId auto-defaults from MABUCHII_LANE_ID and mirrors lane.paneId + pane.laneId.
	t.Setenv("MABUCHII_LANE_ID", lane.ID)
	t.Setenv("MABUCHII_PANE_ID", orchPane.ID)
	spRes, err := disp.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "claude",
		"title":   "Auto Lane Worker",
	})
	if err != nil {
		t.Fatalf("pane.spawn: %v", err)
	}
	worker := spRes.Done.(domain.Record)
	if worker.StringProp("laneId") != lane.ID {
		t.Fatalf("worker pane.laneId = %q, want %q", worker.StringProp("laneId"), lane.ID)
	}
	gotLane, err := st.Get(ctx, lane.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if gotLane.StringProp("paneId") != worker.ID {
		t.Fatalf("lane.paneId = %q, want %q", gotLane.StringProp("paneId"), worker.ID)
	}
	if !hasEdge(t, st, worker.Ref(), dispatch.EdgeWorksOn, lane.Ref()) {
		t.Fatalf("missing %s -[works_on]-> %s", worker.Ref(), lane.Ref())
	}

	// 3. signals.IngestHook persists ev.LaneID onto pane, turn, and result.
	hookLane, err := st.Create(ctx, "lane", "lane-hook-b", map[string]any{"title": "Hook Lane"})
	if err != nil {
		t.Fatal(err)
	}
	hookPane, err := st.Create(ctx, "pane", "pane-hook-b", map[string]any{"title": "Hook Worker"})
	if err != nil {
		t.Fatal(err)
	}
	turnRec, err := st.Create(ctx, "turn", "turn-hook-b", map[string]any{
		"title": "Prompt", "paneId": hookPane.ID, "status": "working",
	})
	if err != nil {
		t.Fatal(err)
	}
	ext := signals.NewExtractor(st)
	ingRes := ext.IngestHook(ctx, signals.HookEvent{
		PaneID:  hookPane.ID,
		LaneID:  hookLane.ID,
		Event:   "stop",
		State:   "done",
		Summary: "All checks green",
	})
	if ingRes.LaneID != hookLane.ID {
		t.Fatalf("IngestHook result LaneID = %q, want %q", ingRes.LaneID, hookLane.ID)
	}
	gotHookPane, _ := st.Get(ctx, hookPane.Ref())
	if gotHookPane.StringProp("laneId") != hookLane.ID {
		t.Fatalf("hook pane.laneId = %q, want %q", gotHookPane.StringProp("laneId"), hookLane.ID)
	}
	gotHookTurn, _ := st.Get(ctx, turnRec.Ref())
	if gotHookTurn.StringProp("laneId") != hookLane.ID {
		t.Fatalf("hook turn.laneId = %q, want %q", gotHookTurn.StringProp("laneId"), hookLane.ID)
	}
	gotHookLane, _ := st.Get(ctx, hookLane.Ref())
	if gotHookLane.StringProp("paneId") != hookPane.ID {
		t.Fatalf("hook lane.paneId = %q, want %q", gotHookLane.StringProp("paneId"), hookPane.ID)
	}
}
