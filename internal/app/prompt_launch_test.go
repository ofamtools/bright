package app

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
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
	lp, ok := a.over.activeLaunchPage()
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
	lp, ok := a.over.activeLaunchPage()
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
	lp, ok = a.over.activeLaunchPage()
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
	lp, ok = a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected return to Launch modal after creating project")
	}
	createdProj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: lp.ProjectID()})
	if err != nil || createdProj.Title() != "Rocket" {
		t.Fatalf("expected newly created project selected, got id=%q rec=%+v err=%v", lp.ProjectID(), createdProj, err)
	}

	// 3. Move down to Directory row and press `+` -> creates new dir attached to Rocket and selects it!
	noun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "dir"})
	if err != nil {
		t.Fatal(err)
	}
	props := slices.Clone(noun.Props["properties"].([]any))
	if _, err := st.SetProperty(ctx, noun.Ref(), "properties", append(props, map[string]any{"name": "owner", "type": "string", "default": "platform"})); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "+", Rune: '+'})
	if fp, ok = formPage(a); !ok || !fp.IsDraft() {
		t.Fatalf("expected nested create form for dir")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"}) // the path comes first
	typeText(a, "/tmp/rocket-workspace")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	lp, ok = a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected return to Launch modal after creating dir")
	}
	if lp.Cwd() != "/tmp/rocket-workspace" {
		t.Fatalf("expected newly added dir selected, got %q", lp.Cwd())
	}
	dir := findRecordByProp(t, st, "dir", "path", "/tmp/rocket-workspace")
	if dir.StringProp("owner") != "platform" || dir.StringProp("projectId") != createdProj.ID {
		t.Fatalf("the form must save every property of the noun, got %v", dir.Props)
	}
	if proj, _ := st.Get(ctx, createdProj.Ref()); !slices.Contains(domain.Strings(proj.Props["dirs"]), "/tmp/rocket-workspace") {
		t.Fatalf("project folders = %v", proj.Props["dirs"])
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
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected pr.review to open Launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane after pr.review confirm, got %d", len(m.spawned))
	}

	// 2. link.summarize opens Launch modal.
	a.executeActionForTarget("link.summarize", nil, lnk, true)
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected link.summarize to open Launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 2 {
		t.Fatalf("expected 2 spawned panes after link.summarize confirm, got %d", len(m.spawned))
	}

	// 3. task.send_prompt when no live pane exists opens Launch modal.
	a.executeActionForTarget("task.send_prompt", map[string]any{"id": tk.ID, "text": "Kick off work"}, tk, true)
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected task.send_prompt (new pane) to open Launch modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 3 {
		t.Fatalf("expected 3 spawned panes after task.send_prompt confirm, got %d", len(m.spawned))
	}

	// 4. task.send_prompt when a live pane DOES exist for the task sends directly without modal.
	livePane, _ := m.Spawn(mux.SpawnOptions{Title: "Worker", Harness: "claude", TaskID: tk.ID})
	a.executeActionForTarget("task.send_prompt", map[string]any{"id": tk.ID, "text": "Follow up"}, tk, true)
	if _, ok := a.over.activeLaunchPage(); ok {
		t.Fatalf("expected task.send_prompt targeting live pane %s to send directly without Launch modal", livePane.ID)
	}
}

// What is confirmed in the picker is what is sent, kept after a failure and put in the history.
func TestPromptLaunchEditsReachTheTaskDraft(t *testing.T) {
	u := newHub(t, 140, 42)
	u.set("setting", store.SettingPromptLaunchPicker, "value", true)
	u.task("solo", "Solo task", "todo")
	edit := func(keys ...string) {
		t.Helper()
		if _, ok := u.a.over.activeLaunchPage(); !ok {
			t.Fatal("the picker is not open")
		}
		u.press("i")
		u.press(keys...)
	}
	u.compose("first words")
	u.press("enter")
	edit("ctrl+u", "ctrl+s")
	if _, open := u.a.over.activeLaunchPage(); !open || len(u.mux.spawned) != 0 {
		t.Fatalf("a blank prompt was sent: open=%v spawned=%+v", open, u.mux.spawned)
	}
	u.mux.spawnErr = errors.New("pty went away")
	u.press("i")
	u.text("second words")
	u.press("ctrl+s")
	if !u.a.ui.statusIsErr || !strings.Contains(u.a.ui.statusMsg, "pty went away") {
		t.Fatalf("status = %q", u.a.ui.statusMsg)
	}
	u.mux.spawnErr = nil
	u.press("m")
	if got := u.draft(); got != "second words" {
		t.Fatalf("draft after a failure = %q", got)
	}
	u.press("enter")
	edit("ctrl+u")
	u.text("third words")
	u.press("ctrl+s")
	if len(u.mux.spawned) != 1 || u.mux.spawned[0].InitialPrompt != "third words" || u.mux.spawned[0].TaskID != "solo" {
		t.Fatalf("spawned %+v", u.mux.spawned)
	}
	if got := u.get("task", "solo").StringProp("status"); got != "in_progress" {
		t.Errorf("task status = %q", got)
	}
	u.press("m", "up")
	if got := u.draft(); got != "third words" {
		t.Errorf("history = %q", got)
	}
}

// A task that was finished while the picker was open stays finished, and the prompt is sent once.
func TestPromptLaunchKeepsANewerTaskStatus(t *testing.T) {
	u := newHub(t, 140, 42)
	u.set("setting", store.SettingPromptLaunchPicker, "value", true)
	u.task("solo", "Solo task", "todo")
	u.compose("last words")
	u.press("enter")
	if _, ok := u.a.over.activeLaunchPage(); !ok {
		t.Fatal("the picker is not open")
	}
	u.set("task", "solo", "status", "done")
	u.press("ctrl+s")
	if len(u.mux.spawned) != 1 || u.mux.spawned[0].InitialPrompt != "last words" {
		t.Fatalf("spawned %+v", u.mux.spawned)
	}
	if got := u.get("task", "solo").StringProp("status"); got != "done" {
		t.Errorf("task status = %q, want done", got)
	}
	if u.a.ui.statusIsErr {
		t.Errorf("status = %q", u.a.ui.statusMsg)
	}
	u.press("m")
	if got := u.draft(); got != "" {
		t.Errorf("draft = %q, want none", got)
	}
}

func TestPromptLaunchHonorsClearedProjectAndPrompt(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	proj, _ := st.Create(ctx, "project", "proj-active", map[string]any{"title": "Active", "status": "active"})
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "project.active"}, "value", proj.ID); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	if a.ui.activeProjectID() != proj.ID {
		t.Fatalf("active project = %q", a.ui.activeProjectID())
	}
	clearAndLaunch := func() mux.SpawnOptions {
		t.Helper()
		lp, ok := a.over.activeLaunchPage()
		if !ok || lp.ProjectID() != proj.ID {
			t.Fatalf("the picker must open with the project")
		}
		before := len(m.spawned)
		for _, k := range []keymap.Key{{Name: "j", Rune: 'j'}, {Name: "x", Rune: 'x'}, {Name: "ctrl+s"}} {
			a.HandleKeyForTest(k)
		}
		if len(m.spawned) != before+1 {
			t.Fatalf("spawned %+v (status %q)", m.spawned, a.ui.statusMsg)
		}
		panes, err := st.List(ctx, domain.Query{Kind: "pane"})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range panes {
			if p.StringProp("projectId") != "" {
				t.Errorf("pane %s is in project %q", p.ID, p.StringProp("projectId"))
			}
		}
		return m.spawned[before]
	}

	a.launchDialogForSpawn(map[string]any{"projectId": proj.ID, "prompt": "old prompt"})
	for _, k := range []keymap.Key{{Name: "i", Rune: 'i'}, {Name: "ctrl+u"}, {Name: "esc"}, {Name: "k", Rune: 'k'}, {Name: "k", Rune: 'k'}, {Name: "k", Rune: 'k'}} {
		a.HandleKeyForTest(k)
	}
	if got := clearAndLaunch(); got.ProjectID != "" || got.InitialPrompt != "" {
		t.Errorf("spawn = %+v, want no project and no prompt", got)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.SettingFeedPromptLaunchPicker}, "value", true); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.composer.Set("from the feed")
	a.submitFeedPrompt()
	if got := clearAndLaunch(); got.ProjectID != "" || got.InitialPrompt != "from the feed" {
		t.Errorf("feed = %+v, want no project", got)
	}
}

func TestFeedComposerSubmitsDirectlyWithInlineProjectAndCwd(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	projA, _ := st.Create(ctx, "project", "proj-feed-a", map[string]any{
		"title": "Alpha", "status": "active", "cwd": "/tmp/feed-alpha",
	})
	projB, _ := st.Create(ctx, "project", "proj-feed-b", map[string]any{
		"title": "Beta", "status": "active", "cwd": "/tmp/feed-beta",
	})
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "project.active"}, "value", projA.ID); err != nil {
		t.Fatal(err)
	}
	tk, _ := st.Create(ctx, "task", "tk-feed-cwd", map[string]any{
		"title": "Task with dir", "status": "todo", "projectId": projA.ID, "cwd": "/tmp/task-dir",
	})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", projA.Ref(), nil)
	a.reloadCache()

	// 1. Default: Feed composer submits directly without opening the Launch modal,
	// even while ui.prompt_launch_picker=true, and preserves task project & cwd.
	a.composer.SetTask(tk.ID)
	a.composer.Set("direct from feed")
	a.submitFeedPrompt()
	if _, open := a.over.activeLaunchPage(); open {
		t.Fatalf("expected Feed composer to submit directly by default without opening Launch modal")
	}
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane, got %d (status=%q)", len(m.spawned), a.ui.statusMsg)
	}
	if got := m.spawned[0]; got.ProjectID != projA.ID || got.Cwd != "/tmp/task-dir" {
		t.Fatalf("direct submit with task = %+v, want project=%q cwd=/tmp/task-dir", got, projA.ID)
	}

	// 2. Explicit composer Project + Cwd override active project and task cwd.
	a.composer.SetProject(projB.ID)
	a.composer.SetCwd("/tmp/custom-cwd")
	a.composer.Set("explicit project and cwd")
	a.submitFeedPrompt()
	if len(m.spawned) != 2 {
		t.Fatalf("expected 2 spawned panes, got %d", len(m.spawned))
	}
	if got := m.spawned[1]; got.ProjectID != projB.ID || got.Cwd != "/tmp/custom-cwd" {
		t.Fatalf("explicit composer settings = %+v, want project=%q cwd=/tmp/custom-cwd", got, projB.ID)
	}

	// 3. Clearing Project on the composer spawns with no project even when project.active is set.
	a.composer.ClearProject()
	a.composer.SetCwd("")
	a.composer.Set("no project prompt")
	a.submitFeedPrompt()
	if len(m.spawned) != 3 {
		t.Fatalf("expected 3 spawned panes, got %d", len(m.spawned))
	}
	if got := m.spawned[2]; got.ProjectID != "" {
		t.Fatalf("cleared composer project still spawned in %q", got.ProjectID)
	}

	// 4. Opting in via ui.feed_prompt_launch_picker=true opens the Launch modal pre-filled from composer.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.SettingFeedPromptLaunchPicker}, "value", true); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.composer.SetProject(projB.ID)
	a.composer.SetCwd("/tmp/custom-cwd")
	a.composer.Set("opt in launch modal")
	a.submitFeedPrompt()
	lp, open := a.over.activeLaunchPage()
	if !open {
		t.Fatalf("expected Launch modal when ui.feed_prompt_launch_picker=true")
	}
	if lp.ProjectID() != projB.ID || lp.Cwd() != "/tmp/custom-cwd" {
		t.Fatalf("Launch modal prefill = project:%q cwd:%q, want %q /tmp/custom-cwd", lp.ProjectID(), lp.Cwd(), projB.ID)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 5. "None" on the composer stays none through the Launch modal, also with a task of a project.
	a.composer.SetTask(tk.ID)
	a.composer.ClearProject()
	a.composer.Set("no project through the modal")
	a.submitFeedPrompt()
	before := len(m.spawned)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	if len(m.spawned) != before+1 || m.spawned[before].ProjectID != "" {
		t.Fatalf("cleared project through the modal = %+v, want one more pane without a project", m.spawned[before:])
	}
}

func TestPromptLaunchCaretAndDollarStayOnLineAndPlus(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	proj, _ := st.Create(ctx, "project", "proj-strip", map[string]any{
		"title": "Strip", "status": "active",
		"cwd":  "/tmp/strip-a",
		"dirs": []string{"/tmp/strip-a", "/tmp/strip-b", "/tmp/strip-c"},
	})
	for _, id := range []string{"tk-1", "tk-2", "tk-3"} {
		_, _ = st.Create(ctx, "task", id, map[string]any{"title": id, "status": "todo"})
	}
	a.ui.page = pageTasks
	a.reloadCache()

	// On a 1-column list (Tasks), ^ and $ must not cross lines.
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	before, _ := a.focusedRecord()
	a.HandleKeyForTest(keymap.Key{Name: "$", Rune: '$'})
	afterDollar, _ := a.focusedRecord()
	a.HandleKeyForTest(keymap.Key{Name: "^", Rune: '^'})
	afterCaret, _ := a.focusedRecord()
	if afterDollar.ID != before.ID || afterCaret.ID != before.ID {
		t.Fatalf("^/$ crossed lines on 1-col list: before=%q after$=%q after^=%q", before.ID, afterDollar.ID, afterCaret.ID)
	}

	// Open the Launch modal and move to line 3 (Directory, row index 2).
	a.launchDialogForSpawn(map[string]any{"projectId": proj.ID})
	lp, ok := a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open")
	}
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	if lp.RowIndex() != 2 {
		t.Fatalf("row = %d, want 2 (Directory)", lp.RowIndex())
	}

	// $ stays on Directory and lands on `+`, and pressing $ again stays on `+`.
	a.HandleKeyForTest(keymap.Key{Name: "$", Rune: '$'})
	if lp.RowIndex() != 2 {
		t.Fatalf("$ crossed lines on Launch: row = %d, want 2", lp.RowIndex())
	}
	plusPos := lp.CwdCursor()
	if plusPos < 3 {
		t.Fatalf("$ did not land on +: CwdCursor = %d, want >= 3", plusPos)
	}
	a.HandleKeyForTest(keymap.Key{Name: "$", Rune: '$'})
	if lp.RowIndex() != 2 || lp.CwdCursor() != plusPos {
		t.Fatalf("second $ moved off +: row=%d cur=%d want row=2 cur=%d", lp.RowIndex(), lp.CwdCursor(), plusPos)
	}

	// ^ stays on Directory and jumps to the first directory (index 0), not Profile.
	a.HandleKeyForTest(keymap.Key{Name: "^", Rune: '^'})
	if lp.RowIndex() != 2 || lp.CwdCursor() != 0 {
		t.Fatalf("^ crossed lines or failed to jump to first dir: row=%d cur=%d", lp.RowIndex(), lp.CwdCursor())
	}

	// 0 also stays on Directory and jumps to index 0 after moving right.
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	a.HandleKeyForTest(keymap.Key{Name: "0", Rune: '0'})
	if lp.RowIndex() != 2 || lp.CwdCursor() != 0 {
		t.Fatalf("0 crossed lines or failed to jump to first dir: row=%d cur=%d", lp.RowIndex(), lp.CwdCursor())
	}
}

func TestPromptLaunchPreviewMatchesDispatchedFinalPrompt(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	proj, _ := st.Create(ctx, "project", "proj-prev", map[string]any{
		"title": "PreviewProj", "status": "active", "cwd": "/tmp/prev",
	})
	parent, _ := st.Create(ctx, "task", "tk-prev-root", map[string]any{
		"title": "Parent task", "body": "Parent task full body", "status": "todo", "projectId": proj.ID,
	})
	_, _ = st.Create(ctx, "task", "tk-prev-sub", map[string]any{
		"title": "Subtask one", "status": "todo", "parentId": parent.ID, "level": 2,
	})
	_, _ = st.Relate(ctx, parent.Ref(), "in_project", proj.Ref(), nil)
	pr, _ := st.Create(ctx, "pr", "pr-prev", map[string]any{
		"title": "Show final prompt", "number": "99", "repo": "ofamtools/bright", "url": "https://github.com/ofamtools/bright/pull/99",
	})
	lnk, _ := st.Create(ctx, "link", "lnk-prev", map[string]any{
		"title": "Spec doc", "url": "https://example.com/spec",
	})
	a.reloadCache()

	// 1. task.dispatch_agent previews the exact generated prompt (project + instructions + task tree + subtask),
	//    updates live when typing custom text, and matches the spawned InitialPrompt byte-for-byte.
	a.executeActionForTarget("task.dispatch_agent", nil, parent, true)
	lp, ok := a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open for task.dispatch_agent")
	}
	snap := newPageSnapshot(a)
	autoPreview := lp.FinalPrompt(snap)
	for _, want := range []string{"Project: PreviewProj (`proj-prev`)", "Work through the current task", "Task [tk-prev-root] (todo): Parent task full body", "(tk-prev-sub) Subtask one"} {
		if !strings.Contains(autoPreview, want) {
			t.Fatalf("task dispatch preview missing %q:\n%s", want, autoPreview)
		}
	}
	// Type custom prompt instructions -> keeps the auto-generated top instructions AND appends custom + task tree.
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeText(a, "Check edge cases first")
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	wantFinal := lp.FinalPrompt(newPageSnapshot(a))
	for _, want := range []string{"Project: PreviewProj (`proj-prev`)", "Work through the current task", "Check edge cases first", "Task [tk-prev-root]"} {
		if !strings.Contains(wantFinal, want) {
			t.Fatalf("expected combined auto + custom + task preview containing %q, got:\n%s", want, wantFinal)
		}
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane, got %d (status=%q)", len(m.spawned), a.ui.statusMsg)
	}
	if m.spawned[0].InitialPrompt != wantFinal {
		t.Fatalf("dispatched prompt mismatch:\ngot:  %q\nwant: %q", m.spawned[0].InitialPrompt, wantFinal)
	}

	// 2. pr.review previews the exact auto-generated PR review prompt.
	a.executeActionForTarget("pr.review", nil, pr, true)
	lp, ok = a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open for pr.review")
	}
	wantPR := lp.FinalPrompt(newPageSnapshot(a))
	if !strings.Contains(wantPR, "Review PR #99 (ofamtools/bright): Show final prompt") {
		t.Fatalf("unexpected pr.review preview: %q", wantPR)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 2 {
		t.Fatalf("expected 2 spawned panes after pr.review, got %d", len(m.spawned))
	}
	if m.spawned[1].InitialPrompt != wantPR {
		t.Fatalf("pr.review prompt mismatch:\ngot:  %q\nwant: %q", m.spawned[1].InitialPrompt, wantPR)
	}

	// 3. link.summarize previews the exact wrapped summary prompt.
	a.executeActionForTarget("link.summarize", nil, lnk, true)
	lp, ok = a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open for link.summarize")
	}
	wantLink := lp.FinalPrompt(newPageSnapshot(a))
	if !strings.Contains(wantLink, "https://example.com/spec") || !strings.Contains(wantLink, "minimize cognitive load") {
		t.Fatalf("unexpected link.summarize preview: %q", wantLink)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 3 {
		t.Fatalf("expected 3 spawned panes after link.summarize, got %d", len(m.spawned))
	}
	if m.spawned[2].InitialPrompt != wantLink {
		t.Fatalf("link.summarize prompt mismatch:\ngot:  %q\nwant: %q", m.spawned[2].InitialPrompt, wantLink)
	}
}

func TestPromptLaunchCtrlVPasteTextAndImage(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	tk, _ := st.Create(ctx, "task", "tk-paste", map[string]any{
		"title": "Paste task", "status": "todo",
	})
	a.reloadCache()

	a.executeActionForTarget("task.dispatch_agent", nil, tk, true)
	lp, ok := a.over.activeLaunchPage()
	if !ok {
		t.Fatalf("expected Launch modal open")
	}

	// Enter Prompt insert mode and paste plain text via ctrl+v.
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: "Look at this bug", Source: "clipboard_text"}, nil
	})
	defer restore()

	a.HandleKeyForTest(keymap.Key{Name: "ctrl+v"})
	if got := lp.PromptText(); got != "Look at this bug" {
		t.Fatalf("Launch prompt after insert ctrl+v = %q, want %q", got, "Look at this bug")
	}

	// Paste an image via ctrl+v in insert mode -> saves attachment and inserts @<path>.
	SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardImage, Data: samplePNGBytes(), Filename: "shot.png", MimeType: "image/png", Source: "clipboard_image"}, nil
	})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+v"})
	if !strings.Contains(lp.PromptText(), "Look at this bug @") || !strings.Contains(lp.PromptText(), ".png") {
		t.Fatalf("Launch prompt after image ctrl+v = %q, want @...png appended", lp.PromptText())
	}

	// Leaving insert mode and pressing ctrl+v in Launch normal mode still pastes into Prompt.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: "extra note", Source: "clipboard_text"}, nil
	})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+v"})
	if !strings.Contains(lp.PromptText(), "extra note") {
		t.Fatalf("Launch prompt after normal-mode ctrl+v = %q, want extra note appended", lp.PromptText())
	}
	if !strings.Contains(lp.FinalPrompt(newPageSnapshot(a)), "Work through the current task") {
		t.Fatalf("FinalPrompt lost auto-generated instructions:\n%s", lp.FinalPrompt(newPageSnapshot(a)))
	}
}

func TestPromptNewActionOpensLaunchModalWithEditablePrompt(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)

	spec, ok := a.catalog.Get("prompt.new")
	if !ok {
		t.Fatalf("prompt.new missing from default catalog")
	}
	if spec.Surface != catalog.WindowOnly || spec.Noun != "prompt" || spec.Verb != "new" || spec.Title != "New prompt" {
		t.Fatalf("unexpected prompt.new spec: %+v", spec)
	}

	proj, _ := st.Create(ctx, "project", "proj-newprompt", map[string]any{
		"title": "PromptProj", "status": "active", "cwd": "/tmp/prompt-proj",
	})
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "project.active"}, "value", proj.ID); err != nil {
		t.Fatal(err)
	}
	savedPrompt, _ := st.Create(ctx, "prompt", "prmt-1", map[string]any{
		"title": "Saved template", "body": "Template text",
	})
	a.reloadCache()

	// 1. Invoking prompt.new opens the Launch modal with editable prompt and active project.
	a.executeBoundAction("prompt.new", nil)
	lp, open := a.over.activeLaunchPage()
	if !open {
		t.Fatalf("expected prompt.new to open Launch modal, got overlay=%q", a.ui.overlay)
	}
	if !lp.AllowPromptEdit() || lp.Title() != "New Prompt" {
		t.Fatalf("Launch modal = title:%q allowEdit:%v, want New Prompt / true", lp.Title(), lp.AllowPromptEdit())
	}
	if lp.ProjectID() != proj.ID {
		t.Fatalf("Launch modal ProjectID = %q, want %q", lp.ProjectID(), proj.ID)
	}

	// Compose prompt and send via ctrl+s -> spawns agent pane with exact prompt text.
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeText(a, "Audit the launch modal")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane from prompt.new, got %d (status=%q)", len(m.spawned), a.ui.statusMsg)
	}
	if m.spawned[0].InitialPrompt != "Audit the launch modal" || m.spawned[0].ProjectID != proj.ID {
		t.Fatalf("spawned = %+v, want prompt=%q project=%q", m.spawned[0], "Audit the launch modal", proj.ID)
	}

	// 2. Invoking prompt.new with explicit args while focused on a prompt record does not leak id/kind.
	a.executeActionForTarget("prompt.new", map[string]any{
		"prompt": "Prefilled prompt",
		"cwd":    "/tmp/custom-prompt-dir",
	}, savedPrompt, true)
	lp, open = a.over.activeLaunchPage()
	if !open {
		t.Fatalf("expected Launch modal open with explicit args")
	}
	if lp.PromptText() != "Prefilled prompt" || lp.Cwd() != "/tmp/custom-prompt-dir" {
		t.Fatalf("prefilled Launch modal = prompt:%q cwd:%q", lp.PromptText(), lp.Cwd())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	if len(m.spawned) != 2 {
		t.Fatalf("expected 2nd spawned pane, got %d (status=%q)", len(m.spawned), a.ui.statusMsg)
	}
	if m.spawned[1].InitialPrompt != "Prefilled prompt" || m.spawned[1].Cwd != "/tmp/custom-prompt-dir" {
		t.Fatalf("2nd spawn = %+v", m.spawned[1])
	}
}
