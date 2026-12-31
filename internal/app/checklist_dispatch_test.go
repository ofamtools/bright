package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
)

func TestChecklistDispatchOpensLaunchDialogWithTreeOrderedPreview(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.prompt_launch_picker"}, "value", true)

	cl, err := st.Create(ctx, "checklist", "cl-test", map[string]any{"title": "Checklists & Tasks", "states": []string{"open", "done"}})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := st.Create(ctx, "task", "t-parent", map[string]any{"title": "Root Item", "checklistId": cl.ID, "status": "open"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.Create(ctx, "task", "t-child", map[string]any{"title": "Child Item", "checklistId": cl.ID, "parentId": parent.ID, "status": "open"})
	if err != nil {
		t.Fatal(err)
	}
	// Even if checklist itemOrder places child before parent, tree walk MUST output parent before child.
	if err := st.SaveChecklistItemOrder(ctx, cl.ID, []string{child.ID, parent.ID}); err != nil {
		t.Fatal(err)
	}

	a.reloadCache()
	a.executeActionForTarget("checklist.dispatch_agent", nil, cl, true)
	if len(m.spawned) != 0 {
		t.Fatalf("checklist.dispatch_agent must open launch dialog before spawning, got %d spawned", len(m.spawned))
	}
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected Launch Dialog overlayForm, got %q", a.ui.overlay)
	}

	var buf bytes.Buffer
	a.RenderFrame(&buf)
	screen := buf.String()
	parentIdx := strings.Index(screen, "Root Item")
	childIdx := strings.Index(screen, "Child Item")
	if parentIdx < 0 || childIdx < 0 || parentIdx >= childIdx {
		t.Fatalf("expected tree-ordered preview with Root Item before Child Item (parent=%d child=%d):\n%s", parentIdx, childIdx, screen)
	}
}

func TestNewChecklistItemAppendsToBottomWithoutOrderProp(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	cl, err := st.Create(ctx, "checklist", "cl-order", map[string]any{"title": "Order Check", "states": []string{"open", "done"}})
	if err != nil {
		t.Fatal(err)
	}
	first, _ := st.Create(ctx, "task", "t-first", map[string]any{"title": "First", "checklistId": cl.ID, "status": "open"})
	second, _ := st.Create(ctx, "task", "t-second", map[string]any{"title": "Second", "checklistId": cl.ID, "status": "open"})

	a.switchPage(pageTasks)
	a.reloadCache()
	a.tell(pageTasks, tasks.OpenChecklist(cl.ID, second.ID))

	// Pressing `o` on the last item appends below it (bottom of its level), never to the top.
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	for _, r := range "Third" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.reloadCache()

	var titles []string
	for _, tk := range a.ui.taskTreeRecords() {
		if domain.TaskChecklistID(tk) == cl.ID {
			if _, hasOrder := tk.Props["order"]; hasOrder {
				t.Fatalf("task %s should not have persisted order prop: %+v", tk.ID, tk.Props)
			}
			titles = append(titles, tk.Title())
		}
	}
	want := []string{first.Title(), second.Title(), "Third"}
	if strings.Join(titles, ",") != strings.Join(want, ",") {
		t.Fatalf("checklist order = %v, want %v", titles, want)
	}

	// Verify deleting a parent task via page.Delete reparents its children cleanly (zero orphans).
	parentTask, _ := st.Create(ctx, "task", "t-del-parent", map[string]any{"title": "", "checklistId": cl.ID, "status": "open"})
	childTask, _ := st.Create(ctx, "task", "t-del-child", map[string]any{"title": "Kept child", "checklistId": cl.ID, "parentId": parentTask.ID, "level": 2, "status": "open"})
	a.deleteRecordForPage(parentTask.Ref())
	reparented, err := st.Get(ctx, childTask.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if reparented.StringProp("parentId") != "" || reparented.IntProp("level") != 1 {
		t.Fatalf("expected child reparented to root level 1, got parentId=%q level=%d", reparented.StringProp("parentId"), reparented.IntProp("level"))
	}
	_ = page.Show{}
}
