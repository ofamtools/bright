package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestUndoTreeBranchingPreservesPriorRedoBranch(t *testing.T) {
	ctx := ByUser(context.Background())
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
	ctx := ByUser(context.Background())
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
	ctx := ByUser(context.Background())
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
	ctx := ByUser(context.Background())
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
	if len(boot.Nodes) != 3 || boot.ForkCount != 1 || boot.BranchCount != 2 || boot.CurrentID != alphaID {
		t.Fatalf("bootstrapped tree = nodes:%d forks:%d branches:%d at:%s, want 3/1/2 at %s", len(boot.Nodes), boot.ForkCount, boot.BranchCount, boot.CurrentID, alphaID)
	}
}

func dropUndoTree(t *testing.T, st *Store) {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, err := st.db.Exec(`DELETE FROM undo_nodes; DELETE FROM undo_state;`); err != nil {
		t.Fatal(err)
	}
}

func titleOf(t *testing.T, st *Store, ref domain.Ref) string {
	t.Helper()
	rec, err := st.Get(t.Context(), ref)
	if errors.Is(err, ErrNotFound) {
		return "(gone)"
	}
	if err != nil {
		t.Fatal(err)
	}
	return rec.Title()
}

// wantUndo presses u once for each title, and compares what the record is called then.
func wantUndo(t *testing.T, st *Store, ref domain.Ref, titles ...string) {
	t.Helper()
	for i, want := range titles {
		if msg, err := st.Undo(t.Context()); err != nil {
			t.Fatalf("undo %d: %v", i+1, err)
		} else if got := titleOf(t, st, ref); got != want {
			t.Fatalf("undo %d (%s): title = %q, want %q", i+1, msg, got, want)
		}
	}
}

func openWithTitles(t *testing.T, titles ...string) (*Store, domain.Ref) {
	t.Helper()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := ByUser(t.Context())
	task, err := st.Create(ctx, "task", "t1", map[string]any{"title": titles[0]})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range titles[1:] {
		if _, err := st.SetProperty(ctx, task.Ref(), "title", title); err != nil {
			t.Fatal(err)
		}
	}
	return st, task.Ref()
}

// lastSeq is the change that gave the record its title.
func lastSeq(t *testing.T, st *Store, ref domain.Ref) int64 {
	t.Helper()
	changes, err := st.ChangesOf(t.Context(), ref, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("ChangesOf = %v, %v", changes, err)
	}
	return changes[0].Seq
}

func TestUndoTreeOfAnOldHistoryLeavesOutWhatWasUndone(t *testing.T) {
	st, ref := openWithTitles(t, "Origin", "V1", "V2")
	wantUndo(t, st, ref, "V1", "Origin")
	if _, err := st.SetProperty(ByUser(t.Context()), ref, "title", "B1"); err != nil {
		t.Fatal(err)
	}
	dropUndoTree(t, st)
	tree, err := st.UndoTree(t.Context(), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Nodes) != 4 || tree.ForkCount != 1 || tree.BranchCount != 2 || tree.Depth != 2 {
		t.Fatalf("tree = nodes:%d forks:%d branches:%d depth:%d, want 4/1/2/2", len(tree.Nodes), tree.ForkCount, tree.BranchCount, tree.Depth)
	}
	wantUndo(t, st, ref, "Origin", "(gone)")
}

func TestUndoDoesNotComeToWhatWasTakenBack(t *testing.T) {
	for _, rebuilt := range []bool{false, true} { // the tree as it is kept, and made from the history
		t.Run(fmt.Sprintf("rebuilt=%v", rebuilt), func(t *testing.T) {
			ctx := ByUser(t.Context())
			st, ref := openWithTitles(t, "Origin", "V1", "V2")
			if err := st.TakeBack(ctx, ref, lastSeq(t, st, ref), map[string]any{"title": "V1"}); err != nil {
				t.Fatal(err)
			}
			if rebuilt {
				dropUndoTree(t, st)
			}
			wantUndo(t, st, ref, "Origin")
			for _, want := range []string{"V1", "V2"} {
				if _, err := st.Redo(ctx); err != nil || titleOf(t, st, ref) != want {
					t.Fatalf("redo: title = %q, %v, want %q", titleOf(t, st, ref), err, want)
				}
			}
			lastSeq(t, st, ref) // done again, so it stands again

			// An earlier change is taken back: only that one is stepped over.
			if _, err := st.SetProperty(ctx, ref, "priority", "high"); err != nil {
				t.Fatal(err)
			}
			changes, err := st.ChangesOf(ctx, ref, 2)
			if err != nil || len(changes) != 2 {
				t.Fatalf("ChangesOf = %v, %v", changes, err)
			}
			if err := st.TakeBack(ctx, ref, changes[1].Seq, map[string]any{"title": "V1"}); err != nil {
				t.Fatal(err)
			}
			if rebuilt {
				dropUndoTree(t, st)
			}
			wantUndo(t, st, ref, "V1", "Origin", "(gone)")
		})
	}
}

func TestUndoStepsOverADeleteThatWasTakenBack(t *testing.T) {
	ctx := ByUser(t.Context())
	st, ref := openWithTitles(t, "Origin", "V1")
	if err := st.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}
	tree, err := st.UndoTree(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UndoChangeSet(ctx, ref, tree.Nodes[len(tree.Nodes)-1].Seq); err != nil {
		t.Fatal(err)
	}
	wantUndo(t, st, ref, "Origin")
}

func TestSingleNodeOfARenameMovesTheRecord(t *testing.T) {
	for _, relink := range []bool{false, true} {
		t.Run(fmt.Sprintf("relink=%v", relink), func(t *testing.T) {
			ctx := t.Context()
			st, was := openWithTitles(t, "Origin")
			lane, err := st.Create(ctx, "lane", "l1", map[string]any{"title": "Lane", "taskId": was.ID})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.Relate(ctx, lane.Ref(), "about", was, nil); err != nil {
				t.Fatal(err)
			}
			now := domain.Ref{Kind: "task", ID: "t2"}
			if relink {
				_, err = st.Relink(ctx, was, now)
			} else {
				_, err = st.SetProperty(ctx, was, "id", now.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			tree, err := st.UndoTree(ctx, 50)
			if err != nil {
				t.Fatal(err)
			}
			rename := tree.CurrentID
			if _, err := st.SetProperty(ctx, now, "title", "Later"); err != nil {
				t.Fatal(err)
			}
			check := func(at, gone domain.Ref) {
				t.Helper()
				if a, b := titleOf(t, st, at), titleOf(t, st, gone); a != "Later" || b != "(gone)" {
					t.Fatalf("%s = %q, %s = %q, want one record with its later title", at, a, gone, b)
				}
				if rels, err := st.Related(ctx, at, "about"); err != nil || len(rels) != 1 {
					t.Fatalf("relations of %s = %v, %v", at, rels, err)
				}
				if rec, _ := st.Get(ctx, lane.Ref()); relink && rec.StringProp("taskId") != at.ID {
					t.Fatalf("taskId = %q, want %q", rec.StringProp("taskId"), at.ID)
				}
			}
			if _, err := st.UndoRevertNode(ctx, rename); err != nil {
				t.Fatal(err)
			}
			check(was, now)
			if _, err := st.UndoRevertNode(ctx, rename); !errors.Is(err, ErrNotFound) {
				t.Fatalf("second revert = %v, want ErrNotFound", err)
			}
			if _, err := st.UndoApplyNode(ctx, rename); err != nil {
				t.Fatal(err)
			}
			check(now, was)
		})
	}
}

func TestUndoTreeWindowDetachesMissingParentsAndIncludesOlderCurrent(t *testing.T) {
	ctx := t.Context()
	st, ref := openWithTitles(t, "0", "1", "2", "3", "4", "5", "6", "7")
	tree, err := st.UndoTree(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Nodes) != 3 || tree.Total != 8 || tree.Depth != 3 || tree.Nodes[0].ParentID != "" {
		t.Fatalf("window = %d of %d, depth %d, first parent %q", len(tree.Nodes), tree.Total, tree.Depth, tree.Nodes[0].ParentID)
	}
	wantUndo(t, st, ref, "6", "5", "4", "3", "2")
	if tree, err = st.UndoTree(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if len(tree.Nodes) != 4 || tree.Total != 8 {
		t.Fatalf("expected newest three plus older current, got %+v", tree)
	}
	first, last := tree.Nodes[0], tree.Nodes[3]
	if first.ID != tree.CurrentID || tree.Depth != 1 || len(first.Changes) == 0 || first.ActiveChildID != "" || tree.Nodes[1].ParentID != "" {
		t.Fatalf("where you are is not in the window: %+v", tree)
	}
	if last.StepsUp != 1 || last.StepsDown != 3 || last.OnActivePath {
		t.Fatalf("newest = up:%d down:%d active:%v, want 1/3/false", last.StepsUp, last.StepsDown, last.OnActivePath)
	}
}

func TestUndoRetentionTracksSettingAndRepairsRoot(t *testing.T) {
	ctx := ByUser(t.Context())
	st, ref := openWithTitles(t, "a")
	if st.UndoMaxNodes(ctx) != 500 {
		t.Fatal("missing default retention")
	}
	if _, err := st.Create(ctx, "setting", "store.undo_max_nodes", map[string]any{"value": 2}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"b", "c", "d"} {
		if _, err := st.SetProperty(ctx, ref, "title", title); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := st.UndoTree(ctx, 10)
	if err != nil || tree.Total != 2 || tree.RootActiveChildID != tree.Nodes[0].ID || tree.Depth != 2 {
		t.Fatalf("trimmed tree %+v, %v", tree, err)
	}
	wantUndo(t, st, ref, "c", "b")
	if _, err := st.Undo(ctx); err == nil {
		t.Fatal("walked past retention boundary")
	}
	if _, err := st.Redo(ctx); err != nil || titleOf(t, st, ref) != "c" {
		t.Fatalf("redo from new root: %v", err)
	}
	if _, err := st.SetProperty(ctx, undoMaxNodesRef, "value", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, ref, "title", "e"); err != nil {
		t.Fatal(err)
	}
	if tree, err := st.UndoTree(ctx, 10); err != nil || tree.Total <= 2 {
		t.Fatalf("unlimited tree %+v, %v", tree, err)
	}
}

func TestPruneProtectsOldCurrentAndClearPreservesAudit(t *testing.T) {
	ctx := t.Context()
	st, ref := openWithTitles(t, "a", "b", "c", "d", "e")
	wantUndo(t, st, ref, "d", "c", "b")
	before, err := st.Events(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := st.UndoTree(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	current := tree.CurrentID
	if n, err := st.PruneUndoTree(ctx, 2); err != nil || n != 3 {
		t.Fatalf("prune %d, %v", n, err)
	}
	// Read the stored links directly so the display window cannot mask a dangling link.
	at, nodes, err := st.loadUndoStateAndNodes(ctx)
	if err != nil || at != current || len(nodes) != 2 || nodes[at].ParentID != "" || nodes[at].ActiveChildID != "" || nodes[tree.Nodes[4].ID].ID == "" {
		t.Fatalf("survivors at %q: %+v, %v", at, nodes, err)
	}
	if n, err := st.PruneUndoTree(ctx, 0); err != nil || n != 2 {
		t.Fatalf("clear %d, %v", n, err)
	}
	if tree, err := st.UndoTree(ctx, 10); err != nil || tree.Total != 0 {
		t.Fatalf("clear replayed history %+v, %v", tree, err)
	}
	if after, err := st.Events(ctx, 100); err != nil || len(before) != len(after) || titleOf(t, st, ref) != "b" {
		t.Fatalf("changed audit or record: %d events, %v", len(after), err)
	}
	if _, err := st.SetProperty(ctx, ref, "title", "new"); err != nil {
		t.Fatal(err)
	}
	if tree, err := st.UndoTree(ctx, 10); err != nil || tree.Total != 1 || tree.RootActiveChildID != tree.CurrentID {
		t.Fatalf("new history %+v, %v", tree, err)
	}
}
