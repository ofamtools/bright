package app

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/app/turncache"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

func TestDataCacheWindowBackedReadsAndOptimisticUpdates(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	proj, err := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.Create(ctx, "task", "task-1", map[string]any{"title": "Fix RAM", "projectId": proj.ID, "marked": true})
	if err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	a.refreshCacheIfNeeded()

	if got := a.ui.lists().markedRecords(); got != 1 {
		t.Fatalf("markedRecords = %d, want 1", got)
	}
	if rec, ok := a.ui.loaded(tk.Ref()); !ok || rec.Title() != "Fix RAM" {
		t.Fatalf("ui.loaded(task-1) = (%v, %v), want Fix RAM", rec, ok)
	}
	if projs := a.lib.projectsForRecord(tk.Ref()); len(projs) != 1 || projs[0].ID != proj.ID {
		t.Fatalf("projectsForRecord(task-1) = %+v, want [proj-1]", projs)
	}

	// Patch task and verify recordsVersion moves and cache reflects the update.
	vBefore := a.recordsVersion("task")
	if _, err := st.Patch(ctx, tk.Ref(), map[string]any{"title": "Fix RAM Fast", "marked": false}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	if got := a.ui.lists().markedRecords(); got != 0 {
		t.Fatalf("markedRecords after unmark = %d, want 0", got)
	}
	if rec, ok := a.ui.loaded(tk.Ref()); !ok || rec.Title() != "Fix RAM Fast" {
		t.Fatalf("ui.loaded after patch = (%v, %v), want Fix RAM Fast", rec, ok)
	}
	vAfter := a.recordsVersion("task")
	if vAfter == vBefore {
		t.Fatalf("recordsVersion(task) did not advance after patch (%d)", vAfter)
	}
	// Repeating recordsVersion without changes stays constant.
	if vAgain := a.recordsVersion("task"); vAgain != vAfter {
		t.Fatalf("recordsVersion(task) changed without data change: %d -> %d", vAfter, vAgain)
	}
}

func TestRecordFinderReusesDataCacheAndBoundsEntries(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Create(ctx, "lane", "lane-1", map[string]any{"title": "Alpha Lane"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "turn-1", map[string]any{
		"prompt": "hi", "response": "hello", "captureSource": "hook", "status": "done",
	}); err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	a.refreshCacheIfNeeded()

	// Unfiltered findRecords reuses dataCache without populating recordFinder.cache.
	lanes := a.search.findRecords("lane", "")
	if len(lanes) != 1 || lanes[0].ID != "lane-1" {
		t.Fatalf("findRecords(lane) = %+v, want [lane-1]", lanes)
	}
	turns := a.search.findRecords("turn", "")
	if len(turns) != 1 || turns[0].ID != "turn-1" {
		t.Fatalf("findRecords(turn) = %+v, want [turn-1]", turns)
	}
	if a.found.size() != 0 {
		t.Fatalf("expected recordFinder.cache to stay empty when reusing dataCache, got %d entries", a.found.size())
	}

	// Filtered queries are bounded by maxEntries.
	mode := a.search.filterModeFor("lane")
	for i := range 20 {
		_ = a.found.findBounded(a.lib.shown(), "lane", strings.Repeat("a", i+1), mode, false, 8)
	}
	if a.found.size() > 8 {
		t.Fatalf("recordFinder.cache exceeded maxEntries=8: got %d", a.found.size())
	}
}

func TestTurnTextsNoMutationAliasingAndBoundedPlainCache(t *testing.T) {
	texts := turncache.New(nil, 4096, func() {})
	texts.SetLimits(4096, 64)

	multi := domain.JoinAnswers("First thought.", "Final answer.")
	rawTurn := domain.Record{
		ID:        "t-1",
		Kind:      "turn",
		UpdatedAt: time.Now().UTC(),
		Epoch:     1,
		Props: map[string]any{
			"status":        "done",
			"captureSource": "hook",
			"prompt":        "Question?",
			"response":      multi,
		},
	}

	got1 := texts.Shown([]domain.Record{rawTurn})
	if got1[0].StringProp("response") != "Final answer." {
		t.Fatalf("shown response = %q, want Final answer.", got1[0].StringProp("response"))
	}
	// Stored record's Props must NEVER be mutated by turnTexts display transforms.
	if rawTurn.StringProp("response") != multi {
		t.Fatalf("rawTurn.Props mutated: got %q, want %q", rawTurn.StringProp("response"), multi)
	}
	// Second call with identical turn hits shownCache and returns identical display record.
	got2 := texts.Shown([]domain.Record{rawTurn})
	if got2[0].StringProp("response") != "Final answer." {
		t.Fatalf("memoized shown response = %q, want Final answer.", got2[0].StringProp("response"))
	}

	// Screen answer without terminal chrome stores zero cleaned bytes in plain cache.
	cleanScreen := domain.Record{
		ID:   "t-clean",
		Kind: "turn",
		Props: map[string]any{
			"status":   "done",
			"response": "Plain answer line",
		},
	}
	if out, changed := texts.ScreenAnswer(cleanScreen); changed || out != "Plain answer line" {
		t.Fatalf("clean screenAnswer = (%q, %v), want unchanged", out, changed)
	}
	if texts.PlainBytes() != 0 {
		t.Fatalf("plainBytes for unchanged screen answer = %d, want 0", texts.PlainBytes())
	}

	// Screen answers with chrome respect plainLimit byte cap.
	for _, id := range []string{"s-1", "s-2", "s-3"} {
		rec := domain.Record{
			ID:   id,
			Kind: "turn",
			Props: map[string]any{
				"status":   "done",
				"response": "────────\n" + strings.Repeat("x", 40) + "\n────────",
			},
		}
		out, changed := texts.ScreenAnswer(rec)
		if !changed || out != strings.Repeat("x", 40) {
			t.Fatalf("screenAnswer(%s) = (%q, %v)", id, out, changed)
		}
	}
	if texts.PlainBytes() > 64 {
		t.Fatalf("plainBytes = %d exceeded limit 64", texts.PlainBytes())
	}
}

func TestClientSnapsPrune(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "snaps-prune-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "rpc")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	pushCh := make(chan []mux.PaneInfo, 8)
	cellsB64 := daemon.EncodeCells([]vt.Cell{{Rune: 'a', Width: 1}})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				dec, enc := json.NewDecoder(c), json.NewEncoder(c)
				for {
					var req struct {
						ID     uint64          `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if dec.Decode(&req) != nil {
						return
					}
					if req.Method == "subscribe" {
						for list := range pushCh {
							if enc.Encode(map[string]any{"event": "panes", "panes": list}) != nil {
								return
							}
						}
						return
					}
					var data any
					switch req.Method {
					case "mux.list":
						data = []mux.PaneInfo{}
					case "mux.subagents":
						data = []domain.Subagent{}
					case "mux.snapshot_cells":
						data = map[string]any{
							"cols":     1,
							"rows":     1,
							"epoch":    1,
							"cellsB64": cellsB64,
						}
					}
					if enc.Encode(map[string]any{"id": req.ID, "data": data}) != nil {
						return
					}
				}
			}(conn)
		}
	}()

	client, err := daemon.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(pushCh)
		_ = client.Detach()
	})

	const totalPanes = 200
	for i := range totalPanes {
		if _, err := client.SnapshotCells(fmt.Sprintf("pane-%d", i), nil); err != nil {
			t.Fatalf("SnapshotCells(pane-%d): %v", i, err)
		}
	}
	if got := client.SnapshotCacheLen(); got != totalPanes {
		t.Fatalf("SnapshotCacheLen after 200 panes = %d, want %d", got, totalPanes)
	}

	// Direct PrunePanes evicts all 197 dead pane snapshots.
	live := map[string]struct{}{
		"pane-0": {},
		"pane-1": {},
		"pane-2": {},
	}
	client.PrunePanes(live)
	if got := client.SnapshotCacheLen(); got != len(live) {
		t.Fatalf("SnapshotCacheLen after PrunePanes = %d, want %d", got, len(live))
	}

	// Subscriber "panes" push event evicts snapshots for panes dropped from daemon list.
	pushCh <- []mux.PaneInfo{{ID: "pane-0", Alive: true}}
	deadline := time.Now().Add(2 * time.Second)
	for client.SnapshotCacheLen() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := client.SnapshotCacheLen(); got != 1 {
		t.Fatalf("SnapshotCacheLen after subscriber panes push = %d, want 1", got)
	}

	// Empty "panes" push event (nil/omitted panes slice) evicts the final snapshot.
	pushCh <- nil
	deadline = time.Now().Add(2 * time.Second)
	for client.SnapshotCacheLen() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := client.SnapshotCacheLen(); got != 0 {
		t.Fatalf("SnapshotCacheLen after empty panes push = %d, want 0", got)
	}
}

func TestTermViewportPrune(t *testing.T) {
	tv := newTermViewportState()
	for i := range 200 {
		id := fmt.Sprintf("pane-%d", i)
		tv.setLastRect(id, render.Rect{X: 0, Y: 0, W: 80, H: 24})
		tv.setScroll(id, i+1)
		tv.setScrollMax(id, 500)
	}
	live := map[string]struct{}{
		"pane-3":  {},
		"pane-42": {},
		"pane-99": {},
	}
	tv.prune(live)
	if len(tv.lastRects) != 3 || len(tv.scrolls) != 3 || len(tv.scrollMax) != 3 {
		t.Fatalf("termViewportState maps not pruned: lastRects=%d scrolls=%d scrollMax=%d, want 3 each",
			len(tv.lastRects), len(tv.scrolls), len(tv.scrollMax))
	}
	for id := range live {
		if _, ok := tv.lastRect(id); !ok {
			t.Fatalf("live pane %s evicted from lastRects", id)
		}
		if off, maxOff := tv.scrollInfo(id); off == 0 || maxOff != 500 {
			t.Fatalf("live pane %s scroll state corrupted: (%d, %d)", id, off, maxOff)
		}
	}
	if _, ok := tv.lastRect("pane-0"); ok {
		t.Fatal("closed pane-0 still present in lastRects")
	}

	// pruneToPanes preserves inlineCopyID while clearing other closed panes.
	tv.setInlineCopyPane("pane-42")
	tv.pruneToPanes(nil)
	if len(tv.lastRects) != 1 || len(tv.scrolls) != 1 || len(tv.scrollMax) != 1 {
		t.Fatalf("expected inlineCopyID to survive pruneToPanes(nil), got %d/%d/%d",
			len(tv.lastRects), len(tv.scrolls), len(tv.scrollMax))
	}
	tv.setInlineCopyPane("")
	tv.pruneToPanes(nil)
	if tv.hasCachedPanes() {
		t.Fatalf("expected all maps empty after pruneToPanes(nil), got %d/%d/%d",
			len(tv.lastRects), len(tv.scrolls), len(tv.scrollMax))
	}
}

func TestDotViewCacheBoundsEntries(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	a := newTestAppWithStore(t, st)
	a.refreshCacheIfNeeded()

	// Default cache.dots_max_entries is 512.
	if got := a.ui.dotsCacheMaxEntries(); got != 512 {
		t.Fatalf("default dotsCacheMaxEntries = %d, want 512", got)
	}
	a.dotCache.look("steady")
	for i := range 2000 {
		ref := domain.Ref{Kind: "task", ID: fmt.Sprintf("t-%d", i)}
		a.dotCache.keepBounded(ref, keptDots{at: 1}, a.ui.dotsCacheMaxEntries())
	}
	if got := a.dotCache.size(); got > 512 {
		t.Fatalf("dotViewCache.byRef exceeded default cap 512 after 2000 refs: got %d", got)
	}
	if _, ok := a.dotCache.of(domain.Ref{Kind: "task", ID: "t-1999"}); !ok {
		t.Fatal("most recent ref t-1999 was unexpectedly evicted")
	}
	if _, ok := a.dotCache.of(domain.Ref{Kind: "task", ID: "t-0"}); ok {
		t.Fatal("oldest ref t-0 should have been evicted")
	}

	// Lowering setting cache.dots_max_entries is honored dynamically.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: dotsCacheMaxEntriesSetting}, map[string]any{"value": 64}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	if got := a.ui.dotsCacheMaxEntries(); got != 64 {
		t.Fatalf("configured dotsCacheMaxEntries = %d, want 64", got)
	}
	for i := range 2000 {
		ref := domain.Ref{Kind: "note", ID: fmt.Sprintf("n-%d", i)}
		a.dotCache.keepBounded(ref, keptDots{at: 2}, a.ui.dotsCacheMaxEntries())
	}
	if got := a.dotCache.size(); got > 64 {
		t.Fatalf("dotViewCache.byRef exceeded configured cap 64 after 2000 refs: got %d", got)
	}
}
