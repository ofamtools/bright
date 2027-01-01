package ondone

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openSeededStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st
}

func TestResolveZeroQueueAndEmptyDefaultsIsOptional(t *testing.T) {
	ctx := context.Background()
	st := openSeededStore(t)

	repoDir := t.TempDir()
	repo, err := st.Create(ctx, "repo", "repo-plain", map[string]any{"title": "plain", "path": repoDir})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.Create(ctx, "task", "task-plain", map[string]any{"title": "Plain task", "cwd": repoDir})
	if err != nil {
		t.Fatal(err)
	}

	got := Resolve(ctx, st, Query{TaskID: tk.ID})
	if got.RepoID != repo.ID {
		t.Fatalf("RepoID = %q, want %q", got.RepoID, repo.ID)
	}
	if got.Guidance != "" || got.GuidanceSuppressed {
		t.Fatalf("expected empty unsuppressed guidance for zero-queue repo, got %+v", got)
	}
	if got.Action != "" || got.ActionSuppressed {
		t.Fatalf("expected empty unsuppressed action, got %+v", got)
	}
}

func TestResolveFullPrecedenceAndParentTaskInheritance(t *testing.T) {
	ctx := context.Background()
	st := openSeededStore(t)

	repoDir := t.TempDir()
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingDefaultGuidance}, "value", "global guidance")
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingDefaultAction}, "value", "summary.refresh")
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingDefaultArgs}, "value", map[string]any{"scope": "global"})

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{
		"title":        "Proj",
		"onDone":       "project guidance",
		"onDoneAction": "project.action",
		"onDoneArgs":   map[string]any{"from": "project"},
	})
	repo, _ := st.Create(ctx, "repo", "repo-1", map[string]any{
		"title":     "Repo",
		"path":      repoDir,
		"projectId": proj.ID,
	})
	queueRec, _ := st.Create(ctx, "queue", "q-rel-1", map[string]any{
		"title":     "Ship Repo",
		"queueKind": "pipeline",
		"repoId":    repo.ID,
		"words":     "queue words guidance",
	})
	wt, _ := st.Create(ctx, "worktree", "wt-1", map[string]any{
		"title":  "feat",
		"repoId": repo.ID,
		"path":   filepath.Join(repoDir, ".worktrees", "feat"),
	})
	lane, _ := st.Create(ctx, "lane", "lane-1", map[string]any{
		"title":      "Lane 1",
		"worktreeId": wt.ID,
		"projectId":  proj.ID,
	})
	parent, _ := st.Create(ctx, "task", "task-parent", map[string]any{
		"title":     "Parent",
		"projectId": proj.ID,
	})
	child, _ := st.Create(ctx, "task", "task-child", map[string]any{
		"title":    "Child",
		"parentId": parent.ID,
		"laneId":   lane.ID,
	})

	// 1. Queue words beat project & global; project action beats global action.
	got := Resolve(ctx, st, Query{TaskID: child.ID})
	if got.Guidance != "queue words guidance" || got.GuidanceSource != "queue:"+queueRec.ID {
		t.Fatalf("expected queue words guidance, got %+v", got)
	}
	if got.Action != "project.action" || got.ActionSource != "project:"+proj.ID || got.ActionArgs["from"] != "project" {
		t.Fatalf("expected project action, got %+v", got)
	}

	// 2. Empty queue.words falls back to queue-specific hand-in instruction.
	_, _ = st.SetProperty(ctx, queueRec.Ref(), "words", "")
	got = Resolve(ctx, st, Query{TaskID: child.ID})
	if !strings.Contains(got.Guidance, "Ship Repo") || !strings.Contains(got.Guidance, "--queue-id "+queueRec.ID) {
		t.Fatalf("expected queue fallback mentioning title & queue-id, got %+v", got)
	}

	// 3. Repo overrides queue.
	_, _ = st.Patch(ctx, repo.Ref(), map[string]any{
		"onDone":       "repo guidance",
		"onDoneAction": "repo.action",
	})
	got = Resolve(ctx, st, Query{TaskID: child.ID})
	if got.Guidance != "repo guidance" || got.GuidanceSource != "repo:"+repo.ID {
		t.Fatalf("expected repo guidance, got %+v", got)
	}
	if got.Action != "repo.action" || got.ActionSource != "repo:"+repo.ID {
		t.Fatalf("expected repo action, got %+v", got)
	}

	// 4. Lane overrides repo.
	_, _ = st.Patch(ctx, lane.Ref(), map[string]any{
		"onDone":       "lane guidance",
		"onDoneAction": "lane.action",
	})
	got = Resolve(ctx, st, Query{TaskID: child.ID})
	if got.Guidance != "lane guidance" || got.GuidanceSource != "lane:"+lane.ID {
		t.Fatalf("expected lane guidance, got %+v", got)
	}
	if got.Action != "lane.action" || got.ActionSource != "lane:"+lane.ID {
		t.Fatalf("expected lane action, got %+v", got)
	}

	// 5. Parent task overrides lane (inherited by child).
	_, _ = st.Patch(ctx, parent.Ref(), map[string]any{
		"onDone":       "parent task guidance",
		"onDoneAction": "parent.action",
	})
	got = Resolve(ctx, st, Query{TaskID: child.ID})
	if got.Guidance != "parent task guidance" || got.GuidanceSource != "task:"+parent.ID {
		t.Fatalf("expected parent task guidance, got %+v", got)
	}
	if got.Action != "parent.action" || got.ActionSource != "task:"+parent.ID {
		t.Fatalf("expected parent task action, got %+v", got)
	}

	// 6. Child task overrides parent task.
	_, _ = st.Patch(ctx, child.Ref(), map[string]any{
		"onDone":       "child task guidance",
		"onDoneAction": "child.action",
		"onDoneArgs":   map[string]any{"id": "$id"},
	})
	got = Resolve(ctx, st, Query{TaskID: child.ID})
	if got.Guidance != "child task guidance" || got.GuidanceSource != "task:"+child.ID {
		t.Fatalf("expected child task guidance, got %+v", got)
	}
	if got.Action != "child.action" || got.ActionSource != "task:"+child.ID || got.ActionArgs["id"] != "$id" {
		t.Fatalf("expected child task action, got %+v", got)
	}
}

func TestResolveSuppressionAndGlobalGuidanceToggle(t *testing.T) {
	ctx := context.Background()
	st := openSeededStore(t)

	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingDefaultGuidance}, "value", "global guidance")
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingDefaultAction}, "value", "summary.refresh")

	proj, _ := st.Create(ctx, "project", "proj-sup", map[string]any{"title": "Sup", "onDone": "none", "onDoneAction": "OFF"})
	lane, _ := st.Create(ctx, "lane", "lane-sup", map[string]any{"title": "Lane", "projectId": proj.ID})
	tk, _ := st.Create(ctx, "task", "task-sup", map[string]any{"title": "Task", "laneId": lane.ID})

	// Project suppresses both guidance and action.
	got := Resolve(ctx, st, Query{TaskID: tk.ID})
	if got.Guidance != "" || !got.GuidanceSuppressed || got.GuidanceSource != "suppressed:project:"+proj.ID {
		t.Fatalf("expected project guidance suppression, got %+v", got)
	}
	if got.Action != "" || !got.ActionSuppressed || got.ActionSource != "suppressed:project:"+proj.ID {
		t.Fatalf("expected project action suppression, got %+v", got)
	}

	// Lane sets explicit values, task suppresses guidance with "off" while keeping lane action.
	_, _ = st.Patch(ctx, lane.Ref(), map[string]any{"onDone": "lane hint", "onDoneAction": "record.set"})
	_, _ = st.Patch(ctx, tk.Ref(), map[string]any{"onDone": "off"})
	got = Resolve(ctx, st, Query{TaskID: tk.ID})
	if got.Guidance != "" || !got.GuidanceSuppressed || got.GuidanceSource != "suppressed:task:"+tk.ID {
		t.Fatalf("expected task guidance suppression, got %+v", got)
	}
	if got.Action != "record.set" || got.ActionSuppressed {
		t.Fatalf("expected lane action still active when only guidance suppressed, got %+v", got)
	}

	// Disabling agent.on_done_guidance_enabled suppresses guidance globally but keeps action active.
	_, _ = st.Patch(ctx, tk.Ref(), map[string]any{"onDone": "task hint"})
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingGuidanceEnabled}, "value", false)
	got = Resolve(ctx, st, Query{TaskID: tk.ID})
	if got.Guidance != "" || !got.GuidanceSuppressed || got.GuidanceSource != "setting:"+SettingGuidanceEnabled {
		t.Fatalf("expected master setting suppression, got %+v", got)
	}
	if got.Action != "record.set" || got.ActionSuppressed {
		t.Fatalf("master guidance toggle must not disable explicit onDoneAction: %+v", got)
	}
}
