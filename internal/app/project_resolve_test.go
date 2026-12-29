package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/render"
)

func TestProjectResolverOrderInheritanceAndCycles(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	pOwn, _ := st.Create(ctx, "project", "proj-own", map[string]any{"title": "Own Project", "color": "cyan"})
	pRel, _ := st.Create(ctx, "project", "proj-rel", map[string]any{"title": "Rel Project", "color": "violet"})
	pGrand, _ := st.Create(ctx, "project", "proj-grand", map[string]any{"title": "Grand Project", "color": "emerald"})

	// 1. Own projectId takes precedence over in_project relation.
	tOwn, _ := st.Create(ctx, "task", "t-own", map[string]any{"title": "Own Task", "projectId": pOwn.ID})
	_, _ = st.Relate(ctx, tOwn.Ref(), "in_project", pRel.Ref(), nil)

	// 2. in_project relation when no projectId prop.
	tRel, _ := st.Create(ctx, "task", "t-rel", map[string]any{"title": "Rel Task"})
	_, _ = st.Relate(ctx, tRel.Ref(), "in_project", pRel.Ref(), nil)

	// 3. Grandparent inheritance via parentId (depth 2, no projectId copied onto child/grandchild).
	tGrand, _ := st.Create(ctx, "task", "t-grand", map[string]any{"title": "Grand Task", "projectId": pGrand.ID})
	tParent, _ := st.Create(ctx, "task", "t-parent", map[string]any{"title": "Parent Task", "parentId": tGrand.ID})
	tChild, _ := st.Create(ctx, "task", "t-child", map[string]any{"title": "Child Task", "parentId": tParent.ID})

	// 4. Task inheritance: a pane linked to tChild inherits pGrand through tChild -> tParent -> tGrand.
	paneTask, _ := st.Create(ctx, "pane", "pane-via-task", map[string]any{"title": "Task Pane", "taskId": tChild.ID})

	// 5. Pane inheritance: a turn belonging to paneTask inherits pGrand through pane -> task -> grandparent.
	turnPane, _ := st.Create(ctx, "turn", "turn-via-pane", map[string]any{"title": "Turn", "paneId": paneTask.ID})

	// 6. Live pane without projectId on mux info resolves through stored pane record.
	_, _ = st.Create(ctx, "pane", "pane-live-stored", map[string]any{"title": "Stored Live Pane", "projectId": pRel.ID})
	liveOnlyRec := paneToRecord(mux.PaneInfo{ID: "pane-live-stored", Title: "Stored Live Pane"})

	// 7. Cycle in parentId must terminate cleanly as unassigned.
	tCycA, _ := st.Create(ctx, "task", "t-cyc-a", map[string]any{"title": "Cycle A", "parentId": "t-cyc-b"})
	_, _ = st.Create(ctx, "task", "t-cyc-b", map[string]any{"title": "Cycle B", "parentId": "t-cyc-a"})

	// 8. Completely unassigned task.
	tNone, _ := st.Create(ctx, "task", "t-none", map[string]any{"title": "Orphan Task"})

	a.refreshCacheIfNeeded()
	snap := newPageSnapshot(a)
	pal := render.DefaultPalette()

	cases := []struct {
		name      string
		rec       domain.Record
		wantTitle string
		wantColor string
		inherited bool
		assigned  bool
	}{
		{"own projectId", tOwn, "Own Project", "cyan", false, true},
		{"in_project relation", tRel, "Rel Project", "violet", false, true},
		{"grandparent", tChild, "Grand Project", "emerald", true, true},
		{"via task", paneTask, "Grand Project", "emerald", true, true},
		{"via pane", turnPane, "Grand Project", "emerald", true, true},
		{"live pane via stored", liveOnlyRec, "Rel Project", "violet", false, true},
		{"cycle", tCycA, "NO PROJECT", "", false, false},
		{"none", tNone, "NO PROJECT", "", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := snap.ProjectMark(tc.rec)
			if got.Assigned != tc.assigned || got.Inherited != tc.inherited || got.Title != tc.wantTitle {
				t.Fatalf("ProjectMark(%s) = %+v, want title=%q inherited=%v assigned=%v", tc.rec.ID, got, tc.wantTitle, tc.inherited, tc.assigned)
			}
			wantCol := pal.NoProject
			if tc.assigned {
				wantCol = pal.SemanticColor(tc.wantColor)
			}
			if got.Color != wantCol {
				t.Fatalf("ProjectMark(%s).Color = %v, want %v", tc.rec.ID, got.Color, wantCol)
			}
		})
	}

	// Verify caching refreshes when data version changes (parent reassigned to a new project).
	_, _ = st.SetProperty(ctx, tParent.Ref(), "projectId", pOwn.ID)
	a.refreshCacheIfNeeded()
	if got := snap.ProjectMark(tChild); got.Title != "Own Project" || !got.Inherited || !got.Assigned {
		t.Fatalf("after parent reassignment, ProjectMark(tChild) = %+v, want Own Project (inherited)", got)
	}
	if freshChild, err := st.Get(ctx, tChild.Ref()); err != nil || freshChild.StringProp("projectId") != "" {
		t.Fatalf("subtask projectId must remain empty on read, got %q (err=%v)", freshChild.StringProp("projectId"), err)
	}
}
