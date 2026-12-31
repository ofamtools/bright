package app

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func newProjectsAppHarness(t *testing.T) (*App, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.screen.Resize(140, 40)
	a.refreshCacheIfNeeded()
	return a, st
}

func sendKeys(a *App, keys ...string) {
	for _, k := range keys {
		a.handleKey(keymap.Key{Name: k})
	}
}

func TestProjectAssignSingleForTasksAndMultiSelectForLinks(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	p1, _ := st.Create(ctx, "project", "proj-alpha", map[string]any{"title": "Alpha", "icon": "✦", "color": "violet", "themeId": "obsidian"})
	p2, _ := st.Create(ctx, "project", "proj-beta", map[string]any{"title": "Beta", "icon": "⚡", "color": "emerald", "themeId": "emerald"})
	tk, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Build Projects"})
	lnk, _ := st.Create(ctx, "link", "lnk-1", map[string]any{"title": "Shared Spec", "url": "https://example.com"})
	a.refreshCacheIfNeeded()

	// 1. On a task, '@' opens a SINGLE-select project picker with "(none)" clear option + inline create.
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	sendKeys(a, "@")
	dd, ok := dropdownPage(a)
	if a.ui.overlay != overlayForm || !ok || dd.MultiSelect() {
		t.Fatalf("expected single-select project picker for task after '@', got overlay=%q multi=%v", a.ui.overlay, ok && dd.MultiSelect())
	}
	// Type a brand-new project name "Gamma" and confirm -> creates Gamma and assigns it as the single main project.
	sendKeys(a, "/") // a short list opens in normal mode
	typeKeys(a, "Gamma")
	pickFocused(a)
	a.refreshCacheIfNeeded()
	assigned := a.lib.projectsForRecord(tk.Ref())
	if len(assigned) != 1 || assigned[0].Title() != "Gamma" {
		t.Fatalf("expected task assigned to single created project Gamma, got %+v", assigned)
	}
	freshTask, _ := st.Get(ctx, tk.Ref())
	if freshTask.StringProp("projectId") != assigned[0].ID {
		t.Fatalf("task props.projectId = %q, want %q", freshTask.StringProp("projectId"), assigned[0].ID)
	}

	// Reassigning task to Beta replaces Gamma (never keeps multiple projects on a task).
	sendKeys(a, "@")
	sendKeys(a, "/")
	typeKeys(a, "Beta")
	pickFocused(a)
	a.refreshCacheIfNeeded()
	assigned = a.lib.projectsForRecord(tk.Ref())
	if len(assigned) != 1 || assigned[0].ID != p2.ID {
		t.Fatalf("expected task reassigned solely to Beta, got %+v", assigned)
	}

	// 2. On a link, '@' stays multi-select and assigns multiple projects (Alpha, Beta, Gamma).
	a.openRecordShow(lnk.Ref())
	a.refreshCacheIfNeeded()
	sendKeys(a, "@")
	dd, ok = dropdownPage(a)
	if a.ui.overlay != overlayForm || !ok || !dd.MultiSelect() {
		t.Fatalf("expected multi-select project picker for link after '@'")
	}
	sendKeys(a, "tab", "down", "tab", "down", "tab")
	pickFocused(a)
	a.refreshCacheIfNeeded()
	linkProjs := a.lib.projectsForRecord(lnk.Ref())
	if len(linkProjs) != 3 {
		t.Fatalf("expected 3 assigned projects on link (Alpha, Beta, Gamma), got %d: %+v", len(linkProjs), linkProjs)
	}
	var titles []string
	for _, p := range linkProjs {
		titles = append(titles, p.Title())
	}
	for _, want := range []string{p1.Title(), p2.Title(), "Gamma"} {
		if !slices.Contains(titles, want) {
			t.Errorf("assigned projects %v missing %q", titles, want)
		}
	}
}

func TestContextAttachPickerAndManyToManyTasksHub(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	p1, _ := st.Create(ctx, "project", "proj-ctx", map[string]any{"title": "Context Hub", "icon": "◈", "color": "cyan"})
	t1, _ := st.Create(ctx, "task", "task-a", map[string]any{"title": "Task Alpha"})
	t2, _ := st.Create(ctx, "task", "task-b", map[string]any{"title": "Task Beta"})
	lnk, _ := st.Create(ctx, "link", "lnk-spec", map[string]any{"title": "Awesome Protocol Spec", "url": "https://example.com/spec"})
	doc, _ := st.Create(ctx, "document", "doc-guide", map[string]any{"title": "Architecture Guide", "path": "docs/arch.md"})
	a.refreshCacheIfNeeded()

	// From Task Alpha, press `g c`, filter to "Protocol", toggle link, press Enter.
	a.ui.page = pageTasks
	a.tell(pageTasks, page.Show{Record: t1})
	sendKeys(a, "g", "c")
	dd, ok := dropdownPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected context attach picker after 'g c'")
	}
	sendKeys(a, "/")
	typeKeys(a, "Protocol")
	if got := len(dd.Filtered(newPageSnapshot(a))); got != 1 {
		t.Fatalf("expected filter 'Protocol' to narrow to 1 item, got %d", got)
	}
	sendKeys(a, "tab")
	pickFocused(a)

	// Also attach BOTH lnk and doc to Task Beta and Project Context Hub via dispatcher.
	a.runAction("context.attach", map[string]any{
		"targetKind": "task",
		"targetId":   t2.ID,
		"items":      []string{lnk.Ref().String(), doc.Ref().String()},
	})
	a.runAction("context.attach", map[string]any{
		"targetKind": "project",
		"targetId":   p1.ID,
		"items":      []string{lnk.Ref().String(), doc.Ref().String(), t1.Ref().String()},
	})
	a.refreshCacheIfNeeded()

	// Verify Tasks Hub shows the shared link under BOTH Task Alpha AND Task Beta!
	a.SetSize(160, 42)
	a.ui.page = pageTasks
	hubArtifactsFor := func(tk domain.Record) []domain.Record {
		a.tell(pageTasks, page.Show{Record: tk})
		a.tell(pageTasks, tasks.FocusHub(3)) // Artifacts tab
		f := a.tasksFacts()
		out := make([]domain.Record, 0, f.Cursor.Size)
		for i := range f.Cursor.Size {
			a.tell(pageTasks, page.Select{Index: i})
			if rec, ok := a.focusedRecord(); ok {
				out = append(out, rec)
			}
		}
		return out
	}
	hasRef := func(list []domain.Record, want domain.Ref) bool {
		for _, r := range list {
			if r.Ref() == want {
				return true
			}
		}
		return false
	}
	if arts := hubArtifactsFor(t1); !hasRef(arts, lnk.Ref()) {
		t.Errorf("Task Alpha Hub artifacts missing shared M:N link %s", lnk.Ref())
	}
	if arts := hubArtifactsFor(t2); !hasRef(arts, lnk.Ref()) || !hasRef(arts, doc.Ref()) {
		t.Errorf("Task Beta Hub artifacts missing shared M:N link/doc: %+v", arts)
	}
	if !hasRef(a.lib.artifactsForPaneOrTask("", t1.ID), lnk.Ref()) {
		t.Errorf("artifactsForPaneOrTask missing M:N link for Task Alpha")
	}

	// Open `g c` from the link itself (Show page) — should show BOTH projects & tasks pre-checked!
	a.openRecordShow(lnk.Ref())
	sendKeys(a, "g", "c")
	dd, ok = dropdownPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected reverse context picker from link Show page")
	}
	for _, wantRef := range []domain.Ref{p1.Ref(), t1.Ref(), t2.Ref()} {
		if !dd.IsSelected(wantRef.String()) {
			t.Errorf("reverse picker should pre-select %s", wantRef)
		}
	}
	sendKeys(a, "esc")
}

func TestProjectFilterAndThemeSwitching(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	proj, _ := st.Create(ctx, "project", "proj-em", map[string]any{
		"title":   "Emerald Work",
		"icon":    "⚡",
		"color":   "emerald",
		"themeId": "emerald",
	})
	tIn, _ := st.Create(ctx, "task", "task-in", map[string]any{"title": "Inside Project"})
	_, _ = st.Create(ctx, "task", "task-out", map[string]any{"title": "Outside Project"})
	lIn, _ := st.Create(ctx, "link", "link-in", map[string]any{"title": "Inside Link", "url": "https://in.example"})
	_, _ = st.Create(ctx, "link", "link-out", map[string]any{"title": "Outside Link", "url": "https://out.example"})
	other, _ := st.Create(ctx, "project", "proj-other", map[string]any{"title": "Other Work"})
	tOther, _ := st.Create(ctx, "task", "task-other", map[string]any{"title": "In Another Project", "projectId": other.ID})
	_, _ = st.Create(ctx, "task", "task-other-child", map[string]any{"title": "Its Subtask", "parentId": tOther.ID})
	_, _ = st.Relate(ctx, tIn.Ref(), "in_project", proj.Ref(), nil)
	_, _ = st.Relate(ctx, lIn.Ref(), "in_project", proj.Ref(), nil)
	a.refreshCacheIfNeeded()

	// Initially global theme is obsidian and all tasks/links are visible.
	if a.ui.cache.palette.Name != "obsidian" {
		t.Fatalf("initial palette = %q, want obsidian", a.ui.cache.palette.Name)
	}
	if len(a.ui.cache.tasks) != 4 || len(a.ui.listOf("link")) != 2 {
		t.Fatalf("expected 4 tasks & 2 links unfiltered, got %d/%d", len(a.ui.cache.tasks), len(a.ui.listOf("link")))
	}

	// Scope views to `proj-em` via `ui.filter_project`: filters tasks/links AND applies project's emerald theme!
	// What is in no project stays, what is in another one (also by its parent) goes.
	a.runAction("ui.filter_project", map[string]any{"project": proj.ID})
	a.refreshCacheIfNeeded()
	shown := func(kind string) string {
		var ids []string
		for _, rec := range a.ui.listOf(cache.CacheKey(kind)) {
			ids = append(ids, rec.ID)
		}
		slices.Sort(ids)
		return strings.Join(ids, " ")
	}
	if tasks, links := shown("task"), shown("link"); tasks != "task-in task-out" || links != "link-in link-out" {
		t.Fatalf("with unassigned kept: tasks %q links %q", tasks, links)
	}
	// Opt-out: the same filter hides them as soon as the setting changes.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.project_filter_keep_unassigned"}, "value", false)
	a.refreshCacheIfNeeded()
	if len(a.ui.cache.tasks) != 1 || a.ui.cache.tasks[0].ID != tIn.ID {
		t.Fatalf("filtered tasks = %+v, want only %s", a.ui.cache.tasks, tIn.ID)
	}
	if len(a.ui.listOf("link")) != 1 || a.ui.listOf("link")[0].ID != lIn.ID {
		t.Fatalf("filtered links = %+v, want only %s", a.ui.listOf("link"), lIn.ID)
	}
	if a.ui.cache.palette.Name != "emerald" {
		t.Fatalf("palette under emerald project filter = %q, want emerald", a.ui.cache.palette.Name)
	}

	// Top bar renders the active project icon + title badge.
	a.RenderFrame(io.Discard)
	w, _ := a.screen.Size()
	var topRow strings.Builder
	for x := 0; x < w; x++ {
		if r := a.screen.CellAt(x, 0).Rune; r != 0 {
			topRow.WriteRune(r)
		}
	}
	if !strings.Contains(topRow.String(), "⚡ Emerald Work") {
		t.Errorf("expected top bar to display active project badge '⚡ Emerald Work', got %q", topRow.String())
	}

	// Opt-out setting `ui.project_theme=false` keeps global obsidian theme while preserving filter.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.project_theme"}, "value", false)
	a.refreshCacheIfNeeded()
	if a.ui.cache.palette.Name != "obsidian" {
		t.Fatalf("with ui.project_theme=false, palette = %q, want obsidian", a.ui.cache.palette.Name)
	}
	if len(a.ui.cache.tasks) != 1 {
		t.Fatalf("project filter should remain active when ui.project_theme=false")
	}

	// Re-enable `ui.project_theme=true`, clear filter, and open project Show page -> applies project's theme!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.project_theme"}, "value", true)
	a.ui.activeProjectFilter = ""
	a.openRecordShow(proj.Ref())
	a.refreshCacheIfNeeded()
	if a.ui.cache.palette.Name != "emerald" {
		t.Fatalf("palette on project Show page = %q, want emerald", a.ui.cache.palette.Name)
	}
}

func TestTaskAssignAnythingKeystrokeAndHub(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	_, err := a.dispatcher.Execute(ctx, "noun.define", map[string]any{"kind": "bookmark", "plural": "Bookmarks"})
	if err != nil {
		t.Fatalf("noun.define: %v", err)
	}
	t1, _ := st.Create(ctx, "task", "task-any-1", map[string]any{"title": "Target Task"})
	bm, _ := st.Create(ctx, "bookmark", "bm-any-1", map[string]any{"title": "Design Bookmark"})
	a.refreshCacheIfNeeded()

	// Open the custom bookmark on Show page and press `g K` to assign it to Target Task.
	a.openRecordShow(bm.Ref())
	a.refreshCacheIfNeeded()
	sendKeys(a, "g", "K")
	if _, ok := dropdownPage(a); a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected task assign dropdown after 'g K', got overlay=%q", a.ui.overlay)
	}
	sendKeys(a, "tab")
	pickFocused(a)
	a.refreshCacheIfNeeded()

	linked := a.lib.linkedTaskIDs(bm.Ref())
	if !slices.Contains(linked, t1.ID) {
		t.Fatalf("expected bookmark linked to %s, got %v", t1.ID, linked)
	}

	// Verify the custom bookmark shows up in Target Task's Hub Artifacts tab!
	a.SetSize(160, 42)
	a.ui.page = pageTasks
	a.tell(pageTasks, page.Show{Record: t1})
	a.tell(pageTasks, tasks.FocusHub(3)) // Artifacts tab
	f := a.tasksFacts()
	found := false
	for i := range f.Cursor.Size {
		a.tell(pageTasks, page.Select{Index: i})
		if rec, ok := a.focusedRecord(); ok && rec.Ref() == bm.Ref() {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected custom bookmark %s to appear in Task Hub Artifacts tab", bm.Ref())
	}
}

func TestAddToProjectTreeWalkingMultiselectModal(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	proj, _ := st.Create(ctx, "project", "proj-walk", map[string]any{"title": "Walk Project", "icon": "◈", "color": "cyan"})
	doc, _ := st.Create(ctx, "document", "doc-walk", map[string]any{"title": "API Spec", "body": "All routes return JSON"})
	tk, _ := st.Create(ctx, "task", "task-walk", map[string]any{"title": "Ship API"})
	paneRec, _ := st.Create(ctx, "pane", "pane-walk", map[string]any{
		"title":  "API Worker",
		"cwd":    "/tmp/walk-api-dir",
		"taskId": tk.ID,
	})
	_, _ = st.Relate(ctx, tk.Ref(), "has_artifact", doc.Ref(), nil)
	_, _ = st.Relate(ctx, paneRec.Ref(), "works_on", tk.Ref(), nil)

	// Scope active project to proj-walk so confirming saves directly into it.
	a.ui.activeProjectFilter = proj.ID
	a.refreshCacheIfNeeded()

	// Open pane on Show page and press `g C` (`Add Pane to Project`).
	a.openRecordShow(paneRec.Ref())
	a.refreshCacheIfNeeded()
	sendKeys(a, "g", "C")
	dd, ok := dropdownPage(a)
	if a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected tree-walking multiselect modal after 'g C', got overlay=%q", a.ui.overlay)
	}
	if !strings.Contains(dd.Title(), "Add Pane to Project") {
		t.Fatalf("expected dynamic title 'Add Pane to Project', got %q", dd.Title())
	}

	// 1. Filter to `cwd` on the pane and toggle it with Tab.
	typeKeys(a, "cwd")
	sendKeys(a, "tab")
	// Clear filter in insert mode (ctrl+u).
	sendKeys(a, "ctrl+u")

	// 2. Walk into the related Task (`Ship API`) by filtering to it and pressing Tab (or Normal `l`).
	typeKeys(a, "Ship API")
	sendKeys(a, "tab")
	if !strings.Contains(dd.Title(), "Add Task to Project") {
		t.Fatalf("expected drilling into task relation to open Task props, got title=%q", dd.Title())
	}

	// 3. Inside Task props, select `id` (the very first row) to attach the task ref itself!
	sendKeys(a, "tab")

	// 4. Walk one level deeper into the related Document (`API Spec`) using Normal mode `l`.
	typeKeys(a, "API Spec")
	sendKeys(a, "esc", "l")
	if !strings.Contains(dd.Title(), "Add Document to Project") {
		t.Fatalf("expected Normal 'l' on document relation to open Document props, got title=%q", dd.Title())
	}

	// 5. Select the document's `body` prop!
	sendKeys(a, "i")
	typeKeys(a, "body")
	sendKeys(a, "tab")

	// 6. Walk back up with Esc -> `h` and confirm with Enter; all 3 selections across all 3 levels must persist!
	sendKeys(a, "esc", "h", "enter")
	a.refreshCacheIfNeeded()

	// Verify 1: pane's `cwd` was assigned as a project dir.
	projFresh, _ := st.Get(ctx, proj.Ref())
	if !slices.Contains(domain.Strings(projFresh.Props["dirs"]), "/tmp/walk-api-dir") {
		t.Fatalf("expected /tmp/walk-api-dir in project dirs, got %+v", projFresh.Props["dirs"])
	}
	// Verify 2: task ref (`id`) was attached to the project.
	if len(a.lib.projectsForRecord(tk.Ref())) == 0 || a.lib.projectsForRecord(tk.Ref())[0].ID != proj.ID {
		t.Fatalf("expected task %s attached to %s, got %+v", tk.ID, proj.ID, a.lib.projectsForRecord(tk.Ref()))
	}
	// Verify 3: document's `body` was saved as a `context` item on the project.
	ctxs, _ := st.List(ctx, domain.Query{Kind: "context"})
	foundBody := false
	for _, cx := range ctxs {
		if cx.StringProp("projectId") == proj.ID && cx.StringProp("body") == "All routes return JSON" && cx.StringProp("sourceProp") == "body" {
			foundBody = true
			break
		}
	}
	if !foundBody {
		t.Fatalf("expected saved context item with document body on %s, got %+v", proj.ID, ctxs)
	}
}

func TestNewItemsInTUIInheritActiveProject(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	proj, _ := st.Create(ctx, "project", "proj-inh", map[string]any{"title": "Inherit Proj", "icon": "◈", "color": "cyan"})
	a.ui.activeProjectFilter = proj.ID
	a.refreshCacheIfNeeded()

	// 1. Insert a task via Tasks page helper under active project filter.
	tp, _ := a.hosted.page(pageTasks)
	a.insertTaskForPage(tp, page.InsertTask{Level: 1})
	a.refreshCacheIfNeeded()
	if len(a.ui.cache.tasks) != 1 {
		t.Fatalf("expected newly inserted task to inherit active project and remain visible, got %d tasks", len(a.ui.cache.tasks))
	}

	// 2. Quick-create a link via picker helper under active project filter.
	lnk, err := a.quickCreateRefRecord("link", "https://mabuchii.dev")
	if err != nil {
		t.Fatalf("quickCreateRefRecord link: %v", err)
	}
	a.refreshCacheIfNeeded()
	if projs := a.lib.projectsForRecord(lnk.Ref()); len(projs) != 1 || projs[0].ID != proj.ID {
		t.Fatalf("expected quick-created link to inherit %s, got %+v", proj.ID, projs)
	}
}
