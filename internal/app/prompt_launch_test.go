package app

import (
	"bytes"
	"context"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
)

func TestPromptLaunchDispatchSelectsProfileProjectAndCwd(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	now := time.Now().UTC()
	projA, _ := st.Create(ctx, "project", "proj-alpha", map[string]any{
		"title": "Alpha", "icon": "◈", "color": "cyan", "status": "active",
		"cwd":  "/tmp/alpha-main",
		"dirs": []string{"/tmp/alpha-main", "/tmp/alpha-recent", "/tmp/alpha-often"},
	})
	_, _ = st.Create(ctx, "project", "proj-beta", map[string]any{
		"title": "Beta", "icon": "▶", "color": "amber", "status": "active",
		"cwd":  "/tmp/beta-root",
		"dirs": []string{"/tmp/beta-root"},
	})
	_, _ = st.Create(ctx, "dir", "dir-alpha-recent", map[string]any{
		"title": "alpha-recent", "path": "/tmp/alpha-recent", "projectId": projA.ID,
		"useCount": 1, "lastUsedAt": now.Add(-2 * time.Minute).Format(time.RFC3339),
	})
	_, _ = st.Create(ctx, "dir", "dir-alpha-often", map[string]any{
		"title": "alpha-often", "path": "/tmp/alpha-often", "projectId": projA.ID,
		"useCount": 30, "lastUsedAt": now.Add(-2 * time.Hour).Format(time.RFC3339),
	})
	_, _ = st.Create(ctx, "dir", "dir-alpha-main", map[string]any{
		"title": "alpha-main", "path": "/tmp/alpha-main", "projectId": projA.ID,
		"useCount": 5, "lastUsedAt": now.Add(-6 * time.Hour).Format(time.RFC3339),
	})

	tk, _ := st.Create(ctx, "task", "tk-launch-1", map[string]any{
		"title": "Ship feature", "status": "todo", "projectId": projA.ID,
	})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", projA.Ref(), nil)

	a.ui.page = pageTasks
	a.reloadCache()
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Press `a` (task.dispatch_agent) -> opens prompt launch modal!
	a.HandleKeyForTest(keymap.Key{Name: "a", Rune: 'a'})
	lp, ok := a.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open on task.dispatch_agent, got overlay=%q", a.ui.overlay)
	}
	if lp.ProjectID() != projA.ID {
		t.Fatalf("initial ProjectID = %q, want %q", lp.ProjectID(), projA.ID)
	}
	if lp.Cwd() != "/tmp/alpha-recent" {
		t.Fatalf("initial Cwd = %q, want /tmp/alpha-recent (most recently used in project)", lp.Cwd())
	}

	// Move right on Profile strip to pick a different profile, then down to Directory and right to /tmp/alpha-often (most often after 1st).
	startProf := lp.ProfileID()
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	pickedProf := lp.ProfileID()
	if pickedProf == startProf || pickedProf == "" {
		t.Fatalf("expected l on Profile strip to select another profile: start=%q picked=%q", startProf, pickedProf)
	}
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'}) // Project
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'}) // Directory
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'}) // second dir -> /tmp/alpha-often
	if lp.Cwd() != "/tmp/alpha-often" {
		t.Fatalf("second Cwd = %q, want /tmp/alpha-often", lp.Cwd())
	}

	// Press Enter -> launches with chosen profile, project, and cwd!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected modal closed after launch confirm, got %q", a.ui.overlay)
	}
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane, got %d", len(m.spawned))
	}
	sp := m.spawned[0]
	if sp.Cwd != "/tmp/alpha-often" {
		t.Fatalf("spawned Cwd = %q, want /tmp/alpha-often", sp.Cwd)
	}
	if sp.ProjectID != projA.ID {
		t.Fatalf("spawned ProjectID = %q, want %q", sp.ProjectID, projA.ID)
	}
	profRec, _ := st.Get(ctx, domain.Ref{Kind: "profile", ID: pickedProf})
	if sp.Harness != profRec.StringProp("harness") {
		t.Fatalf("spawned Harness = %q, want %q from profile %q", sp.Harness, profRec.StringProp("harness"), pickedProf)
	}
}

func TestPromptLaunchPlusCreatesProfileProjectAndDir(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	tk, _ := st.Create(ctx, "task", "tk-plus-1", map[string]any{
		"title": "Test plus creation", "status": "todo",
	})
	a.ui.page = pageTasks
	a.reloadCache()

	a.executeActionForTarget("task.dispatch_agent", nil, tk, true)
	lp, ok := a.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open")
	}

	// 1. Press `+` on Profile row -> opens nested New profile form!
	a.HandleKeyForTest(keymap.Key{Name: "+", Rune: '+'})
	fp, ok := formPage(a)
	if !ok || !fp.IsDraft() {
		t.Fatalf("expected nested create form for profile, got overlay=%q", a.ui.overlay)
	}
	// Fill title ("Custom Opus"), submit via ctrl+s -> returns to Launch with new profile selected!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	typeText(a, "Custom Opus")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	lp, ok = a.activeLaunchPage()
	if !ok {
		t.Fatalf("expected return to Launch modal after creating profile, got overlay=%q", a.ui.overlay)
	}
	createdProf, err := st.Get(ctx, domain.Ref{Kind: "profile", ID: lp.ProfileID()})
	if err != nil || createdProf.Title() != "Custom Opus" {
		t.Fatalf("expected newly created profile selected, got id=%q rec=%+v err=%v", lp.ProfileID(), createdProf, err)
	}

	// 2. Move down to Project row and press `+` -> creates new project and selects it!
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "+", Rune: '+'})
	if fp, ok = formPage(a); !ok || !fp.IsDraft() {
		t.Fatalf("expected nested create form for project")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	typeText(a, "Rocket")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	lp, ok = a.activeLaunchPage()
	if !ok {
		t.Fatalf("expected return to Launch modal after creating project")
	}
	createdProj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: lp.ProjectID()})
	if err != nil || createdProj.Title() != "Rocket" {
		t.Fatalf("expected newly created project selected, got id=%q rec=%+v err=%v", lp.ProjectID(), createdProj, err)
	}

	// 3. Move down to Directory row and press `+` -> creates new dir attached to Rocket and selects it!
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "+", Rune: '+'})
	if fp, ok = formPage(a); !ok || !fp.IsDraft() {
		t.Fatalf("expected nested create form for dir")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	typeText(a, "/tmp/rocket-workspace")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	lp, ok = a.activeLaunchPage()
	if !ok {
		t.Fatalf("expected return to Launch modal after creating dir")
	}
	if lp.Cwd() != "/tmp/rocket-workspace" {
		t.Fatalf("expected newly added dir selected, got %q", lp.Cwd())
	}

	// 4. Confirm launch -> spawns with new profile, new project, and new cwd!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane, got %d", len(m.spawned))
	}
	if m.spawned[0].ProjectID != createdProj.ID || m.spawned[0].Cwd != "/tmp/rocket-workspace" {
		t.Fatalf("unexpected spawned options: %+v", m.spawned[0])
	}
}

func TestPromptLaunchCoversPRReviewLinkSummarizeAndTaskSendPrompt(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	pr, _ := st.Create(ctx, "pr", "pr-42", map[string]any{
		"title": "Add profile strip", "number": "42", "repo": "ofamtools/bright", "url": "https://github.com/ofamtools/bright/pull/42",
	})
	lnk, _ := st.Create(ctx, "link", "lnk-1", map[string]any{
		"title": "Go docs", "url": "https://go.dev/doc",
	})
	tk, _ := st.Create(ctx, "task", "tk-send-1", map[string]any{
		"title": "New pane task", "status": "todo",
	})
	a.reloadCache()

	// 1. pr.review opens Launch modal.
	a.executeActionForTarget("pr.review", nil, pr, true)
	if _, ok := a.activeLaunchPage(); !ok {
		t.Fatalf("expected pr.review to open Launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane after pr.review confirm, got %d", len(m.spawned))
	}

	// 2. link.summarize opens Launch modal.
	a.executeActionForTarget("link.summarize", nil, lnk, true)
	if _, ok := a.activeLaunchPage(); !ok {
		t.Fatalf("expected link.summarize to open Launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 2 {
		t.Fatalf("expected 2 spawned panes after link.summarize confirm, got %d", len(m.spawned))
	}

	// 3. task.send_prompt when no live pane exists opens Launch modal.
	a.executeActionForTarget("task.send_prompt", map[string]any{"id": tk.ID, "text": "Kick off work"}, tk, true)
	if _, ok := a.activeLaunchPage(); !ok {
		t.Fatalf("expected task.send_prompt (new pane) to open Launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 3 {
		t.Fatalf("expected 3 spawned panes after task.send_prompt confirm, got %d", len(m.spawned))
	}

	// 4. task.send_prompt when a live pane DOES exist for the task sends directly without modal.
	livePane, _ := m.Spawn(mux.SpawnOptions{Title: "Worker", Harness: "claude", TaskID: tk.ID})
	a.executeActionForTarget("task.send_prompt", map[string]any{"id": tk.ID, "text": "Follow up"}, tk, true)
	if _, ok := a.activeLaunchPage(); ok {
		t.Fatalf("expected task.send_prompt targeting live pane %s to send directly without Launch modal", livePane.ID)
	}
}
