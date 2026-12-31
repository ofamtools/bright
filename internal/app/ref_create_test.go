package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker/flow"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func newRefCreateTestApp(t *testing.T) (*App, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.refreshCacheIfNeeded()
	return a, st
}

func typeKeys(a *App, s string) {
	for _, r := range s {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
}

func TestRefPickersCreateAndAssignAcrossSurfaces(t *testing.T) {
	ctx := context.Background()
	a, st := newRefCreateTestApp(t)

	// 1. pane.assign_task: typing a non-matching name keeps Enter inert, while ctrl+s creates & assigns immediately
	paneRec, err := st.Create(ctx, "pane", "pane-assign-1", map[string]any{
		"title":     "Worker Pane",
		"harness":   "shell",
		"runStatus": "idle",
	})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}
	a.refreshCacheIfNeeded()
	a.executeActionForTarget("pane.assign_task", nil, paneRec, true)
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() {
		t.Fatalf("expected picker for pane.assign_task, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeKeys(a, "Ship Auth Flow")
	if got := a.filteredPickerItems(); len(got) != 0 {
		t.Fatalf("expected non-matching filter to stay clean (0 matches), got %+v", got)
	}
	// Enter on 0 matches must stay safe/inert
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected Enter on 0 matches to stay in picker")
	}
	// ctrl+s creates & assigns using the typed filter text
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})

	updatedPane, err := st.Get(ctx, paneRec.Ref())
	if err != nil {
		t.Fatalf("reload pane: %v", err)
	}
	assignedTaskID := updatedPane.StringProp("taskId")
	if assignedTaskID == "" {
		t.Fatalf("expected pane taskId assigned after ctrl+s create, got empty")
	}
	createdTask, err := st.Get(ctx, domain.Ref{Kind: "task", ID: assignedTaskID})
	if err != nil || createdTask.Title() != "Ship Auth Flow" {
		t.Fatalf("expected created task 'Ship Auth Flow', got rec=%+v err=%v", createdTask, err)
	}

	// With ui.picker_inline_crud on, n opens the whole form instead (unified_picker_form_test.go).
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: flow.Setting}, "value", false); err != nil {
		t.Fatalf("picker inline crud off: %v", err)
	}
	a.reloadCache()

	// 2. pane.assign_task: n (Normal mode) with empty filter opens title prompt, then creates & assigns
	a.executeActionForTarget("pane.assign_task", nil, updatedPane, true)
	a.HandleKeyForTest(keymap.Key{Name: "n", Rune: 'n'})
	if a.ui.overlay != overlayInput || !a.over.dialogOpen() {
		t.Fatalf("expected input dialog for Normal n create, got overlay=%q", a.ui.overlay)
	}
	typeKeys(a, "Prompted Task")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	updatedPane2, _ := st.Get(ctx, paneRec.Ref())
	promptedTask, err := st.Get(ctx, domain.Ref{Kind: "task", ID: updatedPane2.StringProp("taskId")})
	if err != nil || promptedTask.Title() != "Prompted Task" {
		t.Fatalf("expected pane reassigned to 'Prompted Task', got rec=%+v err=%v", promptedTask, err)
	}

	// 3. Relate To (g r): Noun -> type new title -> alt+n creates & advances straight to Level 3 Edge picker
	a.openRelatePicker(createdTask)
	pickFocused(a)                                       // Tasks
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'}) // the next list keeps normal mode
	typeKeys(a, "Followup Milestone")
	a.HandleKeyForTest(keymap.Key{Name: "alt+n"})
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() || !strings.Contains(dialogTitle(a), "Followup Milestone") {
		t.Fatalf("expected Level 3 Edge picker for 'Followup Milestone', got overlay=%q picker=%q", a.ui.overlay, dialogTitle(a))
	}
	pickFocused(a) // confirms default edge relates_to
	rels, err := st.Related(ctx, createdTask.Ref(), "")
	if err != nil {
		t.Fatalf("related: %v", err)
	}
	foundRel := false
	for _, rel := range rels {
		if rel.To.Kind == "task" {
			if target, err := st.Get(ctx, rel.To); err == nil && target.Title() == "Followup Milestone" {
				foundRel = true
				break
			}
		}
	}
	if !foundRel {
		t.Fatalf("expected relation to newly created 'Followup Milestone', got %+v", rels)
	}

	// 4. Feed prompt task picker: ctrl+s creates task & sets composer task
	a.openTaskPickerForFeed()
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeKeys(a, "Feed Created Task")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	if a.composer.Task() == "" {
		t.Fatalf("expected composer task set after ctrl+s create in Feed task picker")
	}
	if ft, err := st.Get(ctx, domain.Ref{Kind: "task", ID: a.composer.Task()}); err != nil || ft.Title() != "Feed Created Task" {
		t.Fatalf("expected composer task -> 'Feed Created Task', got %+v err=%v", ft, err)
	}

	// 5. Today add task picker: ctrl+s creates task & marks it for Today
	a.tell(pageToday, page.Command{Name: "add"})
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeKeys(a, "Today Created Task")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	tasks, _ := st.List(ctx, domain.Query{Kind: "task", Limit: 100})
	foundToday := false
	for _, tk := range tasks {
		if tk.Title() == "Today Created Task" && tk.StringProp("todayDate") == todayISO() {
			foundToday = true
			break
		}
	}
	if !foundToday {
		t.Fatalf("expected 'Today Created Task' created & marked for Today")
	}

	// 6. Record Edit Form PropRef dropdown (taskId on document): alt+n creates task & commits ref ID
	docRec, err := st.Create(ctx, "document", "doc-ref-1", map[string]any{
		"title": "Architecture Spec",
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	a.openRecordForm(docRec)
	fp, _ := formPage(a)
	taskFieldIdx := -1
	for i, fld := range fp.Fields() {
		if fld.Name == "taskId" {
			taskFieldIdx = i
			break
		}
	}
	if taskFieldIdx < 0 {
		t.Fatalf("expected taskId PropRef field on document form")
	}
	a.openFieldDropdown(taskFieldIdx, fp.Fields()[taskFieldIdx], false)
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeKeys(a, "Form Created Task")
	a.HandleKeyForTest(keymap.Key{Name: "alt+n"})
	for _, k := range []keymap.Key{{Name: ":", Rune: ':'}, {Name: "w", Rune: 'w'}, {Name: "!", Rune: '!'}, {Name: "enter"}} {
		a.HandleKeyForTest(k)
	}
	reloadedDoc, _ := st.Get(ctx, docRec.Ref())
	if reloadedDoc.StringProp("taskId") == "" {
		t.Fatalf("expected document.taskId committed after alt+n create in form dropdown")
	}
	if formTask, err := st.Get(ctx, domain.Ref{Kind: "task", ID: reloadedDoc.StringProp("taskId")}); err != nil || formTask.Title() != "Form Created Task" {
		t.Fatalf("expected document.taskId -> 'Form Created Task', got %+v err=%v", formTask, err)
	}

	// 7. pipeline.attach_step works even with 0 existing steps via ctrl+s create
	pipeRec, err := st.Create(ctx, "pipeline", "pipe-1", map[string]any{"title": "Release Pipe"})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	a.ui.cache.epoch = -1
	a.refreshCacheIfNeeded()
	a.openAttachStepPicker(pipeRec)
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected attach step picker to open even with 0 existing steps")
	}
	typeKeys(a, "Verify Build")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	steps := pipeline.LoadSteps(ctx, st, pipeRec)
	if len(steps) == 0 || steps[0].Name != "Verify Build" {
		t.Fatalf("expected newly created step 'Verify Build' attached to pipeline, got %+v", steps)
	}

	// 8. context.attach multi-select on document: ctrl+s chooses project/task, creates & selects, Enter saves
	a.openContextAttachPicker(reloadedDoc, true)
	if _, ok := dropdownPage(a); a.ui.overlay != overlayForm || !ok {
		t.Fatalf("expected context attach multi-select dropdown")
	}
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeKeys(a, "Brand New Project")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})
	// Opens 2-choice kind selector ("+ Create project: \"Brand New Project\"" first) -> Enter creates & selects it
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() {
		t.Fatalf("expected kind selector picker for multi-kind context.attach, got overlay=%q", a.ui.overlay)
	}
	pickFocused(a)
	// Now back in multi-select dropdown with the new project selected -> Enter confirms & attaches
	pickFocused(a)
	a.ui.cache.epoch = -1
	a.refreshCacheIfNeeded()
	projs := a.lib.projectsForRecord(reloadedDoc.Ref())
	foundProj := false
	for _, pr := range projs {
		if pr.Title() == "Brand New Project" {
			foundProj = true
			break
		}
	}
	if !foundProj {
		t.Fatalf("expected 'Brand New Project' created & attached via context.attach, got %+v", projs)
	}
}
