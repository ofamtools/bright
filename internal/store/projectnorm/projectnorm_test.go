package projectnorm_test

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/store/projectnorm"
)

func TestPickWinnerPriorityOrder(t *testing.T) {
	bright := domain.Record{Kind: "project", ID: "proj-bright", Props: map[string]any{"title": "Bright"}}
	videos := domain.Record{Kind: "project", ID: "proj-vid", Props: map[string]any{"title": "Video Ideas"}}
	otherA := domain.Record{Kind: "project", ID: "proj-alpha", Props: map[string]any{"title": "Alpha"}}
	otherZ := domain.Record{Kind: "project", ID: "proj-zeta", Props: map[string]any{"title": "Zeta"}}

	if got, ok := projectnorm.PickWinner([]domain.Record{otherZ, videos, bright}, otherZ.ID); !ok || got.ID != bright.ID {
		t.Fatalf("expected bright to beat video ideas and preferred, got %q", got.ID)
	}
	if got, ok := projectnorm.PickWinner([]domain.Record{otherA, videos, otherZ}, otherA.ID); !ok || got.ID != videos.ID {
		t.Fatalf("expected video ideas to beat non-priority projects, got %q", got.ID)
	}
	if got, ok := projectnorm.PickWinner([]domain.Record{otherA, otherZ}, otherZ.ID); !ok || got.ID != otherZ.ID {
		t.Fatalf("expected preferredID to win tie between non-priority projects, got %q", got.ID)
	}
	if got, ok := projectnorm.PickWinner([]domain.Record{otherZ, otherA}, ""); !ok || got.ID != otherA.ID {
		t.Fatalf("expected sorted ID fallback, got %q", got.ID)
	}
}

func TestNormalizeAllIdempotent(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	pBright, _ := st.Create(ctx, "project", "proj-bright", map[string]any{"title": "Bright"})
	pVideo, _ := st.Create(ctx, "project", "proj-video", map[string]any{"title": "Video Ideas"})
	pOther, _ := st.Create(ctx, "project", "proj-other", map[string]any{"title": "Other"})

	// Task with both Video Ideas and Bright -> Bright must win.
	tk1, _ := st.Create(ctx, "task", "t-both", map[string]any{"title": "Both", "projectId": pVideo.ID})
	_, _ = st.Relate(ctx, tk1.Ref(), "in_project", pVideo.Ref(), nil)
	_, _ = st.Relate(ctx, tk1.Ref(), "in_project", pBright.Ref(), nil)

	// Checklist item with Other and Video Ideas -> Video Ideas must win and backfill props.projectId.
	ci1, _ := st.Create(ctx, "checklist_item", "ci-both", map[string]any{"title": "Item"})
	_, _ = st.Relate(ctx, ci1.Ref(), "in_project", pOther.Ref(), nil)
	_, _ = st.Relate(ctx, ci1.Ref(), "in_project", pVideo.Ref(), nil)

	changed, err := projectnorm.NormalizeAll(ctx, st)
	if err != nil {
		t.Fatalf("NormalizeAll: %v", err)
	}
	if changed != 2 {
		t.Fatalf("NormalizeAll changed=%d, want 2", changed)
	}

	gotTk, _ := st.Get(ctx, tk1.Ref())
	if gotTk.StringProp("projectId") != pBright.ID {
		t.Fatalf("t-both projectId=%q, want %q", gotTk.StringProp("projectId"), pBright.ID)
	}
	if rels, _ := st.Related(ctx, tk1.Ref(), "in_project"); len(rels) != 1 || rels[0].To != pBright.Ref() {
		t.Fatalf("t-both in_project rels=%+v, want only %s", rels, pBright.Ref())
	}

	gotCI, _ := st.Get(ctx, ci1.Ref())
	if gotCI.StringProp("projectId") != pVideo.ID {
		t.Fatalf("ci-both projectId=%q, want %q", gotCI.StringProp("projectId"), pVideo.ID)
	}
	if rels, _ := st.Related(ctx, ci1.Ref(), "in_project"); len(rels) != 1 || rels[0].To != pVideo.Ref() {
		t.Fatalf("ci-both in_project rels=%+v, want only %s", rels, pVideo.Ref())
	}

	// Second run must be a no-op (idempotent).
	again, err := projectnorm.NormalizeAll(ctx, st)
	if err != nil || again != 0 {
		t.Fatalf("second NormalizeAll = (%d, %v), want (0, nil)", again, err)
	}
}

// A seeded store mirrors props.projectId as a projectId edge. That edge is no second project.
func TestNormalizeAllKeepsTheMirroredEdgeOfASeededStore(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := projectnorm.NormalizeAll(ctx, st); err != nil { // whatever the seeds hold
		t.Fatalf("NormalizeAll of the seeds: %v", err)
	}
	win, _ := st.Upsert(ctx, "project", "proj-bright", map[string]any{"title": "Bright"})
	other, _ := st.Create(ctx, "project", "proj-other", map[string]any{"title": "Other"})

	var recs []domain.Record
	for _, kind := range []string{"task", "checklist_item"} {
		good, _ := st.Create(ctx, kind, kind+"-good", map[string]any{"title": "Good", "projectId": win.ID})
		_, _ = st.Relate(ctx, good.Ref(), "in_project", win.Ref(), nil)
		both, _ := st.Create(ctx, kind, kind+"-both", map[string]any{"title": "Both", "projectId": other.ID})
		_, _ = st.Relate(ctx, both.Ref(), "in_project", other.Ref(), nil)
		_, _ = st.Relate(ctx, both.Ref(), "in_project", win.Ref(), nil)
		recs = append(recs, good, both)
	}
	for run, want := range []int{2, 0} { // only those in two projects, and only once
		if n, err := projectnorm.NormalizeAll(ctx, st); err != nil || n != want {
			t.Fatalf("run %d changed %d (%v), want %d", run+1, n, err, want)
		}
	}
	for _, rec := range recs {
		for _, edge := range []string{"in_project", "projectId"} {
			if rels, _ := st.Related(ctx, rec.Ref(), edge); len(rels) != 1 || rels[0].To != win.Ref() {
				t.Errorf("%s %s edges = %+v, want only %s", rec.Ref(), edge, rels, win.Ref())
			}
		}
	}
}
