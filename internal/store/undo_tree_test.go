package store

import (
	"context"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestUndoTreeBranchingPreservesPriorRedoBranch(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	task, err := st.Create(ctx, "task", "task-tree-1", map[string]any{"title": "Start", "status": "todo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "V1"); err != nil {
		t.Fatalf("edit v1: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "V2"); err != nil {
		t.Fatalf("edit v2: %v", err)
	}

	// Undo once back to V1, then make a new edit -> must fork instead of discarding V2!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "Branch B"); err != nil {
		t.Fatalf("edit branch b: %v", err)
	}

	tree, err := st.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("UndoTree: %v", err)
	}
	if len(tree.Nodes) != 4 {
		t.Fatalf("nodes = %d, want 4 (Create, V1, V2, Branch B)", len(tree.Nodes))
	}
	if tree.ForkCount != 1 {
		t.Fatalf("ForkCount = %d, want 1", tree.ForkCount)
	}
	if tree.BranchCount != 2 {
		t.Fatalf("BranchCount = %d, want 2", tree.BranchCount)
	}
	if tree.Depth != 3 {
		t.Fatalf("Depth = %d, want 3", tree.Depth)
	}

	// Undo back to V1, then Redo -> must follow active child ("Branch B")!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo to fork: %v", err)
	}
	got, _ := st.Get(ctx, task.Ref())
	if got.Title() != "V1" {
		t.Fatalf("at fork title = %q, want V1", got.Title())
	}
	if _, err := st.Redo(ctx); err != nil {
		t.Fatalf("redo active child: %v", err)
	}
	got, _ = st.Get(ctx, task.Ref())
	if got.Title() != "Branch B" {
		t.Fatalf("after redo title = %q, want Branch B", got.Title())
	}
	if _, err := st.Redo(ctx); err == nil {
		t.Fatalf("expected error redoing at branch tip")
	}
}

func TestUndoGotoWalksBackwardForwardAndAcrossBranchesViaLCA(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	task, err := st.Create(ctx, "task", "task-lca-1", map[string]any{"title": "Base", "priority": "low"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "title", "A1"); err != nil {
		t.Fatalf("A1: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "priority", "high"); err != nil {
		t.Fatalf("A2: %v", err)
	}
	treeA, _ := st.UndoTree(ctx, 50)
	nodeA2 := treeA.CurrentID
	nodeBase := treeA.Nodes[0].ID

	// Undo 2 steps back to Base, then build Branch B (B1 -> B2).
	if _, err := st.UndoGoto(ctx, nodeBase); err != nil {
		t.Fatalf("UndoGoto base: %v", err)
	}
	got, _ := st.Get(ctx, task.Ref())
	if got.Title() != "Base" || got.StringProp("priority") != "low" {
		t.Fatalf("at Base got title=%q priority=%q", got.Title(), got.StringProp("priority"))
	}

	if _, err := st.SetProperty(ctx, task.Ref(), "title", "B1"); err != nil {
		t.Fatalf("B1: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "priority", "urgent"); err != nil {
		t.Fatalf("B2: %v", err)
	}
	treeB, _ := st.UndoTree(ctx, 50)
	nodeB2 := treeB.CurrentID

	// Verify distances from B2 to A2: 2 undos up to Base + 2 redos down to A2.
	var a2Node domain.UndoNode
	for _, n := range treeB.Nodes {
		if n.ID == nodeA2 {
			a2Node = n
		}
	}
	if a2Node.StepsUp != 2 || a2Node.StepsDown != 2 {
		t.Fatalf("distance B2->A2 = up:%d down:%d, want up:2 down:2", a2Node.StepsUp, a2Node.StepsDown)
	}

	// Cross-branch jump straight from B2 to A2!
	if _, err := st.UndoGoto(ctx, nodeA2); err != nil {
		t.Fatalf("UndoGoto A2: %v", err)
	}
	got, _ = st.Get(ctx, task.Ref())
	if got.Title() != "A1" || got.StringProp("priority") != "high" {
		t.Fatalf("after jump to A2 got title=%q priority=%q, want A1/high", got.Title(), got.StringProp("priority"))
	}

	// Jump back across to B2!
	if _, err := st.UndoGoto(ctx, nodeB2); err != nil {
		t.Fatalf("UndoGoto B2: %v", err)
	}
	got, _ = st.Get(ctx, task.Ref())
	if got.Title() != "B1" || got.StringProp("priority") != "urgent" {
		t.Fatalf("after jump to B2 got title=%q priority=%q, want B1/urgent", got.Title(), got.StringProp("priority"))
	}

	// Walk all the way to root -> task disappears; Redo steps back down B branch!
	if _, err := st.UndoGoto(ctx, "root"); err != nil {
		t.Fatalf("UndoGoto root: %v", err)
	}
	if _, err := st.Get(ctx, task.Ref()); err == nil {
		t.Fatalf("expected task absent at root")
	}
	if _, err := st.Redo(ctx); err != nil {
		t.Fatalf("Redo from root: %v", err)
	}
	got, err = st.Get(ctx, task.Ref())
	if err != nil || got.Title() != "Base" {
		t.Fatalf("after Redo from root got %+v err=%v, want Base", got, err)
	}
}

func TestUndoRevertNodeAndApplyNodeSingleNodeCherryPick(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	task, err := st.Create(ctx, "task", "task-cherry-1", map[string]any{"title": "Initial", "priority": "low"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := st.SetProperty(ctx, task.Ref(), "priority", "high"); err != nil {
		t.Fatalf("set priority: %v", err)
	}
	t1, _ := st.UndoTree(ctx, 50)
	priorityNodeID := t1.CurrentID

	if _, err := st.SetProperty(ctx, task.Ref(), "title", "Keep This Title"); err != nil {
		t.Fatalf("set title: %v", err)
	}

	// Option 2: Undo JUST priorityNodeID without reverting "Keep This Title"!
	if _, err := st.UndoRevertNode(ctx, priorityNodeID); err != nil {
		t.Fatalf("UndoRevertNode: %v", err)
	}
	got, _ := st.Get(ctx, task.Ref())
	if got.StringProp("priority") != "low" || got.Title() != "Keep This Title" {
		t.Fatalf("after cherry-undo got priority=%q title=%q, want low / Keep This Title", got.StringProp("priority"), got.Title())
	}

	// The cherry-undo itself is recorded as a new child node, so Undo() undoes it!
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo cherry-revert: %v", err)
	}
	got, _ = st.Get(ctx, task.Ref())
	if got.StringProp("priority") != "high" || got.Title() != "Keep This Title" {
		t.Fatalf("after undoing cherry-revert got priority=%q title=%q, want high / Keep This Title", got.StringProp("priority"), got.Title())
	}

	// Re-apply priorityNodeID after setting priority to "med".
	if _, err := st.SetProperty(ctx, task.Ref(), "priority", "med"); err != nil {
		t.Fatalf("set med: %v", err)
	}
	if _, err := st.UndoApplyNode(ctx, priorityNodeID); err != nil {
		t.Fatalf("UndoApplyNode: %v", err)
	}
	got, _ = st.Get(ctx, task.Ref())
	if got.StringProp("priority") != "high" || got.Title() != "Keep This Title" {
		t.Fatalf("after cherry-apply got priority=%q title=%q, want high / Keep This Title", got.StringProp("priority"), got.Title())
	}
}

func TestUndoTreeBatchIsSingleNodeAndRedoesAtomically(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	l1, _ := st.Create(ctx, "lane", "b-leaf-1", map[string]any{"title": "Leaf 1"})
	l2, _ := st.Create(ctx, "lane", "b-leaf-2", map[string]any{"title": "Leaf 2"})
	l3, _ := st.Create(ctx, "lane", "b-root-1", map[string]any{"title": "Root 1"})
	refs := []domain.Ref{l1.Ref(), l2.Ref(), l3.Ref()}

	if _, err := st.ArchiveBatch(ctx, refs); err != nil {
		t.Fatalf("ArchiveBatch: %v", err)
	}
	tree, err := st.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("UndoTree: %v", err)
	}
	if len(tree.Nodes) != 4 {
		t.Fatalf("nodes = %d, want 4 (3 creates + 1 atomic batch node)", len(tree.Nodes))
	}
	if last := tree.Nodes[len(tree.Nodes)-1]; last.Kind != "batch" || last.BatchID == "" {
		t.Fatalf("last node = %+v, want kind=batch with batchID", last)
	}

	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("Undo batch: %v", err)
	}
	for _, ref := range refs {
		if rec, _ := st.Get(ctx, ref); rec.BoolProp("archived") {
			t.Fatalf("expected %s unarchived after batch Undo", ref)
		}
	}
	if _, err := st.Redo(ctx); err != nil {
		t.Fatalf("Redo batch: %v", err)
	}
	for _, ref := range refs {
		if rec, _ := st.Get(ctx, ref); !rec.BoolProp("archived") {
			t.Fatalf("expected %s re-archived after batch Redo", ref)
		}
	}
}

func TestUndoTreePersistsAcrossReopenAndLazyBootstraps(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "undo_tree.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	task, _ := st.Create(ctx, "task", "task-persist-1", map[string]any{"title": "Origin"})
	_, _ = st.SetProperty(ctx, task.Ref(), "title", "Alpha")
	tree1, _ := st.UndoTree(ctx, 50)
	alphaID := tree1.CurrentID
	_, _ = st.Undo(ctx)
	_, _ = st.SetProperty(ctx, task.Ref(), "title", "Beta")
	_ = st.Close()

	// Reopen and verify full branching tree survived restart!
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	tree2, err := st2.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("UndoTree after reopen: %v", err)
	}
	if len(tree2.Nodes) != 3 || tree2.ForkCount != 1 || tree2.BranchCount != 2 {
		t.Fatalf("reopened tree = nodes:%d forks:%d branches:%d, want 3/1/2", len(tree2.Nodes), tree2.ForkCount, tree2.BranchCount)
	}
	if _, err := st2.UndoGoto(ctx, alphaID); err != nil {
		t.Fatalf("UndoGoto across branch after reopen: %v", err)
	}
	got, _ := st2.Get(ctx, task.Ref())
	if got.Title() != "Alpha" {
		t.Fatalf("after reopen UndoGoto title = %q, want Alpha", got.Title())
	}

	// Simulate pre-existing DB with empty undo_nodes/undo_state -> lazy bootstrap from events!
	st2.mu.Lock()
	_, _ = st2.db.ExecContext(ctx, `DELETE FROM undo_nodes; DELETE FROM undo_state;`)
	st2.mu.Unlock()
	boot, err := st2.UndoTree(ctx, 50)
	if err != nil {
		t.Fatalf("lazy bootstrap UndoTree: %v", err)
	}
	if len(boot.Nodes) == 0 {
		t.Fatalf("expected lazy bootstrap to populate nodes from events")
	}
}
