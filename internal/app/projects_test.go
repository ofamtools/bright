package app

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/page/tasks"
	"bright/internal/pipeline"
	"bright/internal/store"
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

func TestProjectAssignMultiSelectAndCreateFlow(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	p1, _ := st.Create(ctx, "project", "proj-alpha", map[string]any{"title": "Alpha", "icon": "✦", "color": "violet", "themeId": "obsidian"})
	p2, _ := st.Create(ctx, "project", "proj-beta", map[string]any{"title": "Beta", "icon": "⚡", "color": "emerald", "themeId": "emerald"})
	tk, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Build Projects"})
	a.refreshCacheIfNeeded()

	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))

	// Press '@' to open multi-select project picker for the focused task.
	sendKeys(a, "@")
	if a.ui.overlay != overlayForm || a.ui.form == nil || a.ui.form.dropdown == nil {
		t.Fatalf("expected multi-select project picker overlay after '@', got overlay=%q", a.ui.overlay)
	}

	// Toggle first two projects (Alpha & Beta) via Tab (insert-mode multi-select toggle),
	// then type a brand-new project name and press enter to create it, then enter to confirm.
	sendKeys(a, "tab", "down", "tab")
	a.ui.form.dropdown.filterBuffer().Set("Gamma")
	sendKeys(a, "enter") // creates + selects Gamma
	sendKeys(a, "enter") // confirms all 3 projects

	a.refreshCacheIfNeeded()
	assigned := a.projectsForRecord(tk.Ref())
	if len(assigned) != 3 {
		t.Fatalf("expected 3 assigned projects (Alpha, Beta, Gamma), got %d: %+v", len(assigned), assigned)
	}
	var titles []string
	for _, p := range assigned {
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
	if a.ui.overlay != overlayForm || a.ui.form == nil || a.ui.form.dropdown == nil {
		t.Fatalf("expected context attach picker after 'g c'")
	}
	a.ui.form.dropdown.filterBuffer().Set("Protocol")
	if a.ui.form.dropdown.itemCount() != 1 {
		t.Fatalf("expected filter 'Protocol' to narrow to 1 item, got %d", a.ui.form.dropdown.itemCount())
	}
	sendKeys(a, "tab", "enter")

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
	if !hasRef(a.artifactsForPaneOrTask("", t1.ID), lnk.Ref()) {
		t.Errorf("artifactsForPaneOrTask missing M:N link for Task Alpha")
	}

	// Open `g c` from the link itself (Show page) — should show BOTH projects & tasks pre-checked!
	a.openRecordShow(lnk.Ref())
	sendKeys(a, "g", "c")
	if a.ui.overlay != overlayForm || a.ui.form == nil || a.ui.form.dropdown == nil {
		t.Fatalf("expected reverse context picker from link Show page")
	}
	dd := a.ui.form.dropdown
	for _, wantRef := range []domain.Ref{p1.Ref(), t1.Ref(), t2.Ref()} {
		if !dd.isSelected(wantRef.String()) {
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
	_, _ = st.Relate(ctx, tIn.Ref(), "in_project", proj.Ref(), nil)
	_, _ = st.Relate(ctx, lIn.Ref(), "in_project", proj.Ref(), nil)
	a.refreshCacheIfNeeded()

	// Initially global theme is obsidian and both tasks/links are visible.
	if a.ui.cache.palette.Name != "obsidian" {
		t.Fatalf("initial palette = %q, want obsidian", a.ui.cache.palette.Name)
	}
	if len(a.ui.cache.tasks) != 2 || len(a.ui.cache.links) != 2 {
		t.Fatalf("expected 2 tasks & 2 links unfiltered, got %d/%d", len(a.ui.cache.tasks), len(a.ui.cache.links))
	}

	// Scope views to `proj-em` via `ui.filter_project`: filters tasks/links AND applies project's emerald theme!
	a.runAction("ui.filter_project", map[string]any{"project": proj.ID})
	a.refreshCacheIfNeeded()
	if len(a.ui.cache.tasks) != 1 || a.ui.cache.tasks[0].ID != tIn.ID {
		t.Fatalf("filtered tasks = %+v, want only %s", a.ui.cache.tasks, tIn.ID)
	}
	if len(a.ui.cache.links) != 1 || a.ui.cache.links[0].ID != lIn.ID {
		t.Fatalf("filtered links = %+v, want only %s", a.ui.cache.links, lIn.ID)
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
