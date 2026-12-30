package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
)

func TestCatalogLaunchGateCoversTailorSpawners(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	proj, _ := st.Create(ctx, "project", "proj-ssot", map[string]any{
		"title": "SSOT Project", "status": "active", "cwd": "/tmp/ssot-proj",
	})
	lane, _ := st.Create(ctx, "lane", "lane-ssot-1", map[string]any{
		"title": "SSOT Lane", "laneStatus": "planned", "projectId": proj.ID,
	})
	dir, _ := st.Create(ctx, "dir", "dir-ssot-1", map[string]any{
		"title": "SSOT Dir", "path": "/tmp/ssot-dir", "projectId": proj.ID,
	})
	doc, _ := st.Create(ctx, "document", "doc-ssot-1", map[string]any{
		"title": "SSOT Doc", "body": "Architecture notes", "projectId": proj.ID,
	})
	a.reloadCache()

	// 1. lane.start_agent opens the unified Launch Picker and forwards chosen overrides.
	a.executeActionForTarget("lane.start_agent", nil, lane, true)
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected lane.start_agent to open unified Launch Picker, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane after lane.start_agent confirm, got %d", len(m.spawned))
	}

	// 2. dir.open_pane opens the unified Launch Picker and forwards directory path.
	a.executeActionForTarget("dir.open_pane", nil, dir, true)
	lp, ok := a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected dir.open_pane to open unified Launch Picker, got overlay=%q", a.ui.overlay)
	}
	if lp.Cwd() != "/tmp/ssot-dir" {
		t.Fatalf("dir.open_pane Launch Picker Cwd = %q, want /tmp/ssot-dir", lp.Cwd())
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 2 {
		t.Fatalf("expected 2 spawned panes after dir.open_pane confirm, got %d", len(m.spawned))
	}

	// 3. document.ask_agent invoked from Command Palette also routes through Launch Picker.
	sp, ok := a.catalog.Get("document.ask_agent")
	if !ok {
		t.Fatal("document.ask_agent not in catalog")
	}
	a.paletteActionForTarget(sp, doc, true)
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected document.ask_agent via palette to open unified Launch Picker, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
}

func TestRecordSetAndPaneSendRespectSuppliedArgs(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	tk, _ := st.Create(ctx, "task", "tk-ssot-set", map[string]any{
		"title": "Before Title", "status": "todo",
	})
	a.reloadCache()

	// record.set with key + value executes directly instead of opening the edit form.
	a.executeActionForTarget("record.set", map[string]any{
		"kind": "task", "id": tk.ID, "key": "title", "value": "After Title",
	}, tk, true)
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected record.set with explicit key+value not to open modal, got overlay=%q", a.ui.overlay)
	}
	got, err := st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if got.StringProp("title") != "After Title" {
		t.Fatalf("task title = %q, want After Title", got.StringProp("title"))
	}

	// pane.send with explicit text does not open the blank prompt input dialog.
	paneRec, _ := st.Create(ctx, "pane", "pane-ssot-send", map[string]any{"title": "Target Pane", "harness": "claude"})
	a.executeActionForTarget("pane.send", map[string]any{
		"id": paneRec.ID, "text": "pre-supplied text",
	}, paneRec, true)
	if a.ui.overlay == overlayInput {
		t.Fatal("expected pane.send with explicit text not to open blank input dialog")
	}
}
