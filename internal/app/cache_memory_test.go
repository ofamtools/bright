package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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
	texts := newTurnTexts(nil, 4096, func() {})
	texts.setLimits(4096, 64)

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

	got1 := texts.shown([]domain.Record{rawTurn})
	if got1[0].StringProp("response") != "Final answer." {
		t.Fatalf("shown response = %q, want Final answer.", got1[0].StringProp("response"))
	}
	// Stored record's Props must NEVER be mutated by turnTexts display transforms.
	if rawTurn.StringProp("response") != multi {
		t.Fatalf("rawTurn.Props mutated: got %q, want %q", rawTurn.StringProp("response"), multi)
	}
	// Second call with identical turn hits shownCache and returns identical display record.
	got2 := texts.shown([]domain.Record{rawTurn})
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
	if out, changed := texts.screenAnswer(cleanScreen); changed || out != "Plain answer line" {
		t.Fatalf("clean screenAnswer = (%q, %v), want unchanged", out, changed)
	}
	if texts.plainBytes != 0 {
		t.Fatalf("plainBytes for unchanged screen answer = %d, want 0", texts.plainBytes)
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
		out, changed := texts.screenAnswer(rec)
		if !changed || out != strings.Repeat("x", 40) {
			t.Fatalf("screenAnswer(%s) = (%q, %v)", id, out, changed)
		}
	}
	if texts.plainBytes > 64 {
		t.Fatalf("plainBytes = %d exceeded limit 64", texts.plainBytes)
	}
}
