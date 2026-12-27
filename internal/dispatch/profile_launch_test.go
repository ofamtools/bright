package dispatch

import (
	"context"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

type profileSpyMux struct {
	mux.Backend
	spawned []mux.SpawnOptions
}

func (m *profileSpyMux) Spawn(opts mux.SpawnOptions) (mux.PaneInfo, error) {
	m.spawned = append(m.spawned, opts)
	return mux.PaneInfo{
		ID:      "pane-prof-1",
		Title:   opts.Title,
		Harness: opts.Harness,
		Model:   opts.Model,
		Cwd:     opts.Cwd,
		TaskID:  opts.TaskID,
		Status:  "running",
		Alive:   true,
	}, nil
}

func (m *profileSpyMux) List() []mux.PaneInfo            { return nil }
func (m *profileSpyMux) Get(string) (mux.PaneInfo, bool) { return mux.PaneInfo{}, false }

func TestPaneSpawnAppliesProfileAndTracksCwdUsage(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	prof, err := st.Create(ctx, "profile", "prof-custom-1", map[string]any{
		"title":     "Custom Claude Opus",
		"harness":   "claude",
		"model":     "opus",
		"effort":    "max",
		"extraArgs": "--effort max",
		"cwd":       "/tmp/prof-default",
	})
	if err != nil {
		t.Fatalf("create profile: %v", err)
	}
	proj, err := st.Create(ctx, "project", "proj-p1", map[string]any{
		"title": "P1", "cwd": "/tmp/p1-dir",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	m := &profileSpyMux{}
	disp := New(st, catalog.NewDefault(), m, nil)

	res, err := disp.Execute(ctx, "pane.spawn", map[string]any{
		"profileId": prof.ID,
		"projectId": proj.ID,
		"cwd":       "/tmp/p1-dir",
		"prompt":    "Run audit",
	})
	if err != nil {
		t.Fatalf("pane.spawn: %v", err)
	}
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 spawn, got %d", len(m.spawned))
	}
	got := m.spawned[0]
	if got.Harness != "claude" || got.Model != "opus" {
		t.Fatalf("expected harness=claude model=opus, got %+v", got)
	}
	if got.HarnessSpec == nil || !strings.Contains(got.HarnessSpec.InteractiveArgs, "--effort max") {
		t.Fatalf("expected profile extraArgs merged into HarnessSpec.InteractiveArgs, got %+v", got.HarnessSpec)
	}
	paneRec, ok := res.Data.(domain.Record)
	if !ok || paneRec.StringProp("profileId") != prof.ID {
		t.Fatalf("expected pane profileId=%q, got %+v", prof.ID, res.Data)
	}

	// Second spawn in same cwd bumps useCount to 2 and keeps lastUsedAt set.
	_, err = disp.Execute(ctx, "pane.spawn", map[string]any{
		"profileId": prof.ID,
		"projectId": proj.ID,
		"cwd":       "/tmp/p1-dir",
	})
	if err != nil {
		t.Fatalf("second pane.spawn: %v", err)
	}
	dirs, err := st.List(ctx, domain.Query{Kind: "dir"})
	if err != nil {
		t.Fatalf("list dirs: %v", err)
	}
	found := false
	for _, d := range dirs {
		if d.StringProp("path") == "/tmp/p1-dir" {
			found = true
			if d.IntProp("useCount") != 2 {
				t.Errorf("dir useCount = %d, want 2", d.IntProp("useCount"))
			}
			if strings.TrimSpace(d.StringProp("lastUsedAt")) == "" {
				t.Errorf("expected dir lastUsedAt to be recorded")
			}
		}
	}
	if !found {
		t.Fatalf("expected dir record for /tmp/p1-dir in %+v", dirs)
	}
}
