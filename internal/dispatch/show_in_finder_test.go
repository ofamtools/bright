package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// noticeMux is a daemon that keeps what it was asked to tell the owner.
type noticeMux struct {
	*mux.Multiplexer
	told []string
}

func (m *noticeMux) SendNotice(text string) error {
	m.told = append(m.told, text)
	return nil
}

func finderGateway(t *testing.T) (*store.Store, *Dispatcher, *noticeMux) {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	m := &noticeMux{Multiplexer: mux.New(nil)}
	t.Cleanup(m.StopAll)
	return st, New(st, catalog.NewDefault(), m, nil), m
}

func TestShowInFinderFindsThePlaceOfAnyRecord(t *testing.T) {
	st, d, m := finderGateway(t)
	ctx := context.Background()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	for _, dir := range []string{"shop/docs", "run/out", "own"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	plan := filepath.Join(home, "shop/docs/the plan.md")
	if err := os.WriteFile(plan, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	add := func(kind, id string, props map[string]any) {
		t.Helper()
		props["title"] = id
		if _, err := st.Create(ctx, kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	add("noun", "sample", map[string]any{"properties": []any{map[string]any{"name": "where", "type": "path"}}})
	add("sample", "s1", map[string]any{"where": "~/own"})
	add("project", "p1", map[string]any{"dirs": []string{"~/shop"}})
	add("task", "t1", map[string]any{"projectId": "p1"})
	add("worktree", "w1", map[string]any{"path": home + "/shop"})
	add("document", "whole", map[string]any{"path": "docs/the plan.md", "taskId": "t1"})
	add("document", "lost", map[string]any{"path": "docs/none.md", "taskId": "t1"})
	add("run", "r1", map[string]any{"worktreePath": home + "/gone", "artifactsDir": home + "/run/out"})
	add("task", "bare", map[string]any{})

	for _, c := range []struct {
		name string
		args map[string]any
		want string // the path, or a part of the error after "!"
	}{
		{"a noun that somebody made, and ~", map[string]any{"kind": "sample", "id": "s1"}, home + "/own"},
		{"a project with only a list of folders", map[string]any{"kind": "project", "id": "p1"}, home + "/shop"},
		{"a relative path, through the task and its project", map[string]any{"kind": "document", "id": "whole"}, plan},
		{"a changed file of a worktree", map[string]any{"kind": "worktree", "id": "w1", "path": "docs/the plan.md"}, plan},
		{"a path without a record", map[string]any{"path": "~/own"}, home + "/own"},
		{"another property", map[string]any{"kind": "run", "id": "r1", "property": "artifactsDir"}, home + "/run/out"},
		{"a folder that is gone", map[string]any{"kind": "run", "id": "r1"}, "!is gone"},
		{"a relative path that is nowhere", map[string]any{"kind": "document", "id": "lost"}, "!not in a folder"},
		{"a record without a place", map[string]any{"kind": "task", "id": "bare"}, "!no place on the disk"},
		{"nothing", map[string]any{}, "!say what to show"},
	} {
		m.told = nil
		res, err := d.showInFinder(ctx, "record.show_in_finder", c.args)
		if bad, isErr := strings.CutPrefix(c.want, "!"); isErr {
			if err == nil || !strings.Contains(err.Error(), bad) || len(m.told) > 0 {
				t.Errorf("%s: got %v and told %q, want an error with %q and no message", c.name, err, m.told, bad)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := res.Done.(map[string]any)["path"]; got != c.want {
			t.Errorf("%s: got %v, want %s", c.name, got, c.want)
		}
	}
}

func TestOnlyOthersAreNamedWhenTheyShowAFile(t *testing.T) {
	_, d, m := finderGateway(t)
	args := map[string]any{"path": t.TempDir()}
	ctx := domain.WithOrigin(context.Background(), "Fix the login")
	if _, err := d.Execute(ctx, "record.show_in_finder", args); err != nil {
		t.Fatal(err)
	}
	if len(m.told) != 1 || !strings.HasPrefix(m.told[0], "Fix the login: ") {
		t.Fatalf("the owner reads %q", m.told)
	}
	d.SetOwner(func() bool { return true })
	if _, err := d.Execute(context.Background(), "record.show_in_finder", args); err != nil || len(m.told) != 1 {
		t.Fatalf("the owner's own key: %v, told %q", err, m.told)
	}
}

// The openers here are fake programs that write down one argument in each line.
func TestOpenPlacePassesThePathAsItIs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	bin, root := t.TempDir(), t.TempDir()
	said := filepath.Join(bin, "said")
	t.Setenv("PATH", bin)
	t.Setenv("MABUCHII_NO_EXEC", "0")
	if _, err := openPlace("linux", root); err == nil || !strings.Contains(err.Error(), "xdg-open is not on this computer") {
		t.Fatalf("without xdg-open: %v", err)
	}
	for _, name := range []string{"open", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+said+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, `-a "b" $(c)`)
	file := filepath.Join(dir, "-it's.txt")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ goos, path, want string }{
		{"darwin", file, "-R\n" + file + "\n"},
		{"linux", file, dir + "\n"},
		{"linux", dir, dir + "\n"},
	} {
		_ = os.Remove(said)
		if _, err := openPlace(c.goos, c.path); err != nil {
			t.Fatal(err)
		}
		// openPlace does not wait for a slow opener, and a busy computer makes any one slow.
		var got []byte
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && string(got) != c.want; time.Sleep(10 * time.Millisecond) {
			got, _ = os.ReadFile(said)
		}
		if string(got) != c.want {
			t.Errorf("%s %s: got %q, want %q", c.goos, c.path, got, c.want)
		}
	}
	_ = os.Remove(said)
	t.Setenv("MABUCHII_NO_EXEC", "1")
	if _, err := openPlace("darwin", file); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(said); err == nil {
		t.Fatal("a program ran although tests may start none")
	}
}
