package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func newLaneArchiveDispatcher(t *testing.T) (*Dispatcher, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return New(st, catalog.NewDefault(), nil, nil), st
}

func createTestLane(t *testing.T, st *store.Store, id, title, parentID, status string) domain.Record {
	t.Helper()
	props := map[string]any{"title": title, "laneStatus": status}
	if parentID != "" {
		props["parentId"] = parentID
	}
	rec, err := st.Create(context.Background(), "lane", id, props)
	if err != nil {
		t.Fatalf("create lane %s: %v", id, err)
	}
	return rec
}

func TestLaneArchiveFinishedAllTreesAndSingleUndo(t *testing.T) {
	ctx := context.Background()
	d, st := newLaneArchiveDispatcher(t)
	d.SetOwner(func() bool { return true })

	// Tree 1: fully merged (root + 2 sublanes) -> MUST be archived bottom-up.
	createTestLane(t, st, "m1-root", "Auth Migration", "", "merged")
	createTestLane(t, st, "m1-sub1", "OAuth Token", "m1-root", "merged")
	createTestLane(t, st, "m1-sub2", "Session Store", "m1-root", "merged")

	// Tree 2: single merged root -> MUST be archived in the SAME batch.
	createTestLane(t, st, "m2-root", "Docs Cleanup", "", "merged")

	// Tree 3: done-only -> MUST NOT be archived!
	createTestLane(t, st, "d-root", "Unmerged Feature", "", "done")
	createTestLane(t, st, "d-sub", "Unmerged Worker", "d-root", "done")

	// Tree 4: partial merge (1 child merged, 1 running, root running) -> MUST NOT be archived!
	createTestLane(t, st, "p-root", "Partial Workstream", "", "running")
	createTestLane(t, st, "p-sub1", "Landed Part", "p-root", "merged")
	createTestLane(t, st, "p-sub2", "In Flight Part", "p-root", "running")

	res, err := d.Execute(ctx, "lane.archive_finished", map[string]any{})
	if err != nil {
		t.Fatalf("lane.archive_finished: %v", err)
	}
	out, ok := res.Data.(LaneArchiveOutcome)
	if !ok {
		t.Fatalf("expected LaneArchiveOutcome, got %T", res.Data)
	}
	if out.ArchivedTrees != 2 || out.ArchivedLanes != 4 {
		t.Fatalf("outcome = %+v, want 2 trees / 4 lanes", out)
	}
	if !strings.Contains(res.Message, "Archived 2 merged lane trees (4 lanes)") {
		t.Fatalf("unexpected message: %q", res.Message)
	}
	// Verify bottom-up ordering inside Tree 1 (sublanes archived before root).
	rootIdx, sub1Idx, sub2Idx := -1, -1, -1
	for i, id := range out.ArchivedIDs {
		switch id {
		case "m1-root":
			rootIdx = i
		case "m1-sub1":
			sub1Idx = i
		case "m1-sub2":
			sub2Idx = i
		}
	}
	if sub1Idx < 0 || sub2Idx < 0 || rootIdx < 0 || sub1Idx > rootIdx || sub2Idx > rootIdx {
		t.Fatalf("expected bottom-up post-order in ArchivedIDs, got %v", out.ArchivedIDs)
	}

	// Verify merged trees are archived while done-only & partial trees stay active.
	for _, id := range []string{"m1-root", "m1-sub1", "m1-sub2", "m2-root"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || !rec.BoolProp("archived") {
			t.Errorf("lane %s should be archived, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
	for _, id := range []string{"d-root", "d-sub", "p-root", "p-sub1", "p-sub2"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Errorf("lane %s must stay active, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}

	// Running again with only done-only + partial trees remaining returns non-error with done count!
	res2, err := d.Execute(ctx, "lane.archive_finished", map[string]any{})
	if err != nil {
		t.Fatalf("second lane.archive_finished returned error: %v", err)
	}
	if !strings.Contains(res2.Message, "No fully merged lane trees to archive (1 done tree still unmerged)") {
		t.Fatalf("unexpected zero-ready message: %q", res2.Message)
	}

	// Single Undo restores ALL 4 archived lanes atomically!
	undoMsg, err := st.Undo(ctx)
	if err != nil {
		t.Fatalf("Undo failed: %v", err)
	}
	if undoMsg == "" {
		t.Fatal("expected non-empty undo message")
	}
	for _, id := range []string{"m1-root", "m1-sub1", "m1-sub2", "m2-root"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Errorf("lane %s should be restored after single Undo, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
}

func TestLaneArchiveFinishedByIDRejectsUnmergedBlockersAndSupportsIncludeCancelled(t *testing.T) {
	ctx := context.Background()
	d, st := newLaneArchiveDispatcher(t)

	createTestLane(t, st, "root-a", "Release Pipeline", "", "merged")
	createTestLane(t, st, "sub-ok", "Build Step", "root-a", "merged")
	createTestLane(t, st, "sub-done", "Docs Step", "root-a", "done")

	// Targeted archive rejects unmerged blocker with human-readable title + status.
	_, err := d.Execute(ctx, "lane.archive_finished", map[string]any{"id": "root-a"})
	if err == nil {
		t.Fatal("expected error when archiving tree with done blocker")
	}
	if !strings.Contains(err.Error(), "Release Pipeline") || !strings.Contains(err.Error(), "Docs Step [done]") {
		t.Fatalf("error should name root and blocker title/status, got: %v", err)
	}

	// Cancelled sublane is rejected under default strict policy, accepted with includeCancelled=true.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "lane", ID: "sub-done"}, "laneStatus", "cancelled"); err != nil {
		t.Fatalf("set cancelled: %v", err)
	}
	if _, err := d.Execute(ctx, "lane.archive_finished", map[string]any{"id": "root-a"}); err == nil {
		t.Fatal("expected strict policy to reject cancelled sublane")
	}
	res, err := d.Execute(ctx, "lane.archive_finished", map[string]any{"id": "root-a", "includeCancelled": true})
	if err != nil {
		t.Fatalf("includeCancelled=true failed: %v", err)
	}
	out := res.Data.(LaneArchiveOutcome)
	if out.ArchivedTrees != 1 || out.ArchivedLanes != 3 {
		t.Fatalf("outcome = %+v, want 1 tree / 3 lanes", out)
	}
}
