package app

import (
	"context"
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/show"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func TestPageReadsGraphCache(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	tk, err := st.Create(ctx, "task", "t-1", map[string]any{"title": "Task 1"})
	if err != nil {
		t.Fatal(err)
	}

	reads := newPageReads(st)
	if _, ok := reads.graph(tk.Ref(), 2); ok {
		t.Fatal("expected cache miss before setGraph")
	}

	g2 := page.Graph{Root: tk, Direct: []page.Neighbor{{Direction: "out", Edge: "tracks"}}}
	g1 := page.Graph{Root: tk}
	reads.setGraph(tk.Ref(), 2, g2)
	reads.setGraph(tk.Ref(), 1, g1)

	if got, ok := reads.graph(tk.Ref(), 2); !ok || len(got.Direct) != 1 {
		t.Fatalf("graph(depth=2) = (%+v, %v), want cached 1 direct", got, ok)
	}
	if got, ok := reads.graph(tk.Ref(), 1); !ok || len(got.Direct) != 0 {
		t.Fatalf("graph(depth=1) = (%+v, %v), want cached 0 direct", got, ok)
	}

	// Store mutation bumps epoch -> cache invalidates automatically.
	if _, err := st.SetProperty(ctx, tk.Ref(), "title", "Task 1 updated"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reads.graph(tk.Ref(), 2); ok {
		t.Fatal("expected cache miss after store epoch change")
	}

	// forget() clears cached graphs even within the same epoch.
	reads.setGraph(tk.Ref(), 2, g2)
	if _, ok := reads.graph(tk.Ref(), 2); !ok {
		t.Fatal("expected cache hit after setGraph")
	}
	reads.forget()
	if _, ok := reads.graph(tk.Ref(), 2); ok {
		t.Fatal("expected cache miss after forget()")
	}
}

func TestRecordFinderMultiQueryCache(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	if _, err := st.Create(ctx, "task", "t-1", map[string]any{"title": "Task 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "d-1", map[string]any{"title": "Doc 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "lane", "l-1", map[string]any{"title": "Lane 1"}); err != nil {
		t.Fatal(err)
	}

	var rf recordFinder
	window := st.NewWindow()
	if got := rf.find(window, "task", "", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("initial task find = %d, want 1", len(got))
	}
	if got := rf.find(window, "document", "", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("initial document find = %d, want 1", len(got))
	}
	if got := rf.find(window, "lane", "", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("initial lane find = %d, want 1", len(got))
	}
	if got := rf.find(window, "pr", "", domain.FilterModeSpec{}, false); len(got) != 0 {
		t.Fatalf("initial pr find = %d, want 0", len(got))
	}

	// Mutate store without calling forget(): all distinct cached keys must still serve cached
	// results (proving alternating kinds did not evict earlier entries).
	if _, err := st.Create(ctx, "task", "t-2", map[string]any{"title": "Task 2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "d-2", map[string]any{"title": "Doc 2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "pr", "pr-1", map[string]any{"title": "PR 1"}); err != nil {
		t.Fatal(err)
	}

	if got := rf.find(window, "task", "", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("cached task find = %d, want 1 (evicted by other kinds)", len(got))
	}
	if got := rf.find(window, "document", "", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("cached document find = %d, want 1 (evicted by other kinds)", len(got))
	}
	if got := rf.find(window, "pr", "", domain.FilterModeSpec{}, false); len(got) != 0 {
		t.Fatalf("cached empty pr find = %d, want 0 (empty result not cached)", len(got))
	}

	// Distinct search / archived keys are cached independently.
	if got := rf.find(window, "task", "Task 2", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("search query find = %d, want 1", len(got))
	}

	// forget() clears all cached queries.
	rf.forget()
	if got := rf.find(window, "task", "", domain.FilterModeSpec{}, false); len(got) != 2 {
		t.Fatalf("post-forget task find = %d, want 2", len(got))
	}
	if got := rf.find(window, "document", "", domain.FilterModeSpec{}, false); len(got) != 2 {
		t.Fatalf("post-forget document find = %d, want 2", len(got))
	}
	if got := rf.find(window, "pr", "", domain.FilterModeSpec{}, false); len(got) != 1 {
		t.Fatalf("post-forget pr find = %d, want 1", len(got))
	}
}

type countingShowSnapshot struct {
	page.Snapshot
	epoch     int64
	graphs    map[domain.Ref]page.Graph
	viewReads int
	schemaOps int
}

func (s *countingShowSnapshot) Epoch() int64                           { return s.epoch }
func (s *countingShowSnapshot) Version() int64                         { return 0 }
func (s *countingShowSnapshot) Flag(string, bool) bool                 { return true }
func (s *countingShowSnapshot) Style(string) (string, string)          { return "◆", "cyan" }
func (s *countingShowSnapshot) Label(ref domain.Ref) string            { return ref.ID }
func (s *countingShowSnapshot) Projects(domain.Ref) []domain.Record    { return nil }
func (s *countingShowSnapshot) Graph(ref domain.Ref, _ int) page.Graph { return s.graphs[ref] }
func (s *countingShowSnapshot) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{FocusIdx: -1}
}
func (s *countingShowSnapshot) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (s *countingShowSnapshot) Schemas() []domain.NounSchema {
	s.schemaOps++
	return []domain.NounSchema{{Kind: "task", Plural: "Tasks"}, {Kind: "document", Plural: "Documents"}}
}

func (s *countingShowSnapshot) Records(kind string) iter.Seq[domain.Record] {
	if kind == "view" {
		s.viewReads++
	}
	return slices.Values([]domain.Record(nil))
}

func TestShowPageReusesViewCacheAcrossRecords(t *testing.T) {
	t1 := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Task One"}}
	t2 := domain.Record{Kind: "task", ID: "t2", Props: map[string]any{"title": "Task Two"}}
	d1 := domain.Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "Doc One"}}

	snap := &countingShowSnapshot{
		epoch: 1,
		graphs: map[domain.Ref]page.Graph{
			t1.Ref(): {Root: t1},
			t2.Ref(): {Root: t2},
			d1.Ref(): {Root: d1},
		},
	}

	p := show.Spec().New()
	p.Do(page.OpenRecord{Ref: t1.Ref(), From: "tasks"}, snap)
	if snap.viewReads != 1 || snap.schemaOps != 1 {
		t.Fatalf("after 1st open: viewReads=%d schemaOps=%d, want 1, 1", snap.viewReads, snap.schemaOps)
	}

	// Opening other records in the same epoch reuses viewCache without re-scanning views or schemas.
	p.Do(page.OpenRecord{Ref: t2.Ref()}, snap)
	p.Do(page.OpenRecord{Ref: d1.Ref()}, snap)
	if snap.viewReads != 1 || snap.schemaOps != 1 {
		t.Fatalf("after 3 opens in same epoch: viewReads=%d schemaOps=%d, want 1, 1", snap.viewReads, snap.schemaOps)
	}

	// Epoch bump refreshes viewCache once.
	snap.epoch = 2
	p.Do(page.OpenRecord{Ref: t1.Ref()}, snap)
	if snap.viewReads != 2 || snap.schemaOps != 2 {
		t.Fatalf("after epoch bump: viewReads=%d schemaOps=%d, want 2, 2", snap.viewReads, snap.schemaOps)
	}
}
