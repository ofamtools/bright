package dispatch

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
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

// A reply in a new pane runs the program of the chosen profile, not that of the old turn.
func TestReplyInNewPaneTakesTheChosenProfile(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	prof, err := st.Create(ctx, "profile", "prof-codex", map[string]any{"title": "Codex", "harness": "codex", "model": "gpt-x"})
	if err != nil {
		t.Fatal(err)
	}
	turn, err := st.Create(ctx, "turn", "turn-old", map[string]any{"prompt": "hi", "harness": "claude", "paneId": "pane-gone"})
	if err != nil {
		t.Fatal(err)
	}
	m := &profileSpyMux{}
	disp := New(st, catalog.NewDefault(), m, nil)
	for i, tc := range []struct {
		args           map[string]any
		harness, model string
	}{
		{map[string]any{"profileId": prof.ID}, "codex", "gpt-x"},
		{map[string]any{"harness": "codex"}, "codex", ""},
		{nil, "claude", ""},
	} {
		args := map[string]any{"id": turn.ID, "text": "go on"}
		for k, v := range tc.args {
			args[k] = v
		}
		if _, err := disp.Execute(ctx, "turn.reply", args); err != nil {
			t.Fatal(err)
		}
		if got := m.spawned[i]; got.Harness != tc.harness || got.Model != tc.model {
			t.Errorf("%v spawned %s with %q, want %s with %q", tc.args, got.Harness, got.Model, tc.harness, tc.model)
		}
	}
}

// Creating a folder that is known already gives that folder back and changes nothing on it.
func TestCreatingAKnownFolderKeepsItsUse(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"proj-a", "proj-b"} {
		if _, err := st.Create(ctx, "project", id, map[string]any{"title": id}); err != nil {
			t.Fatal(err)
		}
	}
	disp := New(st, catalog.NewDefault(), &profileSpyMux{}, nil)
	create := func(props map[string]any) domain.Record {
		t.Helper()
		res, err := disp.Execute(ctx, "record.create", map[string]any{"kind": "dir", "props": props})
		if err != nil {
			t.Fatal(err)
		}
		return res.Data.(domain.Record)
	}

	made := create(map[string]any{"path": "/tmp/known", "title": "Mine", "description": "First", "owner": "me", "projectId": "proj-a"})
	if made.ID != domain.DirRecordID("/tmp/known") || made.Title() != "Mine" || made.StringProp("description") != "First" ||
		made.StringProp("owner") != "me" || made.StringProp("projectId") != "proj-a" {
		t.Fatalf("new folder = %s %v", made.ID, made.Props)
	}
	if _, err := disp.Execute(ctx, "pane.spawn", map[string]any{"harness": "claude", "cwd": "/tmp/known"}); err != nil {
		t.Fatal(err)
	}
	// One that was filed under another ID, and is in no project.
	if _, err := st.Create(ctx, "dir", "dir-older", map[string]any{"path": "/tmp/older", "title": "Older"}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{made.ID, "dir-older"} {
		ref := domain.Ref{Kind: "dir", ID: id}
		before, err := st.Get(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		path := before.StringProp("path")
		got := create(map[string]any{
			"path": path + "/", "title": "Other", "description": "Second", "owner": "you",
			"projectId": "proj-b", "useCount": 0, "lastUsedAt": "",
		})
		after, err := st.Get(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != id || !reflect.DeepEqual(after.Props, before.Props) {
			t.Errorf("%s: got %s, before %v, after %v", id, got.ID, before.Props, after.Props)
		}
		if proj, _ := st.Get(ctx, domain.Ref{Kind: "project", ID: "proj-b"}); !slices.Contains(domain.Strings(proj.Props["dirs"]), path) {
			t.Errorf("the project that was named does not list %s: %v", path, proj.Props["dirs"])
		}
	}
	if known, _ := st.Get(ctx, made.Ref()); known.IntProp("useCount") != 1 || known.StringProp("lastUsedAt") == "" {
		t.Errorf("use = %v", known.Props)
	}
	if dirs, err := st.List(ctx, domain.Query{Kind: "dir"}); err != nil || len(dirs) != 2 {
		t.Errorf("%d folders, want 2 (%v)", len(dirs), err)
	}
}
