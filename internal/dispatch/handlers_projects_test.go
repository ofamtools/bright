package dispatch

import (
	"context"
	"slices"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/store"
)

func newProjectTestDispatcher(t *testing.T) (*Dispatcher, *store.Store) {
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

func TestProjectCRUDAndManyToManyAssignment(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	// Verify seeded `project` noun schema exposes icon, color, and themeId.
	nounRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "project"})
	if err != nil {
		t.Fatalf("project noun missing: %v", err)
	}
	sc := nounRec.NounSchema()
	for _, prop := range []string{"title", "icon", "color", "themeId", "status"} {
		if _, ok := sc.PropertySpec(prop); !ok {
			t.Errorf("project noun schema missing property %q", prop)
		}
	}

	// Create two projects with distinct icons, colors, and themes.
	rAlpha, err := disp.Execute(ctx, "project.create", map[string]any{
		"title":   "Alpha Core",
		"icon":    "✦",
		"color":   "violet",
		"themeId": "obsidian",
	})
	if err != nil {
		t.Fatalf("project.create alpha: %v", err)
	}
	alpha := rAlpha.Data.(domain.Record)

	rBeta, err := disp.Execute(ctx, "project.create", map[string]any{
		"title":   "Beta Perf",
		"icon":    "⚡",
		"color":   "emerald",
		"themeId": "emerald",
	})
	if err != nil {
		t.Fatalf("project.create beta: %v", err)
	}
	beta := rBeta.Data.(domain.Record)

	// Create a task and a link, then assign BOTH to BOTH projects (M:N).
	taskRec, _ := st.Create(ctx, "task", "task-mn-1", map[string]any{"title": "Ship M:N Projects"})
	linkRec, _ := st.Create(ctx, "link", "link-mn-1", map[string]any{"title": "Graph Spec", "url": "https://example.com/graph"})

	if _, err := disp.Execute(ctx, "project.assign", map[string]any{
		"kind":     "task",
		"id":       taskRec.ID,
		"projects": []string{alpha.ID, beta.ID},
	}); err != nil {
		t.Fatalf("project.assign task: %v", err)
	}
	if _, err := disp.Execute(ctx, "project.assign", map[string]any{
		"kind":     "link",
		"id":       linkRec.ID,
		"projects": alpha.Title() + "," + beta.Title(),
	}); err != nil {
		t.Fatalf("project.assign link: %v", err)
	}

	// Both projects report both items; kind filter narrows cleanly.
	for _, pid := range []string{alpha.ID, beta.ID} {
		res, err := disp.Execute(ctx, "project.items", map[string]any{"id": pid})
		if err != nil {
			t.Fatalf("project.items %s: %v", pid, err)
		}
		items := res.Data.([]domain.Record)
		if len(items) != 2 {
			t.Fatalf("project %s items = %d, want 2", pid, len(items))
		}
		resLinks, err := disp.Execute(ctx, "project.items", map[string]any{"id": pid, "kind": "link", "search": "Graph"})
		if err != nil {
			t.Fatalf("project.items filtered %s: %v", pid, err)
		}
		linkItems := resLinks.Data.([]domain.Record)
		if len(linkItems) != 1 || linkItems[0].ID != linkRec.ID {
			t.Fatalf("filtered links in %s = %+v, want [%s]", pid, linkItems, linkRec.ID)
		}
	}

	// Dots on the link reflect BOTH projects using each project's custom icon and color!
	dotRes, err := disp.Execute(ctx, "dot.list", map[string]any{"kind": "link", "id": linkRec.ID})
	if err != nil {
		t.Fatalf("dot.list link: %v", err)
	}
	dots := dotRes.Data.(map[string]any)["dots"].([]domain.DotSpec)
	byID := map[string]domain.DotSpec{}
	for _, d := range dots {
		if d.Kind == "project" {
			byID[d.Ref.ID] = d
		}
	}
	if byID[alpha.ID].Glyph != "✦" || byID[alpha.ID].Color != "violet" {
		t.Errorf("alpha dot = %+v, want glyph=✦ color=violet", byID[alpha.ID])
	}
	if byID[beta.ID].Glyph != "⚡" || byID[beta.ID].Color != "emerald" {
		t.Errorf("beta dot = %+v, want glyph=⚡ color=emerald", byID[beta.ID])
	}

	// Removing link from Alpha must leave its Beta membership intact.
	if _, err := disp.Execute(ctx, "project.assign", map[string]any{
		"kind":   "link",
		"id":     linkRec.ID,
		"remove": alpha.ID,
	}); err != nil {
		t.Fatalf("project.assign remove: %v", err)
	}
	alphaItems := mustProjectItems(t, disp, alpha.ID)
	betaItems := mustProjectItems(t, disp, beta.ID)
	if len(alphaItems) != 1 || alphaItems[0].Ref() != taskRec.Ref() {
		t.Fatalf("alpha items after remove = %+v, want only task", alphaItems)
	}
	if len(betaItems) != 2 {
		t.Fatalf("beta items after remove = %d, want 2", len(betaItems))
	}
}

func TestContextAttachManyToManyBothDirections(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	p1, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Proj One", "icon": "✦", "color": "cyan"})
	p2, _ := st.Create(ctx, "project", "proj-2", map[string]any{"title": "Proj Two", "icon": "⚡", "color": "amber"})
	t1, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Task One"})
	t2, _ := st.Create(ctx, "task", "task-2", map[string]any{"title": "Task Two"})
	l1, _ := st.Create(ctx, "link", "lnk-1", map[string]any{"title": "Shared Link", "url": "https://example.com"})
	d1, _ := st.Create(ctx, "document", "doc-1", map[string]any{"title": "Shared Doc", "path": "docs/shared.md"})

	// Attach l1 + d1 to task-1, and l1 to task-2 (M:N context -> tasks).
	if _, err := disp.Execute(ctx, "context.attach", map[string]any{
		"targetKind": "task",
		"targetId":   t1.ID,
		"items":      []string{l1.Ref().String(), d1.Ref().String()},
	}); err != nil {
		t.Fatalf("attach to t1: %v", err)
	}
	if _, err := disp.Execute(ctx, "context.attach", map[string]any{
		"targetKind": "task",
		"targetId":   t2.ID,
		"items":      []string{l1.Ref().String()},
	}); err != nil {
		t.Fatalf("attach to t2: %v", err)
	}

	// Verify l1 is linked to BOTH t1 and t2 simultaneously.
	l1Rels, _ := st.Related(ctx, l1.Ref(), "")
	var linkedTasks []string
	for _, r := range l1Rels {
		if r.From.Kind == "task" {
			linkedTasks = append(linkedTasks, r.From.ID)
		}
	}
	if !slices.Contains(linkedTasks, t1.ID) || !slices.Contains(linkedTasks, t2.ID) {
		t.Fatalf("l1 linked tasks = %v, want both %s and %s", linkedTasks, t1.ID, t2.ID)
	}

	// Reverse direction: from l1, attach it to BOTH projects + task-2 (detaching task-1).
	if _, err := disp.Execute(ctx, "context.attach", map[string]any{
		"targetKind": "link",
		"targetId":   l1.ID,
		"items":      []string{p1.Ref().String(), p2.Ref().String(), t2.Ref().String()},
	}); err != nil {
		t.Fatalf("reverse context.attach from l1: %v", err)
	}

	// Verify l1 is now in p1, p2, and t2 — and detached from t1, while d1 remains on t1.
	if len(mustProjectItems(t, disp, p1.ID)) != 1 || len(mustProjectItems(t, disp, p2.ID)) != 1 {
		t.Fatalf("expected l1 in both projects p1 and p2")
	}
	t1Rels, _ := st.Related(ctx, t1.Ref(), EdgeHasArtifact)
	if len(t1Rels) != 1 || t1Rels[0].To != d1.Ref() {
		t.Fatalf("t1 artifacts = %+v, want only d1", t1Rels)
	}
	t2Rels, _ := st.Related(ctx, t2.Ref(), EdgeHasArtifact)
	if len(t2Rels) != 1 || t2Rels[0].To != l1.Ref() {
		t.Fatalf("t2 artifacts = %+v, want l1", t2Rels)
	}
}

func mustProjectItems(t *testing.T, disp *Dispatcher, projID string) []domain.Record {
	t.Helper()
	res, err := disp.Execute(context.Background(), "project.items", map[string]any{"id": projID})
	if err != nil {
		t.Fatalf("project.items %s: %v", projID, err)
	}
	return res.Data.([]domain.Record)
}
