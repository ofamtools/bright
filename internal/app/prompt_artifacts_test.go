package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/store"
)

type replayTestMux struct {
	*spyMuxBackend
}

func (r *replayTestMux) SnapshotText(string) (string, error) { return "", nil }

func newPromptArtifactTestApp(t *testing.T, mb mux.Backend) (*App, *store.Store, domain.Record, domain.Record, domain.Record) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	proj, _ := st.Create(ctx, "project", "proj-ui", map[string]any{"title": "UI Prompt Project"})
	rootTask, _ := st.Create(ctx, "task", "task-ui-root", map[string]any{"title": "Root Task"})
	_, _ = st.Relate(ctx, rootTask.Ref(), "in_project", proj.Ref(), nil)
	subTask, _ := st.Create(ctx, "task", "task-ui-sub", map[string]any{"title": "Subtask", "parentId": rootTask.ID})
	paneRec, _ := st.Create(ctx, "pane", "pane-ui", map[string]any{"title": "Worker", "harness": "claude", "taskId": subTask.ID})

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, mb, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: mb, Dispatcher: disp})
	a.refreshCacheIfNeeded()
	return a, st, proj, subTask, paneRec
}

func assertPromptArtifactPromoted(t *testing.T, st *store.Store, rec domain.Record, proj, task domain.Record) {
	t.Helper()
	ctx := context.Background()
	if !rec.BoolProp("starred") || !rec.BoolProp("pinned") || !rec.BoolProp("fromUserPrompt") {
		t.Errorf("%s not promoted from UI prompt: %+v", rec.Ref(), rec.Props)
	}
	if rec.StringProp("captureSource") != "user_prompt" {
		t.Errorf("%s captureSource = %q, want user_prompt", rec.Ref(), rec.StringProp("captureSource"))
	}
	if rec.StringProp("projectId") != proj.ID {
		t.Errorf("%s projectId = %q, want %q", rec.Ref(), rec.StringProp("projectId"), proj.ID)
	}
	rels, _ := st.Related(ctx, rec.Ref(), "in_project")
	foundProj := false
	for _, r := range rels {
		if r.To == proj.Ref() || r.From == proj.Ref() {
			foundProj = true
			break
		}
	}
	if !foundProj {
		t.Errorf("%s expected in_project -> %s, got %+v", rec.Ref(), proj.Ref(), rels)
	}
	if task.ID != "" {
		tRels, _ := st.Related(ctx, task.Ref(), "has_artifact")
		foundTask := false
		for _, r := range tRels {
			if r.To == rec.Ref() {
				foundTask = true
				break
			}
		}
		if !foundTask {
			t.Errorf("%s missing has_artifact edge from %s", rec.Ref(), task.Ref())
		}
	}
}

func findRecordByProp(t *testing.T, st *store.Store, kind, prop, val string) domain.Record {
	t.Helper()
	recs, err := st.List(context.Background(), domain.Query{Kind: kind, Filters: map[string]string{prop: val}})
	if err != nil {
		t.Fatalf("list %s %s=%s: %v", kind, prop, val, err)
	}
	if len(recs) != 1 {
		t.Fatalf("expected exactly 1 %s with %s=%q, got %d", kind, prop, val, len(recs))
	}
	return recs[0]
}

func TestAppSubmittedPromptAutoStarsPinsAndAttachesToProject(t *testing.T) {
	ctx := context.Background()
	a, st, proj, subTask, paneRec := newPromptArtifactTestApp(t, nil)
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

	// 1. task.send_prompt via runAction (also verify repeating produces zero duplicates).
	promptText := "Reference https://docs.example.com/ui-prompt and internal/signals/prompt_artifacts.go"
	if err := a.runAction("task.send_prompt", map[string]any{
		"id":     subTask.ID,
		"paneId": paneRec.ID,
		"text":   promptText,
	}); err != nil {
		t.Fatalf("runAction task.send_prompt: %v", err)
	}
	if err := a.runAction("task.send_prompt", map[string]any{
		"id":     subTask.ID,
		"paneId": paneRec.ID,
		"text":   promptText,
	}); err != nil {
		t.Fatalf("second runAction task.send_prompt: %v", err)
	}
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/ui-prompt"), proj, subTask)
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, domain.CodeFileKind, "path", "internal/signals/prompt_artifacts.go"), proj, subTask)

	// 2. pane.send via runAction.
	if err := a.runAction("pane.send", map[string]any{
		"id":   paneRec.ID,
		"text": "Check https://docs.example.com/pane-send and listening on http://localhost:4321",
	}); err != nil {
		t.Fatalf("runAction pane.send: %v", err)
	}
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/pane-send"), proj, subTask)
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "service", "url", "http://localhost:4321"), proj, subTask)

	// 3. turn.reply via runAction.
	turnRec, err := st.Create(ctx, "turn", "turn-ui-1", map[string]any{
		"role":    "user",
		"status":  "done",
		"harness": "claude",
		"prompt":  "Initial turn",
		"paneId":  paneRec.ID,
		"taskId":  subTask.ID,
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}
	if err := a.runAction("turn.reply", map[string]any{
		"id":   turnRec.ID,
		"text": "Follow up on https://docs.example.com/turn-reply",
	}); err != nil {
		t.Fatalf("runAction turn.reply: %v", err)
	}
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/turn-reply"), proj, subTask)

	// 4. pane.spawn via runAction.
	if err := a.runAction("pane.spawn", map[string]any{
		"harness": "claude",
		"title":   "Spawned Worker",
		"taskId":  subTask.ID,
		"prompt":  "Inspect https://docs.example.com/pane-spawn",
	}); err != nil {
		t.Fatalf("runAction pane.spawn: %v", err)
	}
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/pane-spawn"), proj, subTask)

	// 5. task.dispatch_agent via runAction (delegates to pane.spawn).
	if err := a.runAction("task.dispatch_agent", map[string]any{
		"id":      subTask.ID,
		"harness": "claude",
		"prompt":  "Review https://docs.example.com/dispatch-agent",
	}); err != nil {
		t.Fatalf("runAction task.dispatch_agent: %v", err)
	}
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/dispatch-agent"), proj, subTask)

	// 6. submitFeedPrompt (target pane -> pane.send and new pane -> pane.spawn).
	a.composer.SetTarget(paneRec.ID)
	a.composer.Insert("Feed target https://docs.example.com/feed-send")
	a.submitFeedPrompt()
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/feed-send"), proj, subTask)

	a.composer.SetTarget("")
	a.composer.SetTask(subTask.ID)
	a.composer.Insert("Feed spawn https://docs.example.com/feed-spawn")
	a.submitFeedPrompt()
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/feed-spawn"), proj, subTask)

	// Verify shared signals extractor state between App and Dispatcher (zero duplicate scan).
	rep := a.signals.ScanUserPrompt(ctx, paneRec.ID, subTask.ID, "Check https://docs.example.com/pane-send")
	if rep.Created != 0 || rep.Updated != 0 {
		t.Errorf("expected shared extractor to see already-scanned prompt artifact, got created=%d updated=%d", rep.Created, rep.Updated)
	}
}

func TestReplaySubmitAutoStarsPinsAndAttachesToProject(t *testing.T) {
	rmux := &replayTestMux{
		spyMuxBackend: &spyMuxBackend{
			panes: map[string]mux.PaneInfo{
				"pane-ui": {ID: "pane-ui", Title: "Worker", Harness: "claude", TaskID: "task-ui-sub", Alive: true, Status: "idle"},
			},
		},
	}
	a, st, proj, subTask, paneRec := newPromptArtifactTestApp(t, rmux)

	a.handleReplaySubmit(page.ReplaySubmit{
		Pane:     paneRec.ID,
		StepIdx:  0,
		Text:     "Replay check https://docs.example.com/replay-prompt and listening on http://localhost:5173",
		Template: "%s\n",
	})

	if len(rmux.writes[paneRec.ID]) != 1 {
		t.Fatalf("expected 1 write to replay mux pane, got %d", len(rmux.writes[paneRec.ID]))
	}
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "link", "url", "https://docs.example.com/replay-prompt"), proj, subTask)
	assertPromptArtifactPromoted(t, st, findRecordByProp(t, st, "service", "url", "http://localhost:5173"), proj, subTask)
}

func TestArtifactsBrowserIncludesServiceAndSortsPinnedStarredFirst(t *testing.T) {
	ctx := context.Background()
	a, st, _, subTask, paneRec := newPromptArtifactTestApp(t, nil)

	regDoc, _ := st.Create(ctx, "document", "doc-reg", map[string]any{
		"title":  "Regular Doc",
		"path":   "docs/reg.md",
		"taskId": subTask.ID,
	})
	starLink, _ := st.Create(ctx, "link", "lnk-star", map[string]any{
		"title":   "Starred Link",
		"url":     "https://starred.example.com",
		"taskId":  subTask.ID,
		"starred": true,
	})
	pinSvc, _ := st.Create(ctx, "service", "svc-pin", map[string]any{
		"title":   "Pinned Dev Server",
		"url":     "http://localhost:8080",
		"taskId":  subTask.ID,
		"paneId":  paneRec.ID,
		"pinned":  true,
		"starred": true,
	})
	regSvc, _ := st.Create(ctx, "service", "svc-reg", map[string]any{
		"title":  "Regular Service",
		"url":    "http://localhost:9090",
		"taskId": subTask.ID,
	})
	a.refreshCacheIfNeeded()

	// 1. artifactsForPaneOrTask includes services and sorts pinned -> starred -> regular.
	arts := a.lib.artifactsForPaneOrTask("", subTask.ID)
	wantOrder := []domain.Ref{pinSvc.Ref(), starLink.Ref(), regDoc.Ref(), regSvc.Ref()}
	if len(arts) != len(wantOrder) {
		t.Fatalf("artifactsForPaneOrTask len = %d, want %d (%+v)", len(arts), len(wantOrder), arts)
	}
	for i, want := range wantOrder {
		if arts[i].Ref() != want {
			t.Errorf("arts[%d] = %s, want %s", i, arts[i].Ref(), want)
		}
	}

	// 2. feedSignalFallback includes services and floats pinned -> starred -> regular.
	fb := a.lib.feedSignalFallback()
	if len(fb) < 4 {
		t.Fatalf("feedSignalFallback len = %d, want >= 4", len(fb))
	}
	if fb[0].Ref() != pinSvc.Ref() {
		t.Errorf("feedSignalFallback[0] = %s, want pinned service %s", fb[0].Ref(), pinSvc.Ref())
	}
	if fb[1].Ref() != starLink.Ref() {
		t.Errorf("feedSignalFallback[1] = %s, want starred link %s", fb[1].Ref(), starLink.Ref())
	}

	// 3. artifacts.browse (V) opens picker with pinned -> starred -> regular and "★ " prefix on starred/pinned rows.
	a.openRecordShow(subTask.Ref())
	a.refreshCacheIfNeeded()
	if err := a.runAction("artifacts.browse", nil); err != nil {
		t.Fatalf("runAction artifacts.browse: %v", err)
	}
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected overlayPicker after artifacts.browse, got %s", a.ui.overlay)
	}
	items := a.filteredPickerItems()
	if len(items) != len(wantOrder) {
		t.Fatalf("picker items len = %d, want %d (%+v)", len(items), len(wantOrder), items)
	}
	for i, want := range wantOrder {
		if items[i].ID != want.String() {
			t.Errorf("picker items[%d].ID = %q, want %q", i, items[i].ID, want.String())
		}
	}
	if !strings.HasPrefix(items[0].Label, "★ ") {
		t.Errorf("pinned item label = %q, want '★ ' prefix", items[0].Label)
	}
	if !strings.HasPrefix(items[1].Label, "★ ") {
		t.Errorf("starred item label = %q, want '★ ' prefix", items[1].Label)
	}
	if strings.HasPrefix(items[2].Label, "★ ") || strings.HasPrefix(items[3].Label, "★ ") {
		t.Errorf("regular items should not have star prefix: %q, %q", items[2].Label, items[3].Label)
	}
}

func TestProjectAndTaskAttachPickersFloatPinnedStarredFirst(t *testing.T) {
	ctx := context.Background()
	a, st, proj, subTask, _ := newPromptArtifactTestApp(t, nil)

	regDoc, _ := st.Create(ctx, "document", "doc-alpha", map[string]any{
		"title": "Alpha Regular Doc",
		"path":  "docs/alpha.md",
	})
	starLink, _ := st.Create(ctx, "link", "lnk-mid", map[string]any{
		"title":   "Mid Starred Link",
		"url":     "https://mid.example.com",
		"starred": true,
	})
	pinSvc, _ := st.Create(ctx, "service", "svc-top", map[string]any{
		"title":   "Zebra Pinned Service",
		"url":     "http://localhost:3000",
		"pinned":  true,
		"starred": true,
	})
	a.refreshCacheIfNeeded()

	indexByID := func(items []picker.Item, id string) (int, string) {
		for i, it := range items {
			if it.ID == id {
				return i, it.Label
			}
		}
		return -1, ""
	}
	checkOrder := func(name string, got []picker.Item) {
		t.Helper()
		pinIdx, pinLbl := indexByID(got, pinSvc.Ref().String())
		starIdx, starLbl := indexByID(got, starLink.Ref().String())
		regIdx, regLbl := indexByID(got, regDoc.Ref().String())
		if pinIdx < 0 || starIdx < 0 || regIdx < 0 {
			t.Fatalf("%s missing items: pin=%d star=%d reg=%d", name, pinIdx, starIdx, regIdx)
		}
		if !(pinIdx < starIdx && starIdx < regIdx) {
			t.Errorf("%s order mismatch: pin=%d star=%d reg=%d (want pin < star < reg)", name, pinIdx, starIdx, regIdx)
		}
		if !strings.HasPrefix(pinLbl, "★ ") {
			t.Errorf("%s pinned label = %q, want '★ ' prefix", name, pinLbl)
		}
		if !strings.HasPrefix(starLbl, "★ ") {
			t.Errorf("%s starred label = %q, want '★ ' prefix", name, starLbl)
		}
		if strings.HasPrefix(regLbl, "★ ") {
			t.Errorf("%s regular label = %q, should not have '★ ' prefix", name, regLbl)
		}
	}

	// 1. Project attach picker (includeWork=true).
	checkOrder("allAttachableItems(project)", a.lib.allAttachableItems(true, proj.Ref()))

	// 2. Task context attach picker (includeWork=false).
	checkOrder("allAttachableItems(task)", a.lib.allAttachableItems(false, subTask.Ref()))

	// 3. Task assign picker (allTaskAssignableItems).
	taskItems, _ := a.lib.allTaskAssignableItems(subTask)
	checkOrder("allTaskAssignableItems", taskItems)
}
