package dispatch

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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

	// Tasks keep at most 1 main project (first/priority winner = alpha) and sync props.projectId;
	// links remain M:N and appear in both projects.
	freshTask, _ := st.Get(ctx, taskRec.Ref())
	if freshTask.StringProp("projectId") != alpha.ID {
		t.Fatalf("task projectId = %q, want %q", freshTask.StringProp("projectId"), alpha.ID)
	}
	for _, tc := range []struct {
		pid  string
		want int
	}{{alpha.ID, 2}, {beta.ID, 1}} {
		res, err := disp.Execute(ctx, "project.items", map[string]any{"id": tc.pid})
		if err != nil {
			t.Fatalf("project.items %s: %v", tc.pid, err)
		}
		items := res.Data.([]domain.Record)
		if len(items) != tc.want {
			t.Fatalf("project %s items = %d, want %d", tc.pid, len(items), tc.want)
		}
		resLinks, err := disp.Execute(ctx, "project.items", map[string]any{"id": tc.pid, "kind": "link", "search": "Graph"})
		if err != nil {
			t.Fatalf("project.items filtered %s: %v", tc.pid, err)
		}
		linkItems := resLinks.Data.([]domain.Record)
		if len(linkItems) != 1 || linkItems[0].ID != linkRec.ID {
			t.Fatalf("filtered links in %s = %+v, want [%s]", tc.pid, linkItems, linkRec.ID)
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
	if len(betaItems) != 1 || betaItems[0].Ref() != linkRec.Ref() {
		t.Fatalf("beta items after remove = %+v, want only link", betaItems)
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

func TestTaskAssignAnythingBuiltInAndCustom(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	t1, _ := st.Create(ctx, "task", "task-u1", map[string]any{"title": "Primary Task"})
	t2, _ := st.Create(ctx, "task", "task-u2", map[string]any{"title": "Secondary Task"})

	// Define a brand-new custom noun and create records across built-in and custom kinds.
	if _, err := disp.Execute(ctx, "noun.define", map[string]any{"kind": "bookmark", "plural": "Bookmarks"}); err != nil {
		t.Fatalf("noun.define bookmark: %v", err)
	}
	bm, _ := st.Create(ctx, "bookmark", "bm-1", map[string]any{"title": "Custom Bookmark"})
	cmdRec, _ := st.Create(ctx, "command", "cmd-1", map[string]any{"title": "Run Tests", "command": "go test ./..."})
	paneRec, _ := st.Create(ctx, "pane", "pane-u1", map[string]any{"title": "Worker Pane"})

	// Assign custom noun to BOTH tasks M:N.
	if _, err := disp.Execute(ctx, "task.assign", map[string]any{
		"kind":  "bookmark",
		"id":    bm.ID,
		"tasks": []string{t1.ID, t2.Title()},
	}); err != nil {
		t.Fatalf("task.assign bookmark: %v", err)
	}
	// Assign command via --add and pane via --tasks.
	if _, err := disp.Execute(ctx, "task.assign", map[string]any{
		"kind": "command",
		"id":   cmdRec.ID,
		"add":  t1.ID,
	}); err != nil {
		t.Fatalf("task.assign command add: %v", err)
	}
	if _, err := disp.Execute(ctx, "task.assign", map[string]any{
		"kind":  "pane",
		"id":    paneRec.ID,
		"tasks": t1.ID,
	}); err != nil {
		t.Fatalf("task.assign pane: %v", err)
	}

	// Verify custom noun is linked to BOTH t1 and t2.
	bmRels, _ := st.Related(ctx, bm.Ref(), "")
	var bmTasks []string
	for _, rel := range bmRels {
		if rel.From.Kind == "task" {
			bmTasks = append(bmTasks, rel.From.ID)
		}
	}
	if !slices.Contains(bmTasks, t1.ID) || !slices.Contains(bmTasks, t2.ID) {
		t.Fatalf("bookmark tasks = %v, want both %s and %s", bmTasks, t1.ID, t2.ID)
	}

	// Verify command & pane got both relations and synced taskId.
	reloadedCmd, _ := st.Get(ctx, cmdRec.Ref())
	if reloadedCmd.StringProp("taskId") != t1.ID {
		t.Fatalf("command.taskId = %q, want %q", reloadedCmd.StringProp("taskId"), t1.ID)
	}
	reloadedPane, _ := st.Get(ctx, paneRec.Ref())
	if reloadedPane.StringProp("taskId") != t1.ID {
		t.Fatalf("pane.taskId = %q, want %q", reloadedPane.StringProp("taskId"), t1.ID)
	}

	// Detach bookmark from t1; t2 must remain linked.
	if _, err := disp.Execute(ctx, "task.assign", map[string]any{
		"kind":   "bookmark",
		"id":     bm.ID,
		"remove": t1.ID,
	}); err != nil {
		t.Fatalf("task.assign remove: %v", err)
	}
	bmRels, _ = st.Related(ctx, bm.Ref(), EdgeHasArtifact)
	if len(bmRels) != 1 || bmRels[0].From != t2.Ref() {
		t.Fatalf("bookmark rels after remove = %+v, want only t2", bmRels)
	}

	// Reverse direction from task side: sync arbitrary items onto t2.
	if _, err := disp.Execute(ctx, "task.assign", map[string]any{
		"kind":  "task",
		"id":    t2.ID,
		"items": []string{bm.Ref().String(), cmdRec.Ref().String()},
	}); err != nil {
		t.Fatalf("task.assign from task side: %v", err)
	}
	t2Rels, _ := st.Related(ctx, t2.Ref(), EdgeHasArtifact)
	var t2Items []domain.Ref
	for _, r := range t2Rels {
		t2Items = append(t2Items, r.To)
	}
	if !slices.Contains(t2Items, bm.Ref()) || !slices.Contains(t2Items, cmdRec.Ref()) {
		t.Fatalf("t2 items = %+v, want bm and cmd", t2Items)
	}
}

func TestProjectDirsAndPaneCwdInheritance(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	projRes, err := disp.Execute(ctx, "project.create", map[string]any{"title": "Workspace Proj"})
	if err != nil {
		t.Fatalf("project.create: %v", err)
	}
	proj := projRes.Data.(domain.Record)

	// 1. Explicitly assign a directory to the project via project.add_dir.
	dirRes, err := disp.Execute(ctx, "project.add_dir", map[string]any{
		"id":   proj.ID,
		"path": "/tmp/bright-proj-a",
	})
	if err != nil {
		t.Fatalf("project.add_dir: %v", err)
	}
	dirRec := dirRes.Data.(domain.Record)
	if dirRec.Kind != "dir" || dirRec.StringProp("path") != "/tmp/bright-proj-a" {
		t.Fatalf("unexpected dir record: %+v", dirRec)
	}
	projReloaded, _ := st.Get(ctx, proj.Ref())
	if projReloaded.StringProp("cwd") != "/tmp/bright-proj-a" {
		t.Fatalf("project.cwd = %q, want /tmp/bright-proj-a", projReloaded.StringProp("cwd"))
	}

	// 2. Assigning a pane with a different cwd inherits that cwd into the project's dirs.
	paneRec, _ := st.Create(ctx, "pane", "pane-dir-1", map[string]any{
		"title": "Backend Worker",
		"cwd":   "/tmp/bright-proj-b",
	})
	if _, err := disp.Execute(ctx, "project.assign", map[string]any{
		"kind": "pane",
		"id":   paneRec.ID,
		"add":  proj.ID,
	}); err != nil {
		t.Fatalf("project.assign pane: %v", err)
	}
	projReloaded, _ = st.Get(ctx, proj.Ref())
	dirs := domain.Strings(projReloaded.Props["dirs"])
	if !slices.Contains(dirs, "/tmp/bright-proj-a") || !slices.Contains(dirs, "/tmp/bright-proj-b") {
		t.Fatalf("project.dirs = %v, want both /tmp/bright-proj-a and /tmp/bright-proj-b", dirs)
	}

	// 3. Spawning a pane into a project with no cwd inherits the project's cwd.
	spawnRes, err := disp.Execute(ctx, "pane.spawn", map[string]any{
		"title":     "Inherited Cwd Pane",
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatalf("pane.spawn: %v", err)
	}
	spawned := spawnRes.Data.(domain.Record)
	if spawned.StringProp("cwd") != "/tmp/bright-proj-a" {
		t.Fatalf("spawned pane cwd = %q, want /tmp/bright-proj-a", spawned.StringProp("cwd"))
	}
	if spawned.StringProp("projectId") != proj.ID {
		t.Fatalf("spawned pane projectId = %q, want %q", spawned.StringProp("projectId"), proj.ID)
	}

	// 4. Opt-out setting project.inherit_pane_cwd=false prevents inheriting new pane cwds.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "project.inherit_pane_cwd"}, "value", false)
	pane2, _ := st.Create(ctx, "pane", "pane-dir-2", map[string]any{
		"title": "Opt-Out Pane",
		"cwd":   "/tmp/bright-proj-optout",
	})
	_, _ = disp.Execute(ctx, "project.assign", map[string]any{"kind": "pane", "id": pane2.ID, "add": proj.ID})
	projReloaded, _ = st.Get(ctx, proj.Ref())
	if slices.Contains(domain.Strings(projReloaded.Props["dirs"]), "/tmp/bright-proj-optout") {
		t.Fatalf("opt-out project.inherit_pane_cwd=false should not inherit /tmp/bright-proj-optout")
	}
}

func TestProjectInheritanceOnNewRecords(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	projRes, _ := disp.Execute(ctx, "project.create", map[string]any{"title": "Inherited Core"})
	proj := projRes.Data.(domain.Record)

	// Root task assigned to proj.
	tRes, err := disp.Execute(ctx, "task.create", map[string]any{
		"title":     "Parent Epic",
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatalf("task.create: %v", err)
	}
	parent := tRes.Data.(domain.Record)
	if parent.StringProp("projectId") != proj.ID {
		t.Fatalf("parent.projectId = %q, want %q", parent.StringProp("projectId"), proj.ID)
	}

	// Subtask inherits parent's project automatically.
	subRes, err := disp.Execute(ctx, "task.add_subtask", map[string]any{
		"id":    parent.ID,
		"title": "Child Subtask",
	})
	if err != nil {
		t.Fatalf("task.add_subtask: %v", err)
	}
	sub := subRes.Data.(domain.Record)
	if sub.StringProp("projectId") != proj.ID {
		t.Fatalf("subtask.projectId = %q, want %q", sub.StringProp("projectId"), proj.ID)
	}

	// Page, command, service, question, and generic record created for the subtask all inherit proj.
	pageRes, _ := disp.Execute(ctx, "page.create", map[string]any{"title": "Spec Page", "body": "# Hi", "taskId": sub.ID})
	cmdRes, _ := disp.Execute(ctx, "command.create", map[string]any{"title": "Test Cmd", "command": "go test", "taskId": sub.ID})
	svcRes, _ := disp.Execute(ctx, "service.create", map[string]any{"title": "Dev Server", "url": "http://localhost:8080", "taskId": sub.ID})
	qRes, _ := disp.Execute(ctx, "question.ask", map[string]any{"title": "Ship it?", "taskId": sub.ID})
	docRes, _ := disp.Execute(ctx, "record.create", map[string]any{"kind": "document", "title": "Doc", "props": map[string]any{"taskId": sub.ID}})

	items := mustProjectItems(t, disp, proj.ID)
	inProj := map[domain.Ref]bool{}
	for _, it := range items {
		inProj[it.Ref()] = true
	}
	for _, want := range []domain.Record{
		parent, sub,
		pageRes.Data.(domain.Record),
		cmdRes.Data.(domain.Record),
		svcRes.Data.(domain.Record),
		qRes.Data.(domain.Record),
		docRes.Data.(domain.Record),
	} {
		if !inProj[want.Ref()] {
			t.Errorf("expected %s to inherit project %s", want.Ref(), proj.ID)
		}
	}

	// $MABUCHII_PROJECT_ID env var is inherited even when no taskId/projectId is explicitly passed.
	t.Setenv("MABUCHII_PROJECT_ID", proj.ID)
	envTaskRes, err := disp.Execute(ctx, "task.create", map[string]any{"title": "Env Inherited Task"})
	if err != nil {
		t.Fatalf("env task.create: %v", err)
	}
	envTask := envTaskRes.Data.(domain.Record)
	if envTask.StringProp("projectId") != proj.ID {
		t.Fatalf("envTask.projectId = %q, want %q", envTask.StringProp("projectId"), proj.ID)
	}

	// task.dispatch_agent prompt informs the agent about the project and how to fetch its context!
	dispRes, err := disp.Execute(ctx, "task.dispatch_agent", map[string]any{"id": parent.ID})
	if err != nil {
		t.Fatalf("task.dispatch_agent: %v", err)
	}
	spawnedPane := dispRes.Data.(domain.Record)
	turns, _ := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": spawnedPane.ID}})
	if len(turns) == 0 || !slices.ContainsFunc(turns, func(tr domain.Record) bool {
		return tr.StringProp("prompt") != "" && len(tr.StringProp("prompt")) > 0 &&
			(containsAll(tr.StringProp("prompt"), proj.Title(), "mabu project context --id "+proj.ID))
	}) {
		t.Fatalf("expected dispatch prompt to inform agent of project %s and mabu project context, got turns=%+v", proj.ID, turns)
	}
}

func TestProjectSavedContextItemsAndCapture(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	projRes, _ := disp.Execute(ctx, "project.create", map[string]any{
		"title":       "Atlas Platform",
		"description": "Core control plane",
	})
	proj := projRes.Data.(domain.Record)
	_, _ = disp.Execute(ctx, "project.add_dir", map[string]any{"id": proj.ID, "path": "/tmp/atlas"})

	// Save explicit context items onto the project.
	ctxRes, err := disp.Execute(ctx, "project.add_context", map[string]any{
		"id":          proj.ID,
		"title":       "Auth Invariant",
		"contextKind": "instruction",
		"body":        "Always validate JWT audience at the gateway.",
		"pinned":      true,
	})
	if err != nil {
		t.Fatalf("project.add_context: %v", err)
	}
	ctxRec := ctxRes.Data.(domain.Record)
	if ctxRec.Kind != "context" || ctxRec.StringProp("projectId") != proj.ID {
		t.Fatalf("unexpected context record: %+v", ctxRec)
	}

	// Capture props and refs via project.capture (simulating tree-walking multiselect confirm).
	paneRec, _ := st.Create(ctx, "pane", "pane-cap-1", map[string]any{"title": "API Pane", "cwd": "/tmp/atlas-api"})
	docRec, _ := st.Create(ctx, "document", "doc-cap-1", map[string]any{"title": "Runbook", "body": "Restart with make reload"})
	if _, err := disp.Execute(ctx, "project.capture", map[string]any{
		"kind":      "pane",
		"id":        paneRec.ID,
		"projectId": proj.ID,
		"selections": []string{
			"prop:pane:" + paneRec.ID + ":cwd",
			"prop:document:" + docRec.ID + ":id",
			"prop:document:" + docRec.ID + ":body",
		},
	}); err != nil {
		t.Fatalf("project.capture: %v", err)
	}

	// Fetch full project context with auto-resolution via $MABUCHII_PROJECT_ID (no explicit id arg!).
	t.Setenv("MABUCHII_PROJECT_ID", proj.ID)
	bundleRes, err := disp.Execute(ctx, "project.context", map[string]any{})
	if err != nil {
		t.Fatalf("project.context: %v", err)
	}
	bundle := bundleRes.Data.(ProjectContextBundle)
	if bundle.Project.ID != proj.ID {
		t.Fatalf("bundle project = %q, want %q", bundle.Project.ID, proj.ID)
	}
	if !slices.Contains(bundle.Dirs, "/tmp/atlas") || !slices.Contains(bundle.Dirs, "/tmp/atlas-api") {
		t.Fatalf("bundle dirs = %v, want both /tmp/atlas and /tmp/atlas-api", bundle.Dirs)
	}
	if len(bundle.ContextItems) < 3 {
		t.Fatalf("expected >= 3 context items (Auth Invariant, Runbook ref, captured body), got %d: %+v", len(bundle.ContextItems), bundle.ContextItems)
	}
	if !bundle.ContextItems[0].Pinned || bundle.ContextItems[0].Title != "Auth Invariant" {
		t.Fatalf("expected pinned Auth Invariant first, got %+v", bundle.ContextItems[0])
	}
	if !containsAll(bundle.Markdown, "Atlas Platform", "Always validate JWT audience", "Restart with make reload", "/tmp/atlas-api") {
		t.Fatalf("bundle markdown missing expected content:\n%s", bundle.Markdown)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !slices.Contains([]bool{len(sub) == 0 || len(s) >= len(sub)}, true) {
			return false
		}
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func mustProjectItems(t *testing.T, disp *Dispatcher, projID string) []domain.Record {
	t.Helper()
	res, err := disp.Execute(context.Background(), "project.items", map[string]any{"id": projID})
	if err != nil {
		t.Fatalf("project.items %s: %v", projID, err)
	}
	return res.Data.([]domain.Record)
}

func TestContextAttachSyncPreservesLaneTracksTaskLinks(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	taskRec, err := st.Create(ctx, "task", "task-lane-guard", map[string]any{"title": "Guarded Task"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	laneRec, err := st.Create(ctx, "lane", "lane-guard-1", map[string]any{"title": "Active Lane", "laneStatus": "running"})
	if err != nil {
		t.Fatalf("create lane: %v", err)
	}
	linkRec, err := st.Create(ctx, "link", "lnk-guard-1", map[string]any{"title": "Spec Link", "url": "https://example.com/spec"})
	if err != nil {
		t.Fatalf("create link: %v", err)
	}
	docRec, err := st.Create(ctx, "document", "doc-guard-1", map[string]any{"title": "Spec Doc", "path": "docs/spec.md"})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// Wire lane -[tracks]-> task and attach two context items to the task.
	if _, err := st.Relate(ctx, laneRec.Ref(), "tracks", taskRec.Ref(), nil); err != nil {
		t.Fatalf("relate lane tracks task: %v", err)
	}
	if _, err := disp.Execute(ctx, "context.attach", map[string]any{
		"targetKind": "task",
		"targetId":   taskRec.ID,
		"items":      []string{linkRec.Ref().String(), docRec.Ref().String()},
	}); err != nil {
		t.Fatalf("initial context.attach: %v", err)
	}

	hasLaneTracksTask := func() bool {
		rels, err := st.Related(ctx, taskRec.Ref(), "tracks")
		if err != nil {
			t.Fatalf("related tracks: %v", err)
		}
		for _, r := range rels {
			if r.From == laneRec.Ref() && r.Edge == "tracks" && r.To == taskRec.Ref() {
				return true
			}
		}
		return false
	}

	// Narrowing context items unlinks omitted context kinds (link) while preserving lane -[tracks]-> task.
	if _, err := disp.Execute(ctx, "context.attach", map[string]any{
		"targetKind": "task",
		"targetId":   taskRec.ID,
		"items":      []string{docRec.Ref().String()},
	}); err != nil {
		t.Fatalf("narrow context.attach: %v", err)
	}
	if !hasLaneTracksTask() {
		t.Fatal("narrowing context.attach unlinked lane -[tracks]-> task (isContextAttachableKind guard broken)")
	}
	artifacts, _ := st.Related(ctx, taskRec.Ref(), EdgeHasArtifact)
	if len(artifacts) != 1 || artifacts[0].To != docRec.Ref() {
		t.Fatalf("task artifacts after narrow sync = %+v, want only %s", artifacts, docRec.Ref())
	}

	// Clearing all context items still preserves lane -[tracks]-> task.
	if _, err := disp.Execute(ctx, "context.attach", map[string]any{
		"targetKind": "task",
		"targetId":   taskRec.ID,
		"items":      []string{},
	}); err != nil {
		t.Fatalf("clear context.attach: %v", err)
	}
	if !hasLaneTracksTask() {
		t.Fatal("clearing context.attach unlinked lane -[tracks]-> task (isContextAttachableKind guard broken)")
	}
	artifacts, _ = st.Related(ctx, taskRec.Ref(), EdgeHasArtifact)
	if len(artifacts) != 0 {
		t.Fatalf("task artifacts after clear sync = %+v, want none", artifacts)
	}
}

// Taking a project away from a task or checklist item leaves nothing that still names it.
func TestContextAttachDetachClearsTheMainProject(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)
	proj, _ := st.Create(ctx, "project", "proj-gone", map[string]any{"title": "Gone"})

	for _, kind := range []string{"task", "checklist_item"} {
		ref := domain.Ref{Kind: kind, ID: kind + "-1"}
		_, _ = st.Create(ctx, kind, ref.ID, map[string]any{"title": "Item"})
		detach := map[string]map[string]any{
			"from the record":  {"targetKind": kind, "targetId": ref.ID, "removeKind": "project", "removeId": proj.ID},
			"from the project": {"targetKind": "project", "targetId": proj.ID, "removeKind": kind, "removeId": ref.ID},
		}
		if kind == "checklist_item" { // the list of a task holds no projects
			detach["with an empty list"] = map[string]any{"targetKind": kind, "targetId": ref.ID, "items": []string{}}
		}
		for how, args := range detach {
			if _, err := disp.Execute(ctx, "project.assign", map[string]any{"kind": kind, "id": ref.ID, "add": proj.ID}); err != nil {
				t.Fatalf("assign: %v", err)
			}
			if _, err := disp.Execute(ctx, "context.attach", args); err != nil {
				t.Fatalf("%s %s: %v", kind, how, err)
			}
			rec, _ := st.Get(ctx, ref)
			if got := rec.StringProp("projectId"); got != "" {
				t.Errorf("%s %s: projectId = %q, want none", kind, how, got)
			}
			for _, edge := range []string{EdgeInProject, "projectId"} {
				if rels, _ := st.Related(ctx, ref, edge); len(rels) != 0 {
					t.Errorf("%s %s: %s edges = %+v, want none", kind, how, edge, rels)
				}
			}
		}
	}
}
